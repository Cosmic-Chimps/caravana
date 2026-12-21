package ui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// A register that Nomad answers after Caravana's time limit (tasks tsc2 and 63x3): the console says nothing new
// while it is found, and one line while Caravana keeps checking, whether Nomad answered nothing or said it has no
// such version yet.
const (
	checkingLine = "Nomad didn't answer in time. Caravana keeps checking whether it took this deploy."
	registerCut  = "nomad unavailable: register job whoami: Nomad at http://127.0.0.1:4646 didn't answer in time"
)

// stallEnv is a console whose deploy budget is a second and whose look at Nomad's versions is 300 ms,
// with a stored whoami that has one healthy deployment.
func stallEnv(t *testing.T) *consoleEnv {
	t.Helper()
	return stallEnvWithin(t, 0)
}

// stallEnvWithin is stallEnv with the window a deploy whose register ran out of time is looked for set to window,
// counted from the moment the register ran out of time (0 keeps the two minutes). A window of a few seconds ends in the test.
// The budget covers the deploy's work before the register too (the store, the registry, the secrets), so it is never
// shorter than a second, room for a loaded machine (task cqfb).
func stallEnvWithin(t *testing.T, window time.Duration) *consoleEnv {
	t.Helper()
	e := newConsoleEnvWith(t, func(svc *service.Service, _ *deploytest.Nomad) {
		if window > 0 {
			svc.SetDeployTimingForTests(time.Second, 100*time.Millisecond)
			svc.SetRegisterWindowForTests(window, 10*time.Millisecond)
		} else {
			svc.SetDeployTimingForTests(time.Second, 300*time.Millisecond)
			svc.SetRegisterWindowForTests(2*time.Minute, 10*time.Millisecond)
		}
	})
	e.seed(t, whoamiApp(), seedDeploy{ID: "d1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 1})
	return e
}

// newestDeployment is the app's newest deployment record.
func (e *consoleEnv) newestDeployment(t *testing.T, appID string) store.DeploymentRecord {
	t.Helper()
	recs := e.deployments(t, appID)
	if len(recs) == 0 {
		t.Fatalf("app %s has no deployments", appID)
	}
	return recs[0]
}

// quiet fails when page draws a notice or an alert: a started deploy says nothing of the stall.
func quiet(t *testing.T, page string) {
	t.Helper()
	for _, bad := range []string{`role="alert"`, "cv-notice"} {
		if strings.Contains(page, bad) {
			t.Errorf("the page draws %s, want none:\n%s", bad, text(page))
		}
	}
}

// postRedeploy posts the Deployments form with nothing changed (a redeploy) and wants the 303 of a
// started deploy, then reads the Deployments tab.
func (e *consoleEnv) postRedeploy(t *testing.T) string {
	t.Helper()
	resp, body := e.postForm(t, "/apps/whoami/deploy", url.Values{})
	if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/apps/whoami/deployments" {
		t.Fatalf("POST = %d to %q, want 303 to /apps/whoami/deployments:\n%s", resp.StatusCode, location(t, resp), text(body))
	}
	_, page := e.get(t, "/apps/whoami/deployments")
	return page
}

func (e *consoleEnv) waitStatus(t *testing.T, id string, want store.Status) store.DeploymentRecord {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		rec, err := e.Store.GetDeployment(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Status == want {
			return rec
		}
		if time.Now().After(deadline) {
			t.Fatalf("deployment %s is %s, want %s", id, rec.Status, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestConsoleDeployWhoseRegisterRanOutOfTime(t *testing.T) {
	t.Run("Nomad took the job: a started deploy, nothing new on the page", func(t *testing.T) {
		e := stallEnv(t)
		e.Nomad.HoldJobRegisters(func() { e.Nomad.ApplyHeldRegisters() })
		page := e.postRedeploy(t)
		quiet(t, page)
		rec := e.newestDeployment(t, "whoami")
		if rec.Status != store.StatusRunning && rec.Status != store.StatusHealthy {
			t.Errorf("newest deployment = %s, want a started one", rec.Status)
		}
		for _, bad := range []string{checkingLine, "didn't answer in time", "didn't start"} {
			if strings.Contains(text(page), bad) {
				t.Errorf("the tab says %q for a deploy Nomad took:\n%s", bad, text(page))
			}
		}
		e.waitStatus(t, rec.Deployment.ID, store.StatusHealthy)
	})

	t.Run("Nomad can't say: one line while Caravana checks, then the deploy as it ends", func(t *testing.T) {
		e := stallEnv(t)
		e.Nomad.HoldJobRegisters(func() { e.Nomad.ApplyHeldRegisters() })
		e.Nomad.HoldVersionReads(true)
		page := e.postRedeploy(t)
		quiet(t, page)
		rec := e.newestDeployment(t, "whoami")
		if rec.Status != store.StatusPending {
			t.Fatalf("newest deployment = %s, want pending", rec.Status)
		}
		got := text(page)
		if !strings.Contains(got, checkingLine) || strings.Contains(got, "register job whoami") || strings.Contains(got, "didn't start") {
			t.Errorf("tab = %q; want the checking line and no raw error", got)
		}
		if !strings.Contains(got, "Rolling out a new version.") {
			t.Errorf("the sentence changed:\n%s", got)
		}
		// The deploy appears in the lists as any pending one does: nothing needs the owner.
		if _, home := e.get(t, "/"); strings.Contains(text(home), checkingLine) {
			t.Errorf("the line is on the home page too:\n%s", text(home))
		}

		e.Nomad.HoldVersionReads(false) // Nomad has the job
		e.waitStatus(t, rec.Deployment.ID, store.StatusHealthy)
		_, after := e.get(t, "/apps/whoami/deployments")
		if strings.Contains(text(after), checkingLine) || strings.Contains(text(after), "didn't answer in time") {
			t.Errorf("the line outlived the stall:\n%s", text(after))
		}
	})

	t.Run("Nomad says no such version: the same line while the window is open, then the words of a deploy that didn't start", func(t *testing.T) {
		e := stallEnvWithin(t, 3*time.Second)
		e.Nomad.HoldJobRegisters(func() {})
		page := e.postRedeploy(t) // the look answered "no such version": still a 303, no alert, no notice
		quiet(t, page)
		rec := e.newestDeployment(t, "whoami")
		if rec.Status != store.StatusPending {
			t.Fatalf("newest deployment = %s, want pending inside the window", rec.Status)
		}
		got := text(page)
		if !strings.Contains(got, checkingLine) || strings.Contains(got, "register job whoami") || strings.Contains(got, "didn't start") {
			t.Errorf("tab = %q; want the checking line and neither the raw error nor the didn't-start sentence", got)
		}
		if !strings.Contains(got, "Rolling out a new version.") {
			t.Errorf("the sentence changed:\n%s", got)
		}
		if !strings.Contains(page, `class="cv-deploy-progress"><span class="cv-mark cv-mark-rolling"`) {
			t.Errorf("the line isn't drawn in the progress slot with the rolling mark:\n%s", page)
		}

		e.waitStatus(t, rec.Deployment.ID, store.StatusFailed) // the window ends
		_, page = e.get(t, "/apps/whoami/deployments")
		got = text(page)
		if !strings.Contains(got, "This deploy didn't start: Nomad didn't answer in time.") ||
			!strings.Contains(got, "register job whoami: Nomad at ") || strings.Contains(got, checkingLine) {
			t.Errorf("tab = %q; want the didn't-start sentence with the raw line and no checking line", got)
		}
	})
}

// A Nomad call cut short before the register (the read of the app's job) is not a register that ran out of time:
// Nomad never had the new job, so the form refuses at once, word for word as before (p235).
func TestConsoleDeployCutShortBeforeTheRegister(t *testing.T) {
	e := stallEnv(t)
	e.Nomad.HoldJobReads(true)
	resp, body := e.postForm(t, "/apps/whoami/deploy", url.Values{})
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("POST = %d, want 502:\n%s", resp.StatusCode, text(body))
	}
	if !strings.Contains(text(body), "Nomad didn't answer in time, so the deploy didn't start. The attempt is in the history below.") {
		t.Errorf("the page lacks the refusal:\n%s", text(body))
	}
	if strings.Contains(text(body), checkingLine) {
		t.Errorf("the page shows the checking line for a deploy that failed at once:\n%s", text(body))
	}
	rec := e.newestDeployment(t, "whoami")
	if rec.Status != store.StatusFailed {
		t.Errorf("newest deployment = %s, want failed at once", rec.Status)
	}
}

// The entry of a deployment shows the checking line only while it is pending with a cut-short error.
func TestHistoryEntryOfAPendingDeployWhoseRegisterRanOutOfTime(t *testing.T) {
	ctx := context.Background()
	e := newConsoleEnv(t)
	e.seed(t, whoamiApp(),
		seedDeploy{ID: "d1", Trigger: app.TriggerManual, Status: store.StatusPending},
		seedDeploy{ID: "d2", Trigger: app.TriggerManual, Status: store.StatusPending},
		seedDeploy{ID: "d3", Trigger: app.TriggerManual, Status: store.StatusFailed, Error: registerCut})
	if _, err := e.Store.NoteDeploymentError(ctx, "d1", registerCut); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		id           string
		wantProgress string
		wantError    string
	}{
		{"d1", checkingLine, ""},
		{"d2", "", ""},
		{"d3", "", registerCut},
	}
	for _, tt := range tests {
		rec, err := e.Store.GetDeployment(ctx, tt.id)
		if err != nil {
			t.Fatal(err)
		}
		entry := e.Server.historyEntry(ctx, time.Now(), rec, deployFacts{})
		if entry.Progress != tt.wantProgress || entry.Error != tt.wantError {
			t.Errorf("%s (%s): progress %q error %q; want %q and %q", tt.id, rec.Status, entry.Progress, entry.Error, tt.wantProgress, tt.wantError)
		}
	}
}

// A stalled deploy that turned Team only on (task g3k2). The console shows its password, as for any deploy that
// started; when the window ends with no version the deploy fails with 63x3's words and nothing about the password,
// the password stays (stored, and in Traefik's entries), and the next deploy uses it and shows nothing new. The
// service and the store read one clock the test moves past the window by hand.
func TestConsoleStalledDeployKeepsTheShownTeamPassword(t *testing.T) {
	ctx := context.Background()
	const host = "admin.example.com"
	clk := &fakeClock{t: time.Now()}
	e := newConsoleEnvWith(t, func(svc *service.Service, _ *deploytest.Nomad) {
		svc.SetDeployTimingForTests(time.Second, 100*time.Millisecond)
		svc.SetRegisterWindowForTests(2*time.Minute, 10*time.Millisecond)
		svc.SetClockForTests(clk)
		svc.SetTeamHashForTests(deploytest.CheapTeamHash)
	})
	// A microsecond more on every read by the store, so records made one after the other keep their order.
	var ticks atomic.Int64
	e.Store.SetClock(func() time.Time { return clk.Now().Add(time.Duration(ticks.Add(1)) * time.Microsecond) })
	e.deploy(t, domainsApp("shop", host))

	// Team only on while Nomad never takes the register: the post draws the password panel with the host.
	e.Nomad.HoldJobRegisters(func() {})
	resp, body := e.postForm(t, "/domains/"+host+"/options", optionsOf(e, t, "shop", "web", url.Values{"teamOnly": {"on"}}))
	m := passwordRe.FindStringSubmatch(body)
	if resp.StatusCode != http.StatusOK || m == nil || !strings.Contains(body, `class="cv-panel cv-once"`) {
		t.Fatalf("Team only = %d, want 200 with the password panel:\n%s", resp.StatusCode, text(body))
	}
	if got := text(body); !strings.Contains(got, "Copy the password for "+host+" now. User name team.") {
		t.Errorf("the panel's words:\n%s", got)
	}
	password := m[1]
	rec := e.newestDeployment(t, "shop")
	if rec.Status != store.StatusPending || !service.NomadTimedOut(rec.Error) {
		t.Fatalf("newest deployment = %s %q, want pending with the register's cut-short error", rec.Status, rec.Error)
	}
	row, err := e.Store.TeamPassword(ctx, host)
	if err != nil || !deploy.CheckTeamPassword(row.Hash, password) {
		t.Fatalf("the stored hash doesn't verify the shown password (%v)", err)
	}
	traefik := fmt.Sprint(e.Nomad.Variable(deploy.TraefikVariablePath))
	if !strings.Contains(traefik, "team:"+row.Hash) {
		t.Fatalf("Traefik's entries = %s, want the shown password's hash", traefik)
	}

	// The window ends with Nomad saying it has no such version: the deploy fails.
	clk.Advance(2*time.Minute + time.Second)
	failed := e.waitStatus(t, rec.Deployment.ID, store.StatusFailed)
	if failed.Error != rec.Error {
		t.Errorf("failed with %q, want the register's error %q", failed.Error, rec.Error)
	}
	if after, err := e.Store.TeamPassword(ctx, host); err != nil || after.Hash != row.Hash {
		t.Errorf("the password's row after the failure = %+v (%v), want it unchanged", after, err)
	}
	if got := fmt.Sprint(e.Nomad.Variable(deploy.TraefikVariablePath)); got != traefik {
		t.Errorf("Traefik's entries after the failure = %s, want %s", got, traefik)
	}

	// The failed entry says what 63x3's does (W6), and nothing about the password: no note, mark or pill.
	_, page := e.get(t, "/apps/shop/deployments")
	got := text(page)
	for _, want := range []string{"This deploy didn't start: Nomad didn't answer in time.", " keeps serving.", "register job shop: Nomad at ", "Deploy again"} {
		if !strings.Contains(got, want) {
			t.Errorf("the tab lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(strings.ToLower(got), "password") || strings.Contains(got, checkingLine) {
		t.Errorf("the tab speaks of the password, or still checks:\n%s", got)
	}
	entry := e.Server.historyEntry(ctx, time.Now(), failed, deployFacts{})
	if entry.Note != nil || entry.Replaced != nil || entry.ImageUpdate != nil || entry.Progress != "" || len(entry.Warnings) != 0 || entry.Error != failed.Error {
		t.Errorf("the failed entry = note %v replaced %v image update %v progress %q warnings %v error %q; want only the error",
			entry.Note, entry.Replaced, entry.ImageUpdate, entry.Progress, entry.Warnings, entry.Error)
	}

	// The domain's row is as before: Team only, with New password the only way to get another.
	if r := dmRowOf(e.pageOf(t, "/domains"), host); !strings.Contains(r, `name="teamOnly" value="on" checked`) || !strings.Contains(text(r), "New password") || strings.Contains(r, "cv-once") {
		t.Errorf("the domain's row after the failure isn't Team only with New password:\n%s", text(r))
	}

	// Nomad answers again: the next deploy uses the shown password, so the post shows nothing once.
	e.Nomad.HoldJobRegisters(nil)
	resp, body = e.postForm(t, "/domains/"+host+"/options", optionsOf(e, t, "shop", "web", url.Values{"teamOnly": {"on"}, "path": {"/v2"}}))
	if resp.StatusCode != http.StatusSeeOther || strings.Contains(body, "cv-once") || strings.Contains(body, password) {
		t.Fatalf("the next save = %d, want 303 with nothing shown once:\n%s", resp.StatusCode, text(body))
	}
	next := e.newestDeployment(t, "shop")
	e.waitStatus(t, next.Deployment.ID, store.StatusHealthy)
	if after, _ := e.Store.TeamPassword(ctx, host); after.Hash != row.Hash {
		t.Error("the next deploy changed the hash: the shown password no longer works")
	}
	if got := fmt.Sprint(e.Nomad.Variable(deploy.TraefikVariablePath)); got != traefik {
		t.Errorf("Traefik's entries after the next deploy = %s, want %s", got, traefik)
	}
	if r := dmRowOf(e.pageOf(t, "/domains"), host); !strings.Contains(r, `name="teamOnly" value="on" checked`) || !strings.Contains(text(r), "New password") {
		t.Errorf("the domain's row isn't Team only with New password:\n%s", text(r))
	}
}
