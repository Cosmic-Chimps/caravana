package nomadjob

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
)

const (
	pinnedWorker = "ghcr.io/acme/shop@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	pinnedRates  = "acme/rates@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// scheduleApp is a one-service app with env, a secret, a command of its own
// (which a run replaces) and a web port (which a run doesn't have).
func scheduleApp() app.App {
	return app.App{
		ID:   "shop",
		Name: "shop",
		Services: []app.Service{{
			Name:       "web",
			Image:      "ghcr.io/acme/shop:v1",
			Entrypoint: []string{"/entry"},
			Command:    "serve",
			Ports:      []app.Port{{Name: "http", ContainerPort: 8080}},
			Env:        []app.EnvVar{{Name: "LOG_LEVEL", Value: "info"}, {Name: "REGION", Value: "eu"}},
			Secrets:    []app.Secret{{Name: "API_KEY"}},
			Health:     &app.HealthCheck{},
			Domains:    []app.Domain{{Host: "shop.example.com"}},
			Resources:  app.Resources{CPUMHz: 200, MemoryMB: 128, MemoryMaxMB: 512},
		}},
	}
}

// scheduleMultiApp has two services with ports, so the app shares names.
func scheduleMultiApp() app.App {
	return app.App{
		ID:   "rates",
		Name: "rates",
		Services: []app.Service{
			{Name: "api", Image: "acme/rates:1", Ports: []app.Port{{Name: "http", ContainerPort: 8080}}, Health: &app.HealthCheck{}},
			{Name: "cache", Image: "redis:7", Ports: []app.Port{{Name: "redis", ContainerPort: 6379}}},
		},
	}
}

// TestScheduleRunJob compares run jobs with their golden files.
func TestScheduleRunJob(t *testing.T) {
	one := scheduleApp()
	multi := scheduleMultiApp()
	cases := []struct {
		name string
		job  *api.Job
	}{
		{"schedule-run", ScheduleRunJob(one, "r1", one.Services[0], pinnedWorker, []string{"node", "scripts/sync-rates.js", "--full"}, 512, labSettings(), map[string]bool{"ghcr.io": true}, false)},
		{"schedule-run-multi", ScheduleRunJob(multi, "r2", multi.Services[0], pinnedRates, []string{"rates-report"}, 256, labSettings(), nil, false)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.MarshalIndent(tc.job, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			path := filepath.Join("testdata", tc.name+".golden.json")
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (run with -update to create it): %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs; run with -update and read the diff", path)
			}
		})
	}
}

// TestScheduleRunJobShape checks what the golden files can't say by looking:
// nothing takes traffic, the command replaces the service's own, the run is
// never retried and the secrets stay out of the job.
func TestScheduleRunJobShape(t *testing.T) {
	one := scheduleApp()
	svc := one.Services[0]
	command := []string{"node", "scripts/sync-rates.js", "--full"}
	j := ScheduleRunJob(one, "r1", svc, pinnedWorker, command, 512, labSettings(), map[string]bool{"ghcr.io": true}, false)

	if *j.ID != "shop_run-r1" || *j.ID != ScheduleRunJobID("shop", "r1") || *j.Type != "batch" || j.Periodic != nil {
		t.Errorf("job = %s %s periodic %v", *j.ID, *j.Type, j.Periodic)
	}
	if j.Meta["caravana.app"] != "shop" || j.Meta["caravana.service"] != "web" || j.Meta["caravana.run"] != "r1" {
		t.Errorf("meta = %v", j.Meta)
	}
	if ScheduleRunVariablePath(*j.ID) != "nomad/jobs/shop_run-r1" || !strings.HasPrefix(*j.ID, AppJobPrefix("shop")) {
		t.Errorf("variable path %q, job %q", ScheduleRunVariablePath(*j.ID), *j.ID)
	}

	tg := j.TaskGroups[0]
	if *tg.Name != "web" || len(tg.Tasks) != 3 || tg.Tasks[1].Name != namesTaskName || tg.Tasks[2].Name != LingerTask {
		t.Fatalf("group %s with %d tasks", *tg.Name, len(tg.Tasks))
	}
	// No traffic by construction: no registration, no port, no volume.
	if len(tg.Services) != 0 {
		t.Errorf("services = %+v", tg.Services)
	}
	for _, n := range tg.Networks {
		if len(n.DynamicPorts) != 0 || len(n.ReservedPorts) != 0 {
			t.Errorf("network has ports: %+v", n)
		}
	}
	if len(tg.Volumes) != 0 || len(tg.Tasks[0].VolumeMounts) != 0 {
		t.Error("the run mounts a volume")
	}
	if *tg.RestartPolicy.Attempts != 0 || *tg.ReschedulePolicy.Attempts != 0 {
		t.Error("a failed run would be retried")
	}

	task := tg.Tasks[0]
	if task.Name != "web" || task.Driver != "docker" {
		t.Errorf("task = %s %s", task.Name, task.Driver)
	}
	if got := task.Config["image"]; got != pinnedWorker {
		t.Errorf("image = %v", got)
	}
	// The command runs behind the linger wrapper, with the busybox the linger task copied.
	if got := task.Config["entrypoint"]; !reflect.DeepEqual(got, []string{LingerBusybox, "sh", "-c"}) {
		t.Errorf("entrypoint = %#v", got)
	}
	wantArgs := lingerArgs(LingerBusybox+" sleep", LingerNotFound, "node", "scripts/sync-rates.js", "--full")
	if got := task.Config["args"]; !reflect.DeepEqual(got, wantArgs) {
		t.Errorf("args = %#v", got)
	}
	linger := tg.Tasks[2]
	if linger.Lifecycle == nil || linger.Lifecycle.Hook != "prestart" || linger.Lifecycle.Sidecar {
		t.Errorf("linger lifecycle = %+v, want a prestart that ends", linger.Lifecycle)
	}
	if linger.Config["image"] != DefaultLingerImage || linger.Config["cap_drop"] == nil {
		t.Errorf("linger config = %v, want the linger image with the helper security", linger.Config)
	}
	if _, ok := task.Config["command"]; ok {
		t.Error("the service's own command is still set")
	}
	if got := task.Config["auth"]; !reflect.DeepEqual(got, wantAuth("ghcr.io")) {
		t.Errorf("auth = %#v", got)
	}
	if !reflect.DeepEqual(task.Env, map[string]string{"LOG_LEVEL": "info", "REGION": "eu"}) {
		t.Errorf("env = %v", task.Env)
	}
	if len(task.Templates) != 1 || !strings.Contains(*task.Templates[0].EmbeddedTmpl, `nomadVar "nomad/jobs/shop_run-r1"`) {
		t.Errorf("templates = %+v", task.Templates)
	}
	// The service's own secrets template is not used: the run's variable is.
	if strings.Contains(*task.Templates[0].EmbeddedTmpl, "nomad/jobs/shop/web") {
		t.Error("the run reads the app's own variable")
	}
	r := task.Resources
	if *r.CPU != 200 || *r.MemoryMB != 512 || *r.MemoryMaxMB != 512 {
		t.Errorf("resources = cpu %d mem %d max %d", *r.CPU, *r.MemoryMB, *r.MemoryMaxMB)
	}
	if task.KillTimeout == nil || task.KillTimeout.Seconds() != 10 {
		t.Errorf("kill timeout = %v", task.KillTimeout)
	}
	if task.LogConfig == nil || *task.LogConfig.MaxFiles != 2 || *task.LogConfig.MaxFileSizeMB != 1 {
		t.Errorf("log config = %+v", task.LogConfig)
	}

	// A command of one word is the wrapper's whole command.
	j = ScheduleRunJob(one, "r3", svc, pinnedWorker, []string{"migrate"}, 256, labSettings(), nil, false)
	task = j.TaskGroups[0].Tasks[0]
	if !reflect.DeepEqual(task.Config["args"], lingerArgs(LingerBusybox+" sleep", LingerNotFound, "migrate")) {
		t.Errorf("args = %#v", task.Config["args"])
	}
	if _, ok := task.Config["auth"]; ok {
		t.Error("a public image has an auth block")
	}
}

// TestScheduleRunJobMemory: the ceiling is the service's, never below the
// reservation of the run.
func TestScheduleRunJobMemory(t *testing.T) {
	one := scheduleApp()
	svc := one.Services[0] // reserves 128, ceiling 512
	for _, tc := range []struct{ memoryMB, wantMax int }{
		{256, 512},
		{512, 512},
		{1024, 1024},
		{2048, 2048},
	} {
		j := ScheduleRunJob(one, "r", svc, pinnedWorker, []string{"x"}, tc.memoryMB, labSettings(), nil, false)
		r := j.TaskGroups[0].Tasks[0].Resources
		if *r.MemoryMB != tc.memoryMB || *r.MemoryMaxMB != tc.wantMax {
			t.Errorf("memoryMB %d: reserves %d, ceiling %d, want ceiling %d", tc.memoryMB, *r.MemoryMB, *r.MemoryMaxMB, tc.wantMax)
		}
	}

	// A service with no resources of its own gets the installation's defaults.
	svc.Resources = app.Resources{}
	j := ScheduleRunJob(one, "r", svc, pinnedWorker, []string{"x"}, 128, labSettings(), nil, false)
	r := j.TaskGroups[0].Tasks[0].Resources
	if *r.CPU != 100 || *r.MemoryMB != 128 || *r.MemoryMaxMB != 256 {
		t.Errorf("default resources = cpu %d mem %d max %d", *r.CPU, *r.MemoryMB, *r.MemoryMaxMB)
	}
}

// TestScheduleRunJobNames: a run resolves names like the service's copies,
// with the sidecar after the service's task, in any app.
func TestScheduleRunJobNames(t *testing.T) {
	multi := scheduleMultiApp()
	j := ScheduleRunJob(multi, "r", multi.Services[0], pinnedRates, []string{"x"}, 256, labSettings(), nil, false)
	tasks := j.TaskGroups[0].Tasks
	if len(tasks) != 3 || tasks[0].Name != "api" || tasks[1].Name != namesTaskName || tasks[2].Name != LingerTask {
		t.Fatalf("tasks = %d", len(tasks))
	}
	if !tasks[1].Lifecycle.Sidecar || tasks[1].Lifecycle.Hook != "prestart" {
		t.Errorf("sidecar lifecycle = %+v", tasks[1].Lifecycle)
	}
	if len(j.TaskGroups[0].Services) != 0 {
		t.Error("the run registers a service")
	}

	one := scheduleApp()
	j = ScheduleRunJob(one, "r", one.Services[0], pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	if tasks := j.TaskGroups[0].Tasks; len(tasks) != 3 || tasks[1].Name != namesTaskName || tasks[2].Name != LingerTask {
		t.Errorf("a one-service app's run has %d tasks, want the service, names and linger", len(tasks))
	}
}

// TestScheduleRunJobHoldsNoSecret: the stored env is plain env; a secret's
// value is never an input here, and the job names the variable only.
func TestScheduleRunJobHoldsNoSecret(t *testing.T) {
	one := scheduleApp()
	one.Services[0].Secrets = []app.Secret{{Name: "API_KEY", Value: new("s3cr3t-marker")}}
	j := ScheduleRunJob(one, "r1", one.Services[0], pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("s3cr3t-marker")) {
		t.Error("the job holds a secret value")
	}
}

// TestScheduleRunJobIdentities: a run's task gets the same identity blocks as
// the service's copies (spec 038), and a service without any gets none.
func TestScheduleRunJobIdentities(t *testing.T) {
	one := scheduleApp()
	svc := one.Services[0]
	j := ScheduleRunJob(one, "r1", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	if got := j.TaskGroups[0].Tasks[0].Identities; got != nil {
		t.Errorf("a service without identities: run task has %d, want none", len(got))
	}

	svc.Identities = []app.Identity{
		{Name: "bella", Audience: []string{"bella-spiffe/env-1"}},
		{Name: "billing", Audience: []string{"billing"}, TTLSeconds: 120},
	}
	j = ScheduleRunJob(one, "r2", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	got := j.TaskGroups[0].Tasks[0].Identities
	want := workloadIdentities(svc)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("run identities = %+v, want the service's %+v", got, want)
	}
	if len(got) != 2 || got[0].Name != "bella" || got[0].TTL != time.Hour || got[1].TTL != 2*time.Minute || !got[1].File {
		t.Errorf("run identities = %+v", got)
	}
}

// TestScheduleRunJobDNS: a run's group gets the service's DNS settings, and a
// service without any gets none.
func TestScheduleRunJobDNS(t *testing.T) {
	one := scheduleApp()
	svc := one.Services[0]
	j := ScheduleRunJob(one, "r1", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	if got := j.TaskGroups[0].Networks[0].DNS; got != nil {
		t.Errorf("a service without dns: run has %+v, want none", got)
	}

	svc.DNS = &app.DNS{Servers: []string{"1.1.1.1"}, Searches: []string{"corp.example"}, Options: []string{"ndots:2"}}
	j = ScheduleRunJob(one, "r2", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	got := j.TaskGroups[0].Networks[0].DNS
	want := &api.DNSConfig{Servers: []string{"1.1.1.1"}, Searches: []string{"corp.example"}, Options: []string{"ndots:2"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("run dns = %+v, want %+v", got, want)
	}
}

// TestScheduleRunJobPlacement: a run's group carries the service's placement
// blocks, so a run can't start on a server the service avoids, and a service
// without placement gets none.
func TestScheduleRunJobPlacement(t *testing.T) {
	one := scheduleApp()
	svc := one.Services[0]
	j := ScheduleRunJob(one, "r1", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	if g := j.TaskGroups[0]; len(g.Constraints) != 0 || len(g.Affinities) != 0 {
		t.Errorf("a service without placement: run has %v and %v, want none", g.Constraints, g.Affinities)
	}

	svc.Placement = &app.Placement{
		Require: map[string]string{"ssd": "true"},
		Prefer:  []app.Preference{{Label: "region", Value: "eu"}},
		Avoid:   []string{"three"},
	}
	j = ScheduleRunJob(one, "r2", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	g := j.TaskGroups[0]
	wantC, wantA := placementBlocks(svc)
	if len(wantC) != 2 || len(wantA) != 1 {
		t.Fatalf("placementBlocks gave %d constraints and %d affinities, want 2 and 1", len(wantC), len(wantA))
	}
	if !reflect.DeepEqual(g.Constraints, wantC) || !reflect.DeepEqual(g.Affinities, wantA) {
		t.Errorf("run has constraints %+v, affinities %+v; want %+v, %+v", g.Constraints, g.Affinities, wantC, wantA)
	}
}

// TestScheduleRunJobPublishedPorts: a run has no ports and no update block,
// even for a service that publishes one (spec 041): the port belongs to the
// service's own copy.
func TestScheduleRunJobPublishedPorts(t *testing.T) {
	one := scheduleApp()
	svc := one.Services[0]
	svc.Ports = []app.Port{{Name: "turn", ContainerPort: 3478, Protocol: app.ProtocolTCPUDP, Published: 3478}}
	svc.Health = &app.HealthCheck{}
	j := ScheduleRunJob(one, "r1", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	n := j.TaskGroups[0].Networks[0]
	if len(n.DynamicPorts) != 0 || len(n.ReservedPorts) != 0 {
		t.Errorf("run network = %+v, want no ports", n)
	}
}

// TestScheduleRunJobLimits: a run has its service's ulimits and sysctls in the docker config, and a service
// without any gets neither.
func TestScheduleRunJobLimits(t *testing.T) {
	one := scheduleApp()
	svc := one.Services[0]
	j := ScheduleRunJob(one, "r1", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	for _, k := range []string{"ulimit", "sysctl"} {
		if _, ok := j.TaskGroups[0].Tasks[0].Config[k]; ok {
			t.Errorf("a service without limits: run has %s", k)
		}
	}

	svc.Ulimits = map[string]app.Ulimit{"nofile": {Soft: 4096, Hard: 8192}}
	svc.Sysctls = map[string]string{"net.core.somaxconn": "512"}
	j = ScheduleRunJob(one, "r2", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	cfg := j.TaskGroups[0].Tasks[0].Config
	if got, want := cfg["ulimit"], []map[string]any{{"nofile": "4096:8192"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("run ulimit = %v, want %v", got, want)
	}
	if got, want := cfg["sysctl"], []map[string]any{{"net.core.somaxconn": "512"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("run sysctl = %v, want %v", got, want)
	}
}

// TestScheduleRunJobFiles: a run has its service's files: the same mounts, content files as templates, and
// secret files read from the run's own variable, which the run's environment template skips.
func TestScheduleRunJobFiles(t *testing.T) {
	one := scheduleApp()
	svc := one.Services[0]
	svc.Secrets = []app.Secret{{Name: "TLS_KEY"}, {Name: "API_KEY"}}
	svc.Files = []app.File{{Path: "/etc/app.yml", Content: "a: 1\n"}, {Path: "/certs/key", Secret: "TLS_KEY", Mode: "0400"}}
	j := ScheduleRunJob(one, "r1", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	task := j.TaskGroups[0].Tasks[0]

	wantMounts := []map[string]any{
		{"type": "bind", "target": "/etc/app.yml", "source": "local/caravana-files/0", "readonly": true},
		{"type": "bind", "target": "/certs/key", "source": "secrets/caravana-files/1", "readonly": true},
	}
	if got := task.Config["mount"]; !reflect.DeepEqual(got, wantMounts) {
		t.Errorf("mount = %v, want %v", got, wantMounts)
	}
	if len(task.Templates) != 3 {
		t.Fatalf("templates = %d, want the environment's and one per file", len(task.Templates))
	}
	env, content, secret := task.Templates[0], task.Templates[1], task.Templates[2]
	if !strings.Contains(*env.EmbeddedTmpl, `{{ if not (eq .K "TLS_KEY") }}`) {
		t.Errorf("the run's environment template doesn't skip the file's secret: %s", *env.EmbeddedTmpl)
	}
	runVar := ScheduleRunVariablePath(*j.ID)
	if !strings.Contains(*env.EmbeddedTmpl, runVar) || !strings.Contains(*secret.EmbeddedTmpl, runVar) || !strings.Contains(*secret.EmbeddedTmpl, `eq .K "TLS_KEY"`) {
		t.Errorf("the run's templates don't read the run's variable %s:\n%s\n%s", runVar, *env.EmbeddedTmpl, *secret.EmbeddedTmpl)
	}
	if *content.EmbeddedTmpl != "a: 1\n" || *content.DestPath != "local/caravana-files/0" || *secret.DestPath != "secrets/caravana-files/1" || *secret.Perms != "0400" {
		t.Errorf("file templates = %+v and %+v", content, secret)
	}

	// A service without files has no mount and the one template it had.
	svc.Files = nil
	j = ScheduleRunJob(one, "r2", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, false)
	if _, ok := j.TaskGroups[0].Tasks[0].Config["mount"]; ok || len(j.TaskGroups[0].Tasks[0].Templates) != 1 {
		t.Errorf("a run of a service without files has %+v", j.TaskGroups[0].Tasks[0])
	}
}

// TestFilesDelimiters: the delimiters are the first pair neither of which is in the content.
func TestFilesDelimiters(t *testing.T) {
	for content, want := range map[string][2]string{
		"":                          {"[[cv0", "cv0]]"},
		"{{ a }} ${b} [[x]]":        {"[[cv0", "cv0]]"},
		"a [[cv0 b":                 {"[[cv1", "cv1]]"},
		"a cv0]] b":                 {"[[cv1", "cv1]]"},
		"[[cv0 cv1]] [[cv2 cv0]] c": {"[[cv3", "cv3]]"},
	} {
		if l, r := filesDelimiters(content); l != want[0] || r != want[1] {
			t.Errorf("filesDelimiters(%q) = %s %s, want %s %s", content, l, r, want[0], want[1])
		}
	}
}
