package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/notify"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// A register that Nomad answers after Caravana's time limit (task tsc2). The deploy budget is a
// second and the look at Nomad's versions 300 ms, so a stall ends the deploy quickly.
const (
	stallBudget = time.Second
	stallLook   = 300 * time.Millisecond
)

// stallRegisterAfterTaking makes Nomad take every job register at once (it stores the job) and then
// answer nothing until the caller gives up, with the deploy's budget set to a second so the stall ends
// the deploy: a Nomad that applied the register but whose answer came after Caravana's time limit.
func (e *env) stallRegisterAfterTaking() {
	e.svc.budget, e.svc.registerLook = stallBudget, stallLook
	e.nomad.HoldJobRegisters(func() { e.nomad.ApplyHeldRegisters() })
}

// stallRegisterWithoutTaking is the same stall for a Nomad that never takes the job.
func (e *env) stallRegisterWithoutTaking() {
	e.svc.budget, e.svc.registerLook = stallBudget, stallLook
	e.nomad.HoldJobRegisters(func() {})
}

// tokenWhoami is whoami with one secret, so a deploy of it replaces the app's secrets.
func tokenWhoami(value string) app.App {
	a := whoami()
	a.Services[0].Secrets = []app.Secret{{Name: "TOKEN", Value: &value}}
	return a
}

func tokenSets(value string) secrets.Sets { return secrets.Sets{"web": {"TOKEN": value}} }

// Task tsc2's investigation: Nomad took the job, but its answer to the register came after the deploy's
// budget. The record must not say failed with no version while Nomad runs the job it made.
func TestDeployRegisterStalledAfterNomadTookTheJob(t *testing.T) {
	e := newEnv(t)
	deployHealthy(t, e, tokenWhoami("old"))
	e.stallRegisterAfterTaking()

	rec, err := e.svc.Deploy(context.Background(), tokenWhoami("new"), app.TriggerManual)
	if err != nil {
		t.Fatalf("Deploy() = %v, want a started deploy", err)
	}
	job := e.nomad.Job("whoami")
	if job == nil || *job.Version != 1 {
		t.Fatalf("Nomad's job = %+v, want version 1 (the fake took the register)", job)
	}
	if got := job.TaskGroups[0].Meta[nomadjob.MetaDeployment]; got != rec.Deployment.ID {
		t.Fatalf("Nomad's job carries deployment %q, want %q", got, rec.Deployment.ID)
	}

	// The answer is the started deploy: running with the version the look found, no error and no
	// warning for the stall (designer T1, T2).
	if rec.Status != store.StatusRunning || rec.JobVersion == nil || *rec.JobVersion != 1 || rec.Error != "" || len(rec.Warnings) != 0 {
		t.Errorf("answer = %s v%v error %q warnings %v; want running v1 with neither", rec.Status, rec.JobVersion, rec.Error, rec.Warnings)
	}
	if rec.RegisteredAt == nil {
		t.Error("RegisteredAt is empty: Queued would read \"waiting\" for a deploy that reached Nomad")
	}
	if rec.Markers["web"] != rec.Deployment.ID {
		t.Errorf("markers = %v, want what the register sent (web: %s)", rec.Markers, rec.Deployment.ID)
	}

	// It ends healthy like any deploy, and the new secret values stay: the copies Nomad starts read them.
	final := waitFinal(t, e.store, rec.Deployment.ID)
	waitIdle(t, e.svc, "whoami")
	if final.Status != store.StatusHealthy || final.Error != "" || final.JobVersion == nil || *final.JobVersion != 1 || len(final.Warnings) != 0 {
		t.Errorf("final = %s v%v error %q warnings %v; want healthy v1 with neither", final.Status, final.JobVersion, final.Error, final.Warnings)
	}
	if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
		t.Errorf("live secrets = %v, want the new values (nothing put back)", live)
	}
	if owner, _ := e.secrets.Kept("whoami"); owner != "" {
		t.Errorf("a kept copy is still owned by %q, want it committed", owner)
	}
}

// A Team-only domain's password, shown by the deploy, is kept when Nomad took the job (it stays
// Team only) and forgotten when Nomad never did (nobody saw it).
func TestDeployRegisterStalledTeamPasswords(t *testing.T) {
	ctx := context.Background()
	shop := func() app.App { return teamApp("shop", app.Domain{Host: "admin.example.com", TeamOnly: true}) }

	t.Run("Nomad took the job: the password stays", func(t *testing.T) {
		e := newTeamEnv(t)
		e.stallRegisterAfterTaking()
		res, err := e.svc.DeployIfResult(ctx, shop(), Condition{}, app.TriggerManual)
		if err != nil || res.Status != store.StatusRunning {
			t.Fatalf("DeployIfResult = %s, %v; want a started deploy", res.Status, err)
		}
		if res.TeamPasswords["admin.example.com"] == "" {
			t.Error("the answer shows no password: the owner would never see it")
		}
		waitFinal(t, e.store, res.Deployment.ID)
		waitIdle(t, e.svc, "shop")
		if rows, _ := e.store.TeamPasswords(ctx); len(rows) != 1 || rows[0].Host != "admin.example.com" {
			t.Errorf("rows = %+v, want the shown password's", rows)
		}
	})

	t.Run("Nomad never took it: the password is forgotten", func(t *testing.T) {
		e := newTeamEnv(t)
		e.stallRegisterWithoutTaking()
		res, err := e.svc.DeployIfResult(ctx, shop(), Condition{}, app.TriggerManual)
		if err == nil || res.Status != store.StatusFailed {
			t.Fatalf("DeployIfResult = %s, %v; want failed", res.Status, err)
		}
		if rows, _ := e.store.TeamPasswords(ctx); len(rows) != 0 {
			t.Errorf("rows = %+v, want none: the password was never shown", rows)
		}
	})
}

// Nomad answers, and no version carries the deployment: it never took the job. The deploy fails as it
// did before, with the register's words, and the old secret values are put back (designer T10).
func TestDeployRegisterStalledNomadNeverTookTheJob(t *testing.T) {
	e := newEnv(t)
	first := deployHealthy(t, e, tokenWhoami("old"))
	e.stallRegisterWithoutTaking()

	rec, err := e.svc.Deploy(context.Background(), tokenWhoami("new"), app.TriggerManual)
	if err == nil || !NomadTimedOut(err.Error()) {
		t.Fatalf("Deploy() error = %v, want the register's \"didn't answer in time\"", err)
	}
	if rec.Status != store.StatusFailed || rec.JobVersion != nil || rec.Error != err.Error() {
		t.Errorf("record = %s v%v %q, want failed with no version and the register's error", rec.Status, rec.JobVersion, rec.Error)
	}
	if got := FailureCause(rec.Error); got != NomadTimedOutWords {
		t.Errorf("FailureCause = %q, want %q", got, NomadTimedOutWords)
	}
	if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("old")) {
		t.Errorf("live secrets = %v, want the old values put back", live)
	}
	if job := e.nomad.Job("whoami"); job == nil || *job.Version != *first.JobVersion {
		t.Errorf("Nomad's job = %+v, want the first deploy's version untouched", job)
	}
}

// A Nomad that holds both the register and the look: the deploy answers as a started one with the
// register's error kept on the pending record (T3, T5), within the budget and the look (the server's write timeout).
func TestDeployRegisterStalledAndNomadStallsTheLook(t *testing.T) {
	t.Run("the job was taken: found when Nomad answers", func(t *testing.T) {
		e := newEnv(t)
		deployHealthy(t, e, tokenWhoami("old"))
		e.stallRegisterAfterTaking()
		e.nomad.HoldVersionReads(true)

		start := time.Now()
		rec, err := e.svc.Deploy(context.Background(), tokenWhoami("new"), app.TriggerManual)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Deploy() = %v, want a started deploy", err)
		}
		if rec.Status != store.StatusPending || rec.JobVersion != nil || !NomadTimedOut(rec.Error) {
			t.Fatalf("answer = %s v%v %q, want pending with the register's cut-short error", rec.Status, rec.JobVersion, rec.Error)
		}
		// The deadline's budget and the look: 1 s + 0.3 s, plus what the two takes (a margin).
		if elapsed < stallBudget || elapsed > stallBudget+stallLook+750*time.Millisecond {
			t.Errorf("Deploy took %v, want about budget %v + look %v", elapsed, stallBudget, stallLook)
		}
		stored, _ := e.store.GetDeployment(context.Background(), rec.Deployment.ID)
		if stored.Status != store.StatusPending || stored.Error != rec.Error {
			t.Errorf("stored = %s %q, want pending with the same error", stored.Status, stored.Error)
		}
		// Nothing was put back while it is not known whether Nomad took the job.
		if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
			t.Errorf("live secrets = %v, want the new values", live)
		}

		e.nomad.HoldVersionReads(false) // Nomad answers: it has the job
		final := waitFinal(t, e.store, rec.Deployment.ID)
		waitIdle(t, e.svc, "whoami")
		if final.Status != store.StatusHealthy || final.Error != "" || final.JobVersion == nil || *final.JobVersion != 1 {
			t.Errorf("final = %s v%v %q, want healthy v1 with the error cleared", final.Status, final.JobVersion, final.Error)
		}
		if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
			t.Errorf("live secrets after = %v, want the new values", live)
		}
	})

	t.Run("the job was never taken: failed with the register's words and the owner told", func(t *testing.T) {
		e := newDeployNotifyEnv(t)
		deployHealthy(t, e.env, tokenWhoami("old"))
		e.settle()
		e.stallRegisterWithoutTaking()
		e.nomad.HoldVersionReads(true)

		rec, err := e.svc.Deploy(context.Background(), tokenWhoami("new"), app.TriggerManual)
		if err != nil || rec.Status != store.StatusPending || !NomadTimedOut(rec.Error) {
			t.Fatalf("Deploy() = %s %q, %v; want pending with the cut-short error and no error", rec.Status, rec.Error, err)
		}
		pending := rec.Error
		// A pending deploy tells nobody (T9).
		if got := e.failedEvents(t); len(got) != 0 {
			t.Errorf("deploy.failed events while the deploy was pending = %v, want none", got)
		}

		e.nomad.HoldVersionReads(false) // Nomad answers: it has no such version
		final := waitFinal(t, e.store, rec.Deployment.ID)
		e.settle()
		if final.Status != store.StatusFailed || final.Error != pending || final.JobVersion != nil {
			t.Errorf("final = %s v%v %q, want failed with the register's error %q", final.Status, final.JobVersion, final.Error, pending)
		}
		if got := FailureCause(final.Error); got != NomadTimedOutWords {
			t.Errorf("FailureCause = %q, want %q", got, NomadTimedOutWords)
		}
		if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("old")) {
			t.Errorf("live secrets = %v, want the old values put back", live)
		}
		if got := e.failedEvents(t); len(got) != 2 || got["failed"] != 1 || got["both"] != 1 {
			t.Errorf("deploy.failed events = %v, want one each for the channels that want them", got)
		}
	})
}

// failedEvents counts the deploy.failed events queued for each channel (by name), so the first deploy's
// own succeeded event doesn't count.
func (e *deployNotifyEnv) failedEvents(t *testing.T) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, ch := range []store.NotificationChannel{e.succeeded, e.failed, e.both, e.problems, e.paused} {
		for _, ev := range e.events(t, ch) {
			if ev.Type == notify.EventDeployFailed {
				out[ch.Name]++
			}
		}
	}
	return out
}

// A restart finds a pending deployment: when Nomad has no version for it, a record that kept a cut-short
// register error fails with it (T8), and one that kept none says Caravana stopped.
func TestResumePendingDeploymentThatKeptARegisterError(t *testing.T) {
	ctx := context.Background()
	const cut = "nomad unavailable: register job whoami: Nomad at http://x didn't answer in time"
	tests := []struct {
		name    string
		kept    string
		wantErr string
	}{
		{"a cut-short register", cut, cut},
		{"nothing kept", "", "Caravana stopped before registering this deployment"},
		{"another error is not the register's", "something else", "Caravana stopped before registering this deployment"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			if _, err := e.store.SaveApp(ctx, whoami(), nil); err != nil {
				t.Fatal(err)
			}
			dep := app.Deployment{ID: "dep-resume", Trigger: app.TriggerManual, Digests: map[string]string{"web": "traefik/whoami@" + whoamiDigest}}
			rec, err := e.store.CreateDeployment(ctx, "whoami", dep, nil, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			if tt.kept != "" {
				if rec, err = e.store.NoteDeploymentError(ctx, dep.ID, tt.kept); err != nil {
					t.Fatal(err)
				}
			}
			e.svc.settle(ctx, rec)
			got, _ := e.store.GetDeployment(ctx, dep.ID)
			if got.Status != store.StatusFailed || got.Error != tt.wantErr {
				t.Errorf("after resume = %s %q, want failed %q", got.Status, got.Error, tt.wantErr)
			}
		})
	}
}

// A look that Nomad refuses is as unanswered as one it holds: the record keeps the register's words, not the
// look's, and Nomad's later answer that it has no such version fails the deploy with them.
func TestDeployRegisterStalledLookErrorKeepsTheRegistersWords(t *testing.T) {
	e := newEnv(t)
	e.stallRegisterWithoutTaking()
	e.nomad.FailVersions(1) // the look is refused; the background look then gets its answer: no such version

	rec, err := e.svc.Deploy(context.Background(), whoami(), app.TriggerManual)
	if err != nil || rec.Status != store.StatusPending || !NomadTimedOut(rec.Error) {
		t.Fatalf("Deploy() = %s %q, %v; want pending with the register's words", rec.Status, rec.Error, err)
	}
	pending := rec.Error
	final := waitFinal(t, e.store, rec.Deployment.ID)
	if final.Status != store.StatusFailed || final.Error != pending || strings.Contains(final.Error, "scripted") {
		t.Errorf("final = %s %q, want failed with the register's error %q", final.Status, final.Error, pending)
	}
}
