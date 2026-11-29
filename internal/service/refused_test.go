package service

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/store"
)

func TestRefusedHint(t *testing.T) {
	one := whoami()
	one.Services[0].Ports[0].ContainerPort = 4321
	if got, want := RefusedHint(one, "web"), "The app refused connections on port 4321: it may be listening only on localhost. "+
		"Make it listen on 0.0.0.0 (HOST=0.0.0.0 for many frameworks)."; got != want {
		t.Errorf("one service:\n got %q\nwant %q", got, want)
	}

	two := whoami()
	two.Services = append(two.Services, app.Service{Name: "api", Image: "x/api:1", Ports: []app.Port{{Name: "http", ContainerPort: 3000}}, Health: &app.HealthCheck{}})
	got := RefusedHints(two, map[string]bool{"api": true, "web": true})
	if len(got) != 2 || !strings.HasPrefix(got[0], "The service web refused connections on port 80: ") ||
		!strings.HasPrefix(got[1], "The service api refused connections on port 3000: ") {
		t.Errorf("two services: %q", got)
	}
}

// A rollout that fails while its copies' checks are refused says why in the deployment's error; one
// that fails another way says only what Nomad said.
func TestRolloutFailedOnRefusedCheck(t *testing.T) {
	ctx := context.Background()
	desc := "Failed due to unhealthy allocations - no stable job version to auto revert to"
	cases := []struct {
		name   string
		output string
		want   string
	}{
		{"refused", `nomad: Get "http://10.99.0.1:28513/": dial tcp 10.99.0.1:28513: connect: connection refused`,
			desc + ". " + "The app refused connections on port 80: it may be listening only on localhost. " +
				"Make it listen on 0.0.0.0 (HOST=0.0.0.0 for many frameworks)."},
		{"a 500", "nomad: http ok", desc},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.nomad.Script("whoami", 0,
				api.Deployment{Status: api.DeploymentStatusRunning, StatusDescription: "Deployment is running"},
				api.Deployment{Status: api.DeploymentStatusFailed, StatusDescription: desc})
			e.nomad.SetCopies("whoami", api.AllocationListStub{ID: "c1", TaskGroup: "web", JobVersion: 0,
				ClientStatus: "running", DesiredStatus: "run", TaskStates: map[string]*api.TaskState{"web": {State: "running"}}})
			e.nomad.SetChecks("c1", api.AllocCheckStatuses{"c": {Status: "failure", Output: tc.output, Group: "web"}})

			rec, err := e.svc.Deploy(ctx, whoami(), app.TriggerManual)
			if err != nil {
				t.Fatalf("Deploy() = %v", err)
			}
			if final := waitFinal(t, e.store, rec.Deployment.ID); final.Status != store.StatusFailed || final.Error != tc.want {
				t.Errorf("final = %s\n got %q\nwant %q", final.Status, final.Error, tc.want)
			}
		})
	}
}
