package api

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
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

// A stalled deploy that turned Team only on (task g3k2): its answer carries the password, which stays after the window
// ends with no version and the deploy fails; the next deploy uses it, so its answer has no teamPasswords. The service
// and the store read one clock the test moves past the window by hand.
func TestDeployWhoseRegisterRanOutOfTimeKeepsTheShownTeamPassword(t *testing.T) {
	ctx := context.Background()
	const host = "admin.whoami.localhost"
	clk := &fakeClock{t: time.Now()}
	e := newTestEnvWith(t, "", func(s *service.Service) {
		s.SetDeployTimingForTests(time.Second, 100*time.Millisecond)
		s.SetRegisterWindowForTests(2*time.Minute, 10*time.Millisecond)
		s.SetClockForTests(clk)
		s.SetTeamHashForTests(deploytest.CheapTeamHash)
	})
	// A microsecond more on every read by the store, so records made one after the other keep their order.
	var ticks atomic.Int64
	e.Store.SetClock(func() time.Time { return clk.Now().Add(time.Duration(ticks.Add(1)) * time.Microsecond) })
	waitHealthy(t, e, "whoami", deployOK(t, e, "whoami", whoamiBody).ID)

	e.Nomad.HoldJobRegisters(func() {}) // Nomad never takes the job, and says so when asked for the version
	status, header, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/deployments", "application/json", teamBody)
	if status != http.StatusAccepted || header.Get("Cache-Control") != "no-store" {
		t.Fatalf("deploy = %d %v %s, want 202 no-store", status, header, raw)
	}
	stalled := decodeAs[struct {
		ID            string            `json:"id"`
		Status        string            `json:"status"`
		TeamPasswords map[string]string `json:"teamPasswords"`
	}](t, raw)
	password := stalled.TeamPasswords[host]
	if stalled.Status != "pending" || password == "" {
		t.Fatalf("deploy = %s with teamPasswords %v, want pending with %s's", stalled.Status, stalled.TeamPasswords, host)
	}

	clk.Advance(2*time.Minute + time.Second) // the window ends with Nomad saying it has no such version
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/deployments/"+stalled.ID, "", "")
		if decodeAs[deployment](t, raw).Status == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("deployment %s didn't fail after the window: %s", stalled.ID, raw)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if strings.Contains(string(raw), "teamPasswords") {
		t.Errorf("the failed deployment's record shows a password: %s", raw)
	}
	row, err := e.Store.TeamPassword(ctx, host)
	if err != nil || !deploy.CheckTeamPassword(row.Hash, password) {
		t.Fatalf("after the failure the stored hash doesn't verify the shown password (%v)", err)
	}

	// Nomad answers again: the next deploy uses the shown password and shows nothing.
	e.Nomad.HoldJobRegisters(nil)
	status, _, raw = call(t, http.MethodPost, e.URL+"/v1/apps/whoami/deployments", "application/json", teamBody)
	if status != http.StatusAccepted || strings.Contains(string(raw), "teamPasswords") {
		t.Fatalf("the next deploy = %d %s, want 202 with no teamPasswords", status, raw)
	}
	waitHealthy(t, e, "whoami", decodeAs[deployment](t, raw).ID)
	if again, _ := e.Store.TeamPassword(ctx, host); again.Hash != row.Hash {
		t.Error("the next deploy changed the hash: the shown password no longer works")
	}
}
