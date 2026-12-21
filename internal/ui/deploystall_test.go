package ui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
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
