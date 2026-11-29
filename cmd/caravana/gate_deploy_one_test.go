package main

// The deploy-one-service gate step (task sg56): a deploy replaces the copies of the
// services it changes and no others, a deploy that changes nothing makes no job
// version, a failed deploy of one service reverts only that service, and a restart
// of Caravana in the middle of a rollout still finds its job version. It is in its own
// file only because gate_test.go is long; runGate lists it with the other steps.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"
)

// oneApp is what the step changes between deploys: the three services of the app, each a busybox
// httpd. db serves a file from a volume (so it deploys stop-then-start and its copy is not to be
// touched by a deploy of another service); cache has nothing; web has a health check, a secret
// and the settings the step changes.
type oneApp struct {
	webInterval string // web's health check interval
	webPath     string // web's health check path
	secret      string // the value of web's GATE_ONE
	cacheImage  string
	cacheCopies int // 0: cache's default, one copy
}

func (o oneApp) body() string {
	res := map[string]int{"memoryMB": 32, "memoryMaxMB": 64}
	serve := func(name, dir string) map[string]any {
		return map[string]any{
			"name": name, "image": "busybox:1.37", "command": "sh",
			"args":      []string{"-c", "mkdir -p " + dir + "; echo " + name + " > " + dir + "/index.html; exec httpd -f -p 8080 -h " + dir},
			"ports":     []map[string]any{{"name": "http", "containerPort": 8080}},
			"resources": res,
		}
	}
	db := serve("db", "/data/www")
	db["volumes"] = []map[string]any{{"name": "data", "path": "/data"}}
	db["health"] = map[string]any{"interval": "5s", "timeout": "2s"}
	cache := serve("cache", "/www")
	cache["image"] = o.cacheImage
	if o.cacheCopies > 0 {
		cache["replicas"] = o.cacheCopies
	}
	cache["health"] = map[string]any{"interval": "5s", "timeout": "2s"}
	web := serve("web", "/www")
	web["health"] = map[string]any{"path": o.webPath, "interval": o.webInterval, "timeout": "2s"}
	web["secrets"] = []map[string]any{{"name": "GATE_ONE", "value": o.secret}}
	return labApp(db, cache, web)
}

// oneStep is the state the step shares across its parts.
type oneStep struct {
	g  *gate
	id string
}

// copies is the running copies of the app, by service (task group): their allocation IDs, sorted.
func (s oneStep) copies(t *testing.T) map[string][]string {
	t.Helper()
	stubs, _, err := s.g.target.Nomad.Jobs().Allocations(s.id, false, nil)
	if err != nil {
		t.Fatalf("list the copies of %s: %v", s.id, err)
	}
	out := map[string][]string{}
	for _, st := range stubs {
		if st.DesiredStatus == "run" && st.ClientStatus == "running" {
			out[st.TaskGroup] = append(out[st.TaskGroup], st.ID)
		}
	}
	for _, ids := range out {
		slices.Sort(ids)
	}
	return out
}

// settled waits until each service runs exactly one copy, and returns them.
func (s oneStep) settled(t *testing.T) map[string][]string {
	t.Helper()
	return s.settledWith(t, 1)
}

// settledWith waits until db and web run one copy each and cache runs cacheCopies.
func (s oneStep) settledWith(t *testing.T, cacheCopies int) map[string][]string {
	t.Helper()
	var got map[string][]string
	waitFor(t, fmt.Sprintf("one running copy of db and web and %d of cache in %s", cacheCopies, s.id), 3*time.Minute, func() bool {
		got = s.copies(t)
		return len(got) == 3 && len(got["db"]) == 1 && len(got["cache"]) == cacheCopies && len(got["web"]) == 1
	})
	return got
}

// stable waits until the live job version is Stable: Nomad then trusts it, and a deploy that
// changes nothing makes no version. Stable is set when the rollout ends well, a moment after
// the deployment says healthy.
func (s oneStep) stable(t *testing.T) *api.Job {
	t.Helper()
	var job *api.Job
	waitFor(t, s.id+"'s live job version to be stable", 2*time.Minute, func() bool {
		j, _, err := s.g.target.Nomad.Jobs().Info(s.id, nil)
		if err != nil || j.Stable == nil || !*j.Stable {
			return false
		}
		job = j
		return true
	})
	return job
}

// deploy posts the app and returns the deployment, which has ended by the time it returns.
func (s oneStep) deploy(t *testing.T, o oneApp, within time.Duration) gateDeployment {
	t.Helper()
	raw := s.g.sendWant(t, http.StatusAccepted, http.MethodPost, "/v1/apps/"+s.id+"/deployments", o.body())
	var d gateDeployment
	if err := json.Unmarshal(raw, &d); err != nil || d.ID == "" {
		t.Fatalf("deploy %s: %s", s.id, raw)
	}
	return s.g.waitFinalOf(t, s.id, d.ID, within)
}

// replaced reads the services a deployment replaced.
func replaced(t *testing.T, d gateDeployment) []string {
	t.Helper()
	if d.ReplacedServices == nil {
		t.Fatalf("deployment %s has no replacedServices, want the list", d.ID)
	}
	out := slices.Clone(*d.ReplacedServices)
	slices.Sort(out)
	return out
}

// untouched checks that the services (other than the ones named) have the copies they had.
func untouched(t *testing.T, when string, before, after map[string][]string, services ...string) {
	t.Helper()
	for _, svc := range services {
		if !slices.Equal(before[svc], after[svc]) {
			t.Errorf("%s: %s's copies went from %v to %v, want them untouched", when, svc, before[svc], after[svc])
		}
	}
}

// startedAt is when the service's task started in the copy, and how many times it restarted
// or was killed.
func (s oneStep) startedAt(t *testing.T, copyID, task string) (time.Time, int) {
	t.Helper()
	alloc, _, err := s.g.target.Nomad.Allocations().Info(copyID, nil)
	if err != nil {
		t.Fatalf("read copy %s: %v", copyID, err)
	}
	st := alloc.TaskStates[task]
	if st == nil {
		t.Fatalf("copy %s has no task %s", copyID, task)
	}
	disturbed := st.Restarts
	for _, ev := range st.Events {
		if ev.Type == api.TaskKilling || ev.Type == api.TaskRestarting || ev.Type == api.TaskRestartSignal {
			disturbed++
		}
	}
	return st.StartedAt, int(disturbed)
}

func (g *gate) deployOneServiceStep(t *testing.T) {
	s := oneStep{g: g, id: "lab-one-" + g.run[len(g.run)-6:]}
	remove := func() {
		if resp, err := g.apiRequest(http.MethodDelete, "/v1/apps/"+s.id, "", ""); err == nil {
			resp.Body.Close()
		}
	}
	remove()
	t.Cleanup(remove)

	cur := oneApp{webInterval: "5s", webPath: "/", secret: "one-v1", cacheImage: "busybox:1.37"}
	if d := s.deploy(t, cur, 6*time.Minute); d.Status != "healthy" {
		t.Fatalf("the first deploy ended %s: %s", d.Status, d.Error)
	}
	first := s.settled(t)
	s.stable(t)
	dbStart, _ := s.startedAt(t, first["db"][0], "db")

	// 1. Only web's health check changes: web's copy is replaced, db's and cache's are not.
	cur.webInterval = "6s"
	d := s.deploy(t, cur, 6*time.Minute)
	if d.Status != "healthy" || !slices.Equal(replaced(t, d), []string{"web"}) {
		t.Fatalf("a changed health check: %s (%s), replacedServices %v; want healthy and [web]", d.Status, d.Error, d.ReplacedServices)
	}
	after := s.settled(t)
	untouched(t, "web's health check changed", first, after, "db", "cache")
	if slices.Equal(first["web"], after["web"]) {
		t.Errorf("web kept its copy %v after its health check changed", first["web"])
	}
	if start, disturbed := s.startedAt(t, after["db"][0], "db"); !start.Equal(dbStart) || disturbed != 0 {
		t.Errorf("db's task started %v and was disturbed %d times, want it started %v and left alone (the volume service)", start, disturbed, dbStart)
	}
	s.stable(t)

	// 2. Only web's secret changes: web rolls, the others keep their copies, and the new
	// copy has the new value.
	cur.secret = "one-v2"
	d = s.deploy(t, cur, 6*time.Minute)
	if d.Status != "healthy" || !slices.Equal(replaced(t, d), []string{"web"}) {
		t.Fatalf("a changed secret: %s (%s), replacedServices %v; want healthy and [web]", d.Status, d.Error, d.ReplacedServices)
	}
	second := s.settled(t)
	untouched(t, "web's secret changed", after, second, "db", "cache")
	if slices.Equal(after["web"], second["web"]) {
		t.Errorf("web kept its copy %v after its secret changed", after["web"])
	}
	run, rawRun, _ := g.runIn(t, s.id, second["web"][0], "printenv", "GATE_ONE")
	if run.ExitCode == nil || *run.ExitCode != 0 || strings.TrimSpace(run.Stdout) != "one-v2" {
		t.Errorf("printenv GATE_ONE in web's new copy = %s, want exit 0 and the new value", rawRun)
	}
	live := s.stable(t)
	oldVersions := *live.Version

	// 3. The same body again: a new deployment record, no new job version, healthy, nothing replaced.
	d = s.deploy(t, cur, 3*time.Minute)
	if d.Status != "healthy" || d.JobVersion == nil || *d.JobVersion != oldVersions || len(replaced(t, d)) != 0 {
		t.Fatalf("the same body again: %s (%s), job version %v, replacedServices %v; want healthy at the live version %d, replacing nothing",
			d.Status, d.Error, d.JobVersion, d.ReplacedServices, oldVersions)
	}
	versions, _, _, err := g.target.Nomad.Jobs().Versions(s.id, false, nil)
	if err != nil || len(versions) == 0 || *versions[0].Version != oldVersions {
		t.Errorf("Nomad's newest version is %v (%v) after a deploy of nothing, want it still %d", versions, err, oldVersions)
	}
	untouched(t, "a deploy of nothing", second, s.settled(t), "db", "cache", "web")

	// 4. A deploy whose web can't pass its health check ends reverted; the other services keep
	// their copies throughout, and web's marker is what it was.
	webMarker := groupMarker(live, "web")
	broken := cur
	broken.webPath = "/does-not-exist"
	// Nomad fails it at its deadline, as brokenReverts waits.
	d = s.deploy(t, broken, 12*time.Minute)
	if d.Status != "reverted" || !strings.Contains(d.Error, "rolling back to job version") {
		t.Errorf("a web that can't pass its check ended %s (%q), want reverted with Nomad's rollback description", d.Status, d.Error)
	}
	final := s.settled(t)
	untouched(t, "web's failed deploy", second, final, "db", "cache")
	job, _, err := g.target.Nomad.Jobs().Info(s.id, nil)
	if err != nil || groupMarker(job, "web") != webMarker {
		t.Errorf("after the revert web's marker is %q (%v), want the one before the failed deploy, %q", groupMarker(job, "web"), err, webMarker)
	}
	s.stable(t)

	// 5. Caravana restarts while a rollout is going: the deployment still ends healthy, with its
	// job version recorded.
	if g.target.RestartCaravana == nil {
		t.Log("this target can't restart Caravana; the restart in the middle of a rollout isn't checked")
	} else {
		s.restartMidRollout(t, &cur, final)
	}

	// 6. A count-only change (the code review's point 3): cache goes 1 → 3 (a spread block comes
	// with a second copy, so cache is replaced), then 3 → 2, which changes only the count. That
	// version replaces nothing, Nomad still makes it Stable, and so the next deploy, of web,
	// replaces web alone: cache keeps both copies and db its one.
	cur.cacheCopies = 3
	if d = s.deploy(t, cur, 6*time.Minute); d.Status != "healthy" || !slices.Equal(replaced(t, d), []string{"cache"}) {
		t.Fatalf("cache to 3 copies: %s (%s), replacedServices %v; want healthy and [cache]", d.Status, d.Error, d.ReplacedServices)
	}
	s.settledWith(t, 3)
	s.stable(t)
	cur.cacheCopies = 2
	if d = s.deploy(t, cur, 6*time.Minute); d.Status != "healthy" || len(replaced(t, d)) != 0 {
		t.Fatalf("cache from 3 to 2 copies: %s (%s), replacedServices %v; want healthy, replacing nothing", d.Status, d.Error, d.ReplacedServices)
	}
	two := s.settledWith(t, 2)
	s.stable(t) // the point: a version that only lowered a count ends Stable
	cur.webInterval = "7s"
	if d = s.deploy(t, cur, 6*time.Minute); d.Status != "healthy" || !slices.Equal(replaced(t, d), []string{"web"}) {
		t.Fatalf("web after cache's count changed: %s (%s), replacedServices %v; want healthy and [web]", d.Status, d.Error, d.ReplacedServices)
	}
	untouched(t, "web changed after cache's count did", two, s.settledWith(t, 2), "db", "cache")
}

// restartMidRollout deploys a new cache image, restarts Caravana while the rollout goes, and
// checks the deployment still ends healthy with its job version, replacing cache alone.
func (s oneStep) restartMidRollout(t *testing.T, cur *oneApp, final map[string][]string) {
	t.Helper()
	g := s.g
	cur.cacheImage = "busybox:1.36"
	raw := g.sendWant(t, http.StatusAccepted, http.MethodPost, "/v1/apps/"+s.id+"/deployments", cur.body())
	var running gateDeployment
	if err := json.Unmarshal(raw, &running); err != nil || running.ID == "" {
		t.Fatalf("deploy a new cache image: %s", raw)
	}
	g.target.RestartCaravana(t)
	d := g.waitFinalOf(t, s.id, running.ID, 6*time.Minute)
	if d.Status != "healthy" || d.JobVersion == nil || !slices.Equal(replaced(t, d), []string{"cache"}) {
		t.Errorf("a deploy across a restart of Caravana: %s (%s), job version %v, replacedServices %v; want healthy with a version, replacing [cache]",
			d.Status, d.Error, d.JobVersion, d.ReplacedServices)
	}
	end := s.settled(t)
	untouched(t, "cache's new image", final, end, "db", "web")
	if slices.Equal(final["cache"], end["cache"]) {
		t.Errorf("cache kept its copy %v after its image changed", final["cache"])
	}
	s.stable(t)
}
