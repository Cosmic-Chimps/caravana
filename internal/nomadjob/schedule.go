package nomadjob

import (
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// Schedules (feature 022, research R1). Caravana keeps the clock; each run of a
// schedule is one Nomad batch job of its own, made from the service's live
// version: the same pinned image and variables, a command in place of the
// service's own, and no traffic. Like Translate, this is pure.

// ScheduleRunJobID is the job of one run. App IDs never contain "_", so it
// can't collide with an app's own job, and it starts with AppJobPrefix like
// every other job of the app.
func ScheduleRunJobID(appID, runID string) string { return appID + "_run-" + runID }

// ScheduleRunVariablePath is where a run's job reads its secrets and registry
// credentials: its own variable, the only one a batch job with this ID can
// read (see BackupVariablePath).
func ScheduleRunVariablePath(jobID string) string { return BackupVariablePath(jobID) }

// Resources of a run's job that don't depend on the service.
const (
	scheduleKillTimeout = 10 * time.Second
	scheduleLogFiles    = 2
	scheduleLogFileMB   = 1
)

// The linger task of a schedule run and what it leaves in the run's shared alloc directory (see linger.go).
const (
	// LingerTask is the run's prestart task that copies a busybox into the allocation, so the run's own task can
	// keep its output for a moment after its command ended, in any image.
	LingerTask = "caravana-linger"
	// LingerBusybox is where the busybox is, as the run's task sees it. The file must be named busybox: busybox
	// takes its first argument as the applet to run (`busybox sh`) only when it is called by that name.
	LingerBusybox = lingerDir + "/busybox"
	lingerDir     = "/alloc/data/caravana"
	// LingerNotFound is the file the wrapper creates when the run's program isn't in the image (it exits 127);
	// LingerNotFoundFile is its path in the allocation's file system, for Nomad's file API.
	LingerNotFound     = "/alloc/data/caravana-not-found"
	LingerNotFoundFile = "alloc/data/caravana-not-found"

	lingerCPUMHz   = 20
	lingerMemoryMB = 16
)

// ScheduleRunJob is the job of run runID: a command in service svc of app a,
// run with image (the service's pinned image from its newest healthy
// deployment) and command (the program, then its arguments; Caravana has
// checked it isn't empty).
//
//   - The task is named after the service and runs image with the command, so
//     the service's own command and entrypoint don't apply. The command runs
//     through the linger wrapper (linger.go), which keeps the container alive
//     two seconds after the command ended so Nomad doesn't lose the output of
//     a command that ends at once: the entrypoint is the busybox that
//     LingerTask copied into the allocation (the image may have no shell or
//     sleep of its own), and the wrapper creates LingerNotFound and exits 127
//     when the command's program isn't in the image. It has the service's plain env; the secrets (and
//     the registry credentials, for a private image) come through the job's own
//     variable, ScheduleRunVariablePath, which Caravana writes before it
//     registers the job.
//   - memoryMB is the reservation of this run. The ceiling is the service's own
//     (as Translate computes it), but never below the reservation.
//   - There are no services and no ports: nothing routes to a run and nothing
//     checks it.
//   - In an app whose services reach each other by name, the run gets the same
//     names sidecar as the app's own copies, and the linger task copies the
//     busybox first (Settings.LingerImage).
//   - hardened says the app runs with the documented default (feature 067): the task has the security its
//     service's copies have.
//   - The job keeps the run's output small (two 1 MB files) and gives the
//     task 10 s to stop.
//
// The job must be purged after its run has ended: it is a batch job that
// nothing else removes, and its variable holds the secrets. Meta carries
// caravana.app, caravana.service and caravana.run; the caller adds the
// schedule's ID if it wants it there.
func ScheduleRunJob(a app.App, runID string, svc app.Service, image string, command []string, memoryMB int, s Settings, private map[string]bool, hardened bool) *api.Job {
	id := ScheduleRunJobID(a.ID, runID)

	j := batchJob(id, a.ID, svc.Name)
	j.Meta["caravana.run"] = runID

	config := map[string]any{"image": image}
	if len(command) > 0 {
		config["entrypoint"] = []string{LingerBusybox, "sh", "-c"}
		config["args"] = lingerArgs(LingerBusybox+" sleep", LingerNotFound, command...)
	}
	config = withPullAuth(config, image, private)
	// A run has the limits its service's copies have.
	config = withLimits(config, svc)
	config = withSecurity(config, svc, hardened)
	if mounts := fileMounts(svc); len(mounts) > 0 {
		config["mount"] = mounts
	}

	var env map[string]string // nil when there are none, so the job has no Env
	if len(svc.Env) > 0 {
		env = make(map[string]string, len(svc.Env))
		for _, e := range svc.Env {
			env[e.Name] = e.Value
		}
	}

	cpu, _, ceiling := Reserved(svc.Resources, s)
	t := &api.Task{
		Name:   svc.Name,
		Driver: "docker",
		Config: config,
		Env:    env,
		Resources: &api.Resources{
			CPU:         new(cpu),
			MemoryMB:    new(memoryMB),
			MemoryMaxMB: new(max(memoryMB, ceiling)),
		},
		Identities:  workloadIdentities(svc),
		Templates:   append([]*api.Template{runVariableTemplate(id, svc.FileSecrets())}, fileTemplates(ScheduleRunVariablePath(id), svc)...),
		KillTimeout: new(scheduleKillTimeout),
		LogConfig:   &api.LogConfig{MaxFiles: new(scheduleLogFiles), MaxFileSizeMB: new(scheduleLogFileMB)},
	}

	g := batchGroup(svc.Name, t, namesTask(a, svc.Name, s, ownInTemplate))
	if len(command) > 0 {
		g.Tasks = append(g.Tasks, lingerTask(s))
	}
	// A run resolves names like the service's copies do.
	g.Networks[0].DNS = dnsConfig(svc)
	// A run can't start on a server the service avoids, or lacks a label it
	// requires.
	g.Constraints, g.Affinities = placementBlocks(svc)
	j.TaskGroups = []*api.TaskGroup{g}
	return j
}

// lingerTask copies the image's busybox into the allocation's shared directory, before the run's task starts. The
// busybox is statically linked, so it runs in any image; it takes `sh` and `sleep` where the image may have neither.
func lingerTask(s Settings) *api.Task {
	return &api.Task{
		Name:      LingerTask,
		Driver:    "docker",
		Lifecycle: &api.TaskLifecycle{Hook: "prestart"},
		Config: helperSecurity(map[string]any{
			"image":      s.lingerImage(),
			"entrypoint": []string{"/bin/sh", "-c"},
			"args": []string{"mkdir -p " + lingerDir + " && cp /bin/busybox " + LingerBusybox +
				" && chmod 0755 " + lingerDir + " " + LingerBusybox},
		}),
		Resources: &api.Resources{
			CPU:      new(lingerCPUMHz),
			MemoryMB: new(lingerMemoryMB),
		},
	}
}
