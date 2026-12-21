package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/service"
)

// A register that Nomad doesn't answer in time (tasks tsc2 and 63x3). The deploy budget is a second and the look at
// Nomad's versions 100 ms, so a stall ends the request quickly. The budget also covers the deploy's work before the
// register (the store, the registry, the secrets), so it keeps room for a loaded machine (task cqfb).
func stallEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnvWith(t, "", func(s *service.Service) {
		s.SetDeployTimingForTests(time.Second, 100*time.Millisecond)
		s.SetRegisterWindowForTests(2*time.Minute, 10*time.Millisecond)
	})
}

// The look answers "no such version" while the window is open: the deploy is a started one, 202 with its Location,
// pending with the register's cut-short error, and the request waited for neither the window nor Nomad.
func TestDeployWhoseRegisterRanOutOfTimeIsStarted(t *testing.T) {
	e := stallEnv(t)
	e.Nomad.HoldJobRegisters(func() {}) // Nomad never takes the job, and says so when asked for the version

	start := time.Now()
	d := deployOK(t, e, "whoami", whoamiBody)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("the request took %v, want about the budget and the look", elapsed)
	}
	if d.Status != "pending" || d.JobVersion != nil || !service.NomadTimedOut(d.Error) {
		t.Errorf("deployment = %s v%v %q, want pending with the register's \"didn't answer in time\" error", d.Status, d.JobVersion, d.Error)
	}
	if e.Nomad.Job("whoami") != nil {
		t.Errorf("Nomad has the job, want it never taken")
	}
}

// A Nomad call cut short before the register (the read of the app's job): Nomad never had the new job, so the answer is
// 502 nomad_unavailable at once, as before.
func TestDeployCutShortBeforeTheRegisterIs502(t *testing.T) {
	e := stallEnv(t)
	e.Nomad.HoldJobReads(true)

	status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/deployments", "application/json", whoamiBody)
	if status != http.StatusBadGateway || decodeAs[errorBody](t, raw).Error.Code != codeNomadUnavailable {
		t.Fatalf("deploy = %d %s, want 502 nomad_unavailable", status, raw)
	}
	if !strings.Contains(string(raw), "didn't answer in time") {
		t.Errorf("the message doesn't say Nomad didn't answer in time: %s", raw)
	}
}
