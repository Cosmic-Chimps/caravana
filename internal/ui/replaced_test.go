package ui

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/store"
)

func replacedRec(status store.Status, id string, markers map[string]string) store.DeploymentRecord {
	rec := store.DeploymentRecord{Status: status, Markers: markers}
	rec.Deployment.ID = id
	return rec
}

func TestReplacedSentence(t *testing.T) {
	tests := []struct {
		name string
		rec  store.DeploymentRecord
		want string // "" means no sentence
	}{
		{"unknown markers say nothing", replacedRec(store.StatusHealthy, "d2", nil), ""},
		{"nothing replaced", replacedRec(store.StatusHealthy, "d2", map[string]string{"web": "d1"}),
			"No copy was replaced: the copies already running match this version. Restart restarts them."},
		{"nothing replaced and still running", replacedRec(store.StatusRunning, "d2", map[string]string{"web": "d1", "db": "d1"}),
			"No copy was replaced: the copies already running match this version. Restart restarts them."},
		// A count-only change makes a new version and adds or stops copies, but
		// replaces none: every marker stays, and the sentence stays true (the code
		// review's point 1; the designer's ruling chose words that hold for both).
		{"a count-only change", func() store.DeploymentRecord {
			rec := replacedRec(store.StatusHealthy, "d3", map[string]string{"web": "d1", "worker": "d2"})
			rec.JobVersion = new(uint64(4))
			return rec
		}(), "No copy was replaced: the copies already running match this version. Restart restarts them."},
		{"nothing replaced but failed", replacedRec(store.StatusFailed, "d2", map[string]string{"web": "d1"}), ""},
		{"the one service of an app", replacedRec(store.StatusHealthy, "d2", map[string]string{"web": "d2"}), ""},
		{"every service", replacedRec(store.StatusHealthy, "d1", map[string]string{"web": "d1", "db": "d1"}), ""},
		{"one of three", replacedRec(store.StatusHealthy, "d3", map[string]string{"weblate": "d3", "postgres": "d1", "valkey": "d2"}),
			"Replaced the copies of weblate; the copies of postgres and valkey kept running."},
		{"two of three", replacedRec(store.StatusHealthy, "d3", map[string]string{"web": "d3", "worker": "d3", "db": "d1"}),
			"Replaced the copies of web and worker; the copies of db kept running."},
		{"a reverted one says nothing", replacedRec(store.StatusReverted, "d3", map[string]string{"web": "d3", "db": "d1"}), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := replacedSentence(tt.rec).String(); got != tt.want {
				t.Errorf("replacedSentence = %q, want %q", got, tt.want)
			}
		})
	}

	// The service names are in mono.
	rec := replacedRec(store.StatusHealthy, "d3", map[string]string{"weblate": "d3", "postgres": "d1", "valkey": "d2"})
	var monos []string
	for _, p := range replacedSentence(rec) {
		if p.Mono {
			monos = append(monos, p.Text)
		}
	}
	if !reflect.DeepEqual(monos, []string{"weblate", "postgres", "valkey"}) {
		t.Errorf("mono names = %v", monos)
	}
}

// A deployment that replaced nothing has no rollout of its own: its Roll out stage says so.
func TestStagesOfADeploymentThatReplacedNothing(t *testing.T) {
	rec := replacedRec(store.StatusHealthy, "d2", map[string]string{"web": "d1"})
	rec.JobVersion = new(uint64(0))
	stages := stagesOf(rec, nil)
	if got := stages[1]; got.Mark != "healthy" || got.Value != nothingToReplace {
		t.Errorf("Roll out = %+v, want done with %q", got, nothingToReplace)
	}
	if got := stages[2]; got.Mark != "healthy" {
		t.Errorf("Live = %+v, want done", got)
	}

	rec.Status = store.StatusRunning
	if got := stagesOf(rec, nil)[1]; got.Mark != "rolling" || got.Value != nothingToReplace {
		t.Errorf("Roll out while running = %+v, want active with %q", got, nothingToReplace)
	}

	// A deployment that replaced a service keeps the duration.
	rec = replacedRec(store.StatusHealthy, "d2", map[string]string{"web": "d2"})
	rec.JobVersion = new(uint64(1))
	if got := stagesOf(rec, nil)[1]; got.Value == nothingToReplace {
		t.Errorf("Roll out = %+v, want a duration", got)
	}
}

// Configure › Services says the other services "are left as they are": a save of
// one service's form registers a job whose other group keeps its marker, and the
// deployments page says what was replaced.
func TestSaveOfOneServiceLeavesTheOtherAlone(t *testing.T) {
	e := editEnv(t)
	first := e.deployments(t, "duo")[0]
	e.Nomad.SetStable("duo", 0)

	// Configure › Services has one form per service: save the worker's.
	_, services := e.get(t, "/apps/duo/configure/services")
	var worker plainForm
	for _, f := range formsIn(services) {
		if f.Action == "/apps/duo/configure" && f.Values.Has("svc.worker.form") {
			worker = f
		}
	}
	resp, body := e.submit(t, worker, url.Values{"svc.worker.memory": {"192"}})
	if resp.StatusCode != 303 {
		t.Fatalf("POST = %d:\n%s", resp.StatusCode, body)
	}
	recs := e.deployments(t, "duo")
	e.waitDeploy(t, recs[0].Deployment.ID)
	recs = e.deployments(t, "duo")

	job := e.Nomad.Job("duo")
	got := map[string]string{}
	for _, g := range job.TaskGroups {
		got[*g.Name] = g.Meta[nomadjob.MetaDeployment]
	}
	want := map[string]string{"web": first.Deployment.ID, "worker": recs[0].Deployment.ID}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("group markers = %v, want %v: only the worker changed", got, want)
	}
	if !reflect.DeepEqual(recs[0].Markers, want) {
		t.Errorf("the record's markers = %v, want %v", recs[0].Markers, want)
	}

	resp, page := e.get(t, "/apps/duo/deployments")
	if resp.StatusCode != 200 {
		t.Fatalf("GET deployments = %d", resp.StatusCode)
	}
	if !strings.Contains(text(page), "Replaced the copies of worker; the copies of web kept running.") {
		t.Errorf("the history doesn't say what the save replaced:\n%s", text(page))
	}
}
