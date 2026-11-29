package ui

import (
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// An unhealthy copy whose health check was refused says so on the Running tab, with the sentence that
// says why under the table; a copy failing its check another way doesn't.
func TestRunningTabSaysWhyACheckWasRefused(t *testing.T) {
	no := false
	for _, tc := range []struct {
		name, output string
		want         bool
	}{
		{"refused", `nomad: Get "http://10.99.0.1:28513/": dial tcp 10.99.0.1:28513: connect: connection refused`, true},
		{"a 503", "nomad: http ok", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newConsoleEnv(t)
			e.seed(t, blogApp(), seedDeploy{ID: "b1", Trigger: app.TriggerManual, Status: store.StatusRunning, Version: 0})
			e.Nomad.AddForeignJob(&api.Job{ID: new("blog"), Name: new("blog"), TaskGroups: []*api.TaskGroup{{
				Name:     new("web"),
				Services: []*api.Service{{Name: "blog-web", Checks: []api.ServiceCheck{{Type: "http", Path: "/"}}}},
				Tasks:    []*api.Task{{Name: "web", Driver: "docker"}},
			}}})
			e.Nomad.SetDeployment("blog", 0, api.DeploymentStatusRunning)
			e.Nomad.SetCopies("blog", api.AllocationListStub{ID: "c1", TaskGroup: "web", JobVersion: 0, ClientStatus: "running",
				DesiredStatus: "run", NodeName: "node-1", DeploymentStatus: &api.AllocDeploymentStatus{Healthy: &no},
				TaskStates: map[string]*api.TaskState{"web": {State: "running"}}})
			e.Nomad.SetChecks("c1", api.AllocCheckStatuses{"c": {Status: "failure", Output: tc.output, Group: "web"}})

			resp, body := e.get(t, "/parts/apps/blog/copies")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET copies = %d:\n%s", resp.StatusCode, body)
			}
			hint := "The service web refused connections on port 8080: it may be listening only on localhost. " +
				"Make it listen on 0.0.0.0 (HOST=0.0.0.0 for many frameworks)."
			for _, want := range []string{"refused connections</span>", `<p class="cv-copies-hint">`, hint} {
				if got := strings.Contains(body, want); got != tc.want {
					t.Errorf("the copies part has %q: %v, want %v:\n%s", want, got, tc.want, body)
				}
			}
		})
	}
}
