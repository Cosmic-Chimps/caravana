package ui

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// mono is how the console draws a value a reader types.
func monoSpan(s string) string { return `<span class="cv-inline-mono text-fg-1">` + s + `</span>` }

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
			for _, want := range []string{
				"refused connections</span>",
				`<p class="cv-copies-hint">`,
				"The service " + monoSpan("web") + " refused connections on port " + monoSpan("8080") + ": it may be listening only on localhost",
				monoSpan("vite --host"), monoSpan("HOST=0.0.0.0"),
			} {
				if got := strings.Contains(body, want); got != tc.want {
					t.Errorf("the copies part has %q: %v, want %v:\n%s", want, got, tc.want, body)
				}
			}
		})
	}
}

// A reverted deployment's history entry draws Nomad's words after "Nomad said:" and Caravana's hint on a
// line of its own, so the advice never reads as Nomad's.
func TestHistoryDrawsTheRefusedHintApart(t *testing.T) {
	e := newConsoleEnv(t)
	def := blogApp()
	desc := "Failed due to unhealthy allocations - rolling back to job version 6"
	stored := desc + ". " + service.RefusedHint(def, "web")
	e.seed(t, def,
		seedDeploy{ID: "b1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 6, Definition: &def},
		seedDeploy{ID: "b2", Trigger: app.TriggerManual, Status: store.StatusReverted, Version: 7, Error: stored, Definition: &def})

	resp, body := e.get(t, "/apps/blog/deployments")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET deployments = %d:\n%s", resp.StatusCode, body)
	}
	entry := entryOf(t, body, "b2")
	nomad := regexp.MustCompile(`(?s)<p class="cv-data-muted cv-detail">(.*?)</p>`).FindStringSubmatch(entry)
	if nomad == nil || !strings.Contains(nomad[1], "Nomad said: </span>"+desc+".") || strings.Contains(nomad[1], "refused") {
		t.Errorf("the Nomad-said line should hold Nomad's words only:\n%s", entry)
	}
	if !strings.Contains(entry, `<p class="cv-deploy-hint"><span class="cv-mark cv-mark-warning" aria-hidden="true"></span><span>The service `+monoSpan("web")+` refused connections`) {
		t.Errorf("the hint isn't on its own line:\n%s", entry)
	}
	if strings.Contains(entryOf(t, body, "b1"), "cv-deploy-hint") {
		t.Error("the healthy entry draws a hint")
	}
}
