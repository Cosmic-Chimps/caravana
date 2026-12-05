package main

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// TestFastRunLab probes task z444: a schedule run whose command ends at once keeps its output (Nomad's docker driver
// loses it otherwise, hashicorp/nomad#6931; the linger wrapper of internal/nomadjob/linger.go keeps the container
// alive two seconds longer). It registers 50 runs of `echo probe-out; echo probe-err >&2`, 25 of them hardened and
// 25 not, five at a time, and fails listing every run whose stdout lacks probe-out or whose stderr lacks probe-err.
// Ten at a time overloads the lab VM: its node misses heartbeats and Nomad marks runs lost. One more run passes its
// memory ceiling and must come back OOMKilled; another names a program that isn't in the image and must come back as
// StartProgramNotFound.
//
// It talks to the lab's Nomad directly (NOMAD_ADDR and NOMAD_TOKEN, from `deploy/dev/lab.sh env`) and registers
// through Deployer.StartScheduleRun, so the job is what Caravana registers. Like every lab test it takes the lab lock:
//
//	CARAVANA_LAB=1 go test ./cmd/caravana -run TestFastRunLab -v -count=1 -timeout 20m
func TestFastRunLab(t *testing.T) {
	if os.Getenv("CARAVANA_LAB") != "1" {
		t.Skip("set CARAVANA_LAB=1 (and NOMAD_ADDR/NOMAD_TOKEN from deploy/dev/lab.sh env) to run against the lab")
	}
	addr, token := os.Getenv("NOMAD_ADDR"), os.Getenv("NOMAD_TOKEN")
	if addr == "" {
		t.Fatal("NOMAD_ADDR is empty; run: eval \"$(deploy/dev/lab.sh env)\"")
	}
	nomad, err := deploy.NewNomadClient(addr, token)
	if err != nil {
		t.Fatal(err)
	}
	settings := nomadjob.Settings{Entrypoint: "websecure", DefaultCPUMHz: 100, DefaultMemoryMB: 64, DefaultMemoryMaxMB: 256}
	d := deploy.New(nomad, nil, settings)

	const (
		runs     = 50
		parallel = 5
		service  = "probe"
	)
	image := nomadjob.DefaultLingerImage // busybox 1.37 musl, the image the probe's commands run in
	probe := app.App{
		ID:   "fastrun",
		Name: "fastrun",
		// A 32 MB ceiling: the echo runs use far less, and the memory run below reaches it at once.
		Services: []app.Service{{Name: service, Image: image, Resources: app.Resources{MemoryMB: 32, MemoryMaxMB: 32}}},
	}

	// run registers one run, waits until its allocation is terminal and returns its state, output and the task
	// events of its allocation (read before the job is purged).
	run := func(ctx context.Context, runID string, command []string, hardened bool) (deploy.RunState, string, string, string, error) {
		job := nomadjob.ScheduleRunJob(probe, runID, probe.Services[0], image, command, 32, settings, nil, hardened)
		jobID := *job.ID
		if err := d.StartScheduleRun(ctx, job, nil); err != nil {
			return deploy.RunState{}, "", "", "", fmt.Errorf("start %s: %w", jobID, err)
		}
		defer func() {
			purge, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			_ = d.PurgeScheduleRun(purge, jobID)
		}()
		for {
			st, err := d.ScheduleRunState(ctx, jobID, service)
			if err != nil {
				return deploy.RunState{}, "", "", "", fmt.Errorf("state of %s: %w", jobID, err)
			}
			if st.Terminal {
				events := fmt.Sprintf("client %s, desired %s; %s", st.ClientStatus, st.DesiredStatus, allocEvents(ctx, nomad, st.AllocID))
				// Read as the service's runOutput does (schedulewatch.go): up to three tries a second apart while
				// the output is empty, since the log's last bytes may not be written the moment the run ends.
				var stdout, stderr []byte
				for try := 1; ; try++ {
					stdout, stderr, _, _, err = d.ScheduleRunOutput(ctx, st.AllocID, service)
					if err != nil {
						return st, "", "", events, fmt.Errorf("output of %s: %w", jobID, err)
					}
					if len(stdout) > 0 || len(stderr) > 0 || try == 3 {
						break
					}
					time.Sleep(time.Second)
				}
				return st, string(stdout), string(stderr), events, nil
			}
			select {
			case <-ctx.Done():
				return st, "", "", "", fmt.Errorf("%s did not end: %w", jobID, ctx.Err())
			case <-time.After(500 * time.Millisecond):
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	var (
		mu     sync.Mutex
		failed []string
		wg     sync.WaitGroup
		slots  = make(chan struct{}, parallel)
	)
	command := []string{"sh", "-c", "echo probe-out; echo probe-err >&2"}
	for i := range runs {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			hardened := i%2 == 0
			runID := fmt.Sprintf("fast%03d", i)
			st, stdout, stderr, events, err := run(ctx, runID, command, hardened)
			var problems []string
			switch {
			case err != nil:
				problems = append(problems, err.Error())
			default:
				if !strings.Contains(stdout, "probe-out") {
					problems = append(problems, fmt.Sprintf("stdout = %q", stdout))
				}
				if !strings.Contains(stderr, "probe-err") {
					problems = append(problems, fmt.Sprintf("stderr = %q", stderr))
				}
				if st.ExitCode == nil || *st.ExitCode != 0 {
					problems = append(problems, fmt.Sprintf("exit code = %s, start failed = %v (%s)", exitWords(st.ExitCode), st.StartFailed, st.StartFailure))
				}
				if len(problems) > 0 {
					problems = append(problems, "events: "+events)
				}
			}
			if len(problems) > 0 {
				mu.Lock()
				failed = append(failed, fmt.Sprintf("%s (hardened %v): %s", runID, hardened, strings.Join(problems, "; ")))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Strings(failed)
	if len(failed) > 0 {
		t.Errorf("%d of %d runs lost their output or failed:\n%s", len(failed), runs, strings.Join(failed, "\n"))
	}

	// A program that isn't in the image: the wrapper's marker makes it a start failure, as Docker's refusal was.
	// A run that passes its memory ceiling: the kernel kills the command, a child of the wrapper and not the
	// container's first process, and the run must still read as killed for memory.
	oom, _, _, oomEvents, err := run(ctx, "oom", []string{"sh", "-c", "tail /dev/zero"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !oom.OOMKilled {
		t.Errorf("a run past its memory ceiling: OOMKilled false, exit %s, events %s; want OOMKilled", exitWords(oom.ExitCode), oomEvents)
	}

	st, stdout, stderr, events, err := run(ctx, "nosuch", []string{"nosuch-program"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !st.StartFailed || st.StartFailure != deploy.StartProgramNotFound || st.ExitCode != nil {
		t.Errorf("a program that isn't in the image: start failed %v (%s), exit %s, stdout %q, stderr %q, events %s; want StartFailed, %s and no exit code",
			st.StartFailed, st.StartFailure, exitWords(st.ExitCode), bytes.TrimSpace([]byte(stdout)), bytes.TrimSpace([]byte(stderr)), events, deploy.StartProgramNotFound)
	}
}

// exitWords is an exit code for a failure message: its value, or "none".
func exitWords(code *int) string {
	if code == nil {
		return "none"
	}
	return strconv.Itoa(*code)
}

// allocEvents is every task event of allocation allocID, oldest first, for a failure message.
func allocEvents(ctx context.Context, nomad *api.Client, allocID string) string {
	if allocID == "" {
		return "no allocation"
	}
	a, _, err := nomad.Allocations().Info(allocID, (&api.QueryOptions{}).WithContext(ctx))
	if err != nil {
		return "unread: " + err.Error()
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(a.TaskStates)) {
		for _, e := range a.TaskStates[name].Events {
			out = append(out, name+": "+e.Type+" "+e.DisplayMessage)
		}
	}
	return strings.Join(out, " | ")
}
