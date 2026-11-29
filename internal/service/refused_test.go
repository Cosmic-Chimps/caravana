package service

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// refusedAdvice is the hint after its first clause, the same for every service.
const refusedAdvice = ": it may be listening only on localhost, or not listening yet. Make it listen on 0.0.0.0: " +
	"a flag of its start command (vite --host, next dev -H 0.0.0.0, flask run --host=0.0.0.0) or, for servers that read it, HOST=0.0.0.0."

// refusedTwo is whoami with a second service, api, checked on port 3000.
func refusedTwo() app.App {
	a := whoami()
	a.Services = append(a.Services, app.Service{Name: "api", Image: "x/api:1",
		Ports: []app.Port{{Name: "http", ContainerPort: 3000}}, Health: &app.HealthCheck{}})
	return a
}

func TestRefusedHint(t *testing.T) {
	one := whoami()
	one.Services[0].Ports[0].ContainerPort = 4321
	if got, want := RefusedHint(one, "web"), "The app refused connections on port 4321"+refusedAdvice; got != want {
		t.Errorf("one service:\n got %q\nwant %q", got, want)
	}
	// The values a reader types are mono: the port, the address, the flags and the variable.
	var monos []string
	for _, p := range RefusedHintParts(one, "web") {
		if p.Mono {
			monos = append(monos, p.Text)
		}
	}
	if got, want := strings.Join(monos, "|"), "4321|0.0.0.0|vite --host|next dev -H 0.0.0.0|flask run --host=0.0.0.0|HOST=0.0.0.0"; got != want {
		t.Errorf("mono parts = %q, want %q", got, want)
	}

	two := refusedTwo()
	got := RefusedHints(two, map[string]bool{"api": true, "web": true})
	if len(got) != 2 || !strings.HasPrefix(got[0], "The service web refused connections on port 80: ") ||
		!strings.HasPrefix(got[1], "The service api refused connections on port 3000: ") {
		t.Errorf("two services: %q", got)
	}
	if parts := RefusedHintParts(two, "api"); len(parts) < 2 || !parts[1].Mono || parts[1].Text != "api" {
		t.Errorf("the service's name isn't mono: %+v", parts)
	}

	noPort := whoami()
	noPort.Services[0].Health = nil
	if got := RefusedHint(noPort, "web"); got != "The app refused connections on its port"+refusedAdvice {
		t.Errorf("no health port: %q", got)
	}
}

// CutRefusedHints takes back what withRefusedHints added, so Nomad's words and the hints are drawn apart.
func TestCutRefusedHints(t *testing.T) {
	two := refusedTwo()
	desc := "Failed due to unhealthy allocations - rolling back to job version 2"
	both := desc + ". " + strings.Join(RefusedHints(two, map[string]bool{"web": true, "api": true}), " ")
	foreign := desc + ". The service gone refused connections on port 1" + refusedAdvice
	for _, tc := range []struct {
		name, msg, rest string
		services        []string
	}{
		{"two hints", both, desc + ".", []string{"web", "api"}},
		{"no hint", desc, desc, nil},
		{"a hint for a service the definition doesn't have", foreign, foreign, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rest, services := CutRefusedHints(two, tc.msg)
			if rest != tc.rest || strings.Join(services, ",") != strings.Join(tc.services, ",") {
				t.Errorf("CutRefusedHints = %q, %q; want %q, %q", rest, services, tc.rest, tc.services)
			}
		})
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
			desc + ". The app refused connections on port 80" + refusedAdvice},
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
