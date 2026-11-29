package deploy

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"
)

// The outputs are the ones Nomad's checks write (client/serviceregistration/checks): the dial error
// as Go words it, after "nomad: " for an HTTP check.
const (
	refusedTCP  = "dial tcp 10.99.0.1:28513: connect: connection refused"
	refusedHTTP = `nomad: Get "http://10.99.0.1:28513/": dial tcp 10.99.0.1:28513: connect: connection refused`
)

func TestChecksRefused(t *testing.T) {
	tests := []struct {
		name   string
		checks api.AllocCheckStatuses
		want   bool
	}{
		{"tcp check refused", api.AllocCheckStatuses{"a": {Status: "failure", Output: refusedTCP}}, true},
		{"http check refused", api.AllocCheckStatuses{"a": {Status: "failure", Output: refusedHTTP}}, true},
		{"pending and refused (a first try)", api.AllocCheckStatuses{"a": {Status: "pending", Output: refusedTCP}}, true},
		{"a 500 is no refusal", api.AllocCheckStatuses{"a": {Status: "failure", Output: "nomad: http ok", StatusCode: 500}}, false},
		{"a timeout is no refusal", api.AllocCheckStatuses{"a": {Status: "failure", Output: "dial tcp 10.99.0.1:28513: i/o timeout"}}, false},
		{"passing", api.AllocCheckStatuses{"a": {Status: "success", Output: "nomad: tcp ok"}}, false},
		{"no checks", api.AllocCheckStatuses{}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := checksRefused(tc.checks); got != tc.want {
				t.Errorf("checksRefused = %v, want %v", got, tc.want)
			}
		})
	}
}

// RefusedChecks reads the checks of the version's copies whose service task runs, and names the
// services whose checks were refused.
func TestRefusedChecks(t *testing.T) {
	running := func(group string) map[string]*api.TaskState {
		return map[string]*api.TaskState{group: {State: "running"}}
	}
	refused := api.AllocCheckStatuses{"c": {Status: "failure", Output: refusedHTTP}}

	d, _, nomad := newTestDeployer(t)
	nomad.SetCopies("blog",
		api.AllocationListStub{ID: "web1", TaskGroup: "web", JobVersion: 3, ClientStatus: "running", DesiredStatus: "run", TaskStates: running("web")},
		api.AllocationListStub{ID: "api1", TaskGroup: "api", JobVersion: 3, ClientStatus: "running", DesiredStatus: "run", TaskStates: running("api")},
		// Another version's copy, a task between two runs, a copy told to stop and a pending one aren't read.
		api.AllocationListStub{ID: "old1", TaskGroup: "old", JobVersion: 2, ClientStatus: "running", DesiredStatus: "run", TaskStates: running("old")},
		api.AllocationListStub{ID: "crash1", TaskGroup: "crash", JobVersion: 3, ClientStatus: "running", DesiredStatus: "run",
			TaskStates: map[string]*api.TaskState{"crash": {State: "pending"}}},
		api.AllocationListStub{ID: "stop1", TaskGroup: "stop", JobVersion: 3, ClientStatus: "running", DesiredStatus: "stop", TaskStates: running("stop")},
		api.AllocationListStub{ID: "pend1", TaskGroup: "pend", JobVersion: 3, ClientStatus: "pending", TaskStates: running("pend")},
	)
	for _, id := range []string{"web1", "old1", "crash1", "stop1", "pend1"} {
		nomad.SetChecks(id, refused)
	}
	nomad.SetChecks("api1", api.AllocCheckStatuses{"c": {Status: "failure", Output: "nomad: http ok", StatusCode: 503}})

	got, read, err := d.RefusedChecks(context.Background(), "blog", 3)
	if err != nil || !read {
		t.Fatalf("RefusedChecks = %v, read %v, %v", got, read, err)
	}
	if want := map[string]bool{"web": true}; !maps.Equal(got, want) {
		t.Errorf("RefusedChecks = %v, want %v", got, want)
	}

	// No copy answered with checks: nothing was seen.
	if got, read, err := d.RefusedChecks(context.Background(), "blog", 9); err != nil || read || len(got) != 0 {
		t.Errorf("another version: RefusedChecks = %v, read %v, %v; want nothing read", got, read, err)
	}
	nomad.FailChecks(500)
	if _, read, err := d.RefusedChecks(context.Background(), "blog", 3); err != nil || read {
		t.Errorf("checks unreadable: read %v, %v; want nothing read and no error", read, err)
	}
	nomad.FailChecks(0)
	nomad.Down()
	if _, _, err := d.RefusedChecks(context.Background(), "blog", 3); err == nil {
		t.Error("Nomad down: RefusedChecks = nil error, want one")
	}
}

// The copy list marks an unhealthy copy whose check was refused, inside a rollout or outside one.
func TestCopiesMarkRefused(t *testing.T) {
	no, yes := false, true
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	withCheck := func() *api.Job {
		j := jobOf("blog", "web", task("web", "", false))
		j.TaskGroups[0].Services = []*api.Service{{Name: "blog-web", Checks: []api.ServiceCheck{{Type: "http", Path: "/"}}}}
		return j
	}
	stub := func(ds *api.AllocDeploymentStatus, started time.Duration) api.AllocationListStub {
		return api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "running", DesiredStatus: "run",
			DeploymentStatus: ds, TaskStates: map[string]*api.TaskState{"web": {State: "running", StartedAt: now.Add(-started)}}}
	}
	tests := []struct {
		name       string
		deployment string
		stub       api.AllocationListStub
		output     string
		status     CopyStatus
		refused    bool
	}{
		{"unhealthy in its rollout, refused", api.DeploymentStatusRunning, stub(&api.AllocDeploymentStatus{Healthy: &no}, time.Minute), refusedHTTP, CopyUnhealthy, true},
		{"unhealthy in its rollout, a 500", api.DeploymentStatusRunning, stub(&api.AllocDeploymentStatus{Healthy: &no}, time.Minute), "nomad: http ok", CopyUnhealthy, false},
		{"outside a rollout, failing for 5 min, refused", "", stub(&api.AllocDeploymentStatus{Healthy: &yes}, 10*time.Minute), refusedHTTP, CopyUnhealthy, true},
		{"outside a rollout, just started, refused", "", stub(nil, 10*time.Second), refusedHTTP, CopyStarting, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			d.cache.now = func() time.Time { return now }
			nomad.AddForeignJob(withCheck())
			if tc.deployment != "" {
				nomad.SetDeployment("blog", 0, tc.deployment)
			}
			nomad.SetCopies("blog", tc.stub)
			nomad.SetChecks("c1", api.AllocCheckStatuses{"c": {Status: "failure", Output: tc.output, Group: "web"}})

			got, err := d.Copies(context.Background(), "blog")
			if err != nil || len(got) != 1 {
				t.Fatalf("Copies = %v, %v", got, err)
			}
			if got[0].Status != tc.status || got[0].Refused != tc.refused {
				t.Errorf("Copies: status %s refused %v, want %s %v", got[0].Status, got[0].Refused, tc.status, tc.refused)
			}
		})
	}
}
