package service

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/notify"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// A register that Nomad answers after Caravana's time limit (task tsc2). The deploy budget is a
// second and the look at Nomad's versions 300 ms, so a stall ends the deploy quickly.
const (
	stallBudget  = time.Second
	stallLook    = 300 * time.Millisecond
	stallRecheck = 5 * time.Millisecond
)

// windowClock makes the store and the service read one clock that a test moves by hand, so the 2 minutes a deploy
// whose register ran out of time keeps looking (task 63x3) pass with one call to Advance. It starts at the real
// time (other code compares records' times with it) and steps forward a microsecond on every read by the store,
// so records made one after the other keep their order.
func (e *env) windowClock() *fakeClock {
	if e.window != nil {
		return e.window
	}
	clk, ok := e.svc.clock.(*fakeClock)
	if !ok {
		panic("the test service has no fakeClock")
	}
	clk.mu.Lock()
	clk.t = time.Now()
	clk.mu.Unlock()
	var ticks atomic.Int64
	e.store.SetClock(func() time.Time { return clk.Now().Add(time.Duration(ticks.Add(1)) * time.Microsecond) })
	e.window = clk
	return clk
}

// pastWindow moves the clock beyond the window a deploy whose register ran out of time is looked for.
func (e *env) pastWindow() { e.windowClock().Advance(registerFollowWindow + time.Second) }

// waitReads waits until the fake Nomad has answered n more requests for the job's versions than it had: the
// background look asked again.
func (e *env) waitReads(t *testing.T, n int) {
	t.Helper()
	want := e.nomad.VersionReads() + n
	waitFor(t, "the background look to ask Nomad again", func() bool { return e.nomad.VersionReads() >= want })
}

// stallRegisterAfterTaking makes Nomad take every job register at once (it stores the job) and then
// answer nothing until the caller gives up, with the deploy's budget set to a second so the stall ends
// the deploy: a Nomad that applied the register but whose answer came after Caravana's time limit.
func (e *env) stallRegisterAfterTaking() {
	e.windowClock()
	e.svc.budget, e.svc.registerLook, e.svc.registerRecheck = stallBudget, stallLook, stallRecheck
	e.nomad.HoldJobRegisters(func() { e.nomad.ApplyHeldRegisters() })
}

// stallRegisterWithoutTaking is the same stall for a Nomad that never takes the job.
func (e *env) stallRegisterWithoutTaking() {
	e.windowClock()
	e.svc.budget, e.svc.registerLook, e.svc.registerRecheck = stallBudget, stallLook, stallRecheck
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

// A Team-only domain's password, shown by the deploy, stays whether Nomad took the job or not: it is a password
// that was shown, and the next deploy uses it (task g3k2).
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

	t.Run("Nomad never took it: the shown password stays after the deploy fails, and the next deploy uses it", func(t *testing.T) {
		e := newTeamEnv(t)
		e.stallRegisterWithoutTaking()
		res, err := e.svc.DeployIfResult(ctx, shop(), Condition{}, app.TriggerManual)
		if err != nil || res.Status != store.StatusPending || !NomadTimedOut(res.Error) {
			t.Fatalf("DeployIfResult = %s %q, %v; want a started, pending deploy", res.Status, res.Error, err)
		}
		password := res.TeamPasswords["admin.example.com"]
		if password == "" {
			t.Fatal("the answer shows no password: the owner would never see it")
		}
		row, err := e.store.TeamPassword(ctx, "admin.example.com")
		if err != nil || row.AppID != "shop" || !deploy.CheckTeamPassword(row.Hash, password) {
			t.Fatalf("row = %+v (%v), want shop's, verifying the shown password", row, err)
		}
		router := nomadjob.DomainRouterName("shop", "web", "admin.example.com")
		traefik := map[string]string{nomadjob.TeamAuthMiddleware(router): "team:" + row.Hash}
		if got := e.teamVariable(); fmt.Sprint(got) != fmt.Sprint(traefik) {
			t.Fatalf("Traefik's variable = %v, want %v", got, traefik)
		}

		e.waitReads(t, 2) // Nomad answered "no such version" inside the window
		e.pastWindow()
		final := waitFinal(t, e.store, res.Deployment.ID)
		waitIdle(t, e.svc, "shop")
		if final.Status != store.StatusFailed || final.Error != res.Error {
			t.Fatalf("final = %s %q, want failed with the register's error %q", final.Status, final.Error, res.Error)
		}
		if after, err := e.store.TeamPassword(ctx, "admin.example.com"); err != nil || after.Hash != row.Hash || after.AppID != "shop" {
			t.Errorf("row after the failure = %+v (%v), want the shown password's, unchanged", after, err)
		}
		if got := e.teamVariable(); fmt.Sprint(got) != fmt.Sprint(traefik) {
			t.Errorf("Traefik's variable after the failure = %v, want %v", got, traefik)
		}

		// Nomad answers again: the next deploy uses the shown password and shows nothing new.
		e.nomad.HoldJobRegisters(nil)
		next := e.deployResult(t, shop())
		if next.TeamPasswords != nil {
			t.Errorf("the next deploy's TeamPasswords = %v, want nil", next.TeamPasswords)
		}
		if again, _ := e.store.TeamPassword(ctx, "admin.example.com"); again.Hash != row.Hash {
			t.Error("the next deploy changed the hash: the shown password no longer works")
		}
		if got := e.teamVariable(); fmt.Sprint(got) != fmt.Sprint(traefik) {
			t.Errorf("Traefik's variable after the next deploy = %v, want %v", got, traefik)
		}
	})
}

// Nomad answers, and no version carries the deployment, inside the window: the deploy answers as a started one, pending
// with the register's words, and nothing is put back while the job may still be applied (task 63x3). Once the window is
// over, Nomad's "no such version" fails it with the register's own words, the old secrets put back and the owner told.
func TestDeployRegisterStalledNomadNeverTookTheJob(t *testing.T) {
	e := newDeployNotifyEnv(t)
	first := deployHealthy(t, e.env, tokenWhoami("old"))
	e.settle()
	e.stallRegisterWithoutTaking()

	rec, err := e.svc.Deploy(context.Background(), tokenWhoami("new"), app.TriggerManual)
	if err != nil {
		t.Fatalf("Deploy() error = %v, want a started deploy: the window is open", err)
	}
	if rec.Status != store.StatusPending || rec.JobVersion != nil || !NomadTimedOut(rec.Error) {
		t.Fatalf("answer = %s v%v %q, want pending with the register's cut-short error", rec.Status, rec.JobVersion, rec.Error)
	}
	pending := rec.Error
	stored, _ := e.store.GetDeployment(context.Background(), rec.Deployment.ID)
	if stored.Status != store.StatusPending || stored.Error != pending {
		t.Errorf("stored = %s %q, want pending with the same error", stored.Status, stored.Error)
	}

	t.Run("inside the window the deploy waits and nothing is put back", func(t *testing.T) {
		e.waitReads(t, 2) // Nomad answered "no such version" to the background at least twice
		inside, _ := e.store.GetDeployment(context.Background(), rec.Deployment.ID)
		if inside.Status != store.StatusPending || inside.Error != pending {
			t.Errorf("inside the window = %s %q, want pending with the register's error", inside.Status, inside.Error)
		}
		if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
			t.Errorf("live secrets = %v, want the new values: Nomad may still apply the register", live)
		}
		if owner, _ := e.secrets.Kept("whoami"); owner != rec.Deployment.ID {
			t.Errorf("kept copy owner = %q, want %q: the old values are still kept to be put back", owner, rec.Deployment.ID)
		}
		if got := e.failedEvents(t); len(got) != 0 {
			t.Errorf("deploy.failed events inside the window = %v, want none", got)
		}
	})

	t.Run("after the window Nomad's no fails it with the register's words", func(t *testing.T) {
		e.pastWindow()
		final := waitFinal(t, e.store, rec.Deployment.ID)
		e.settle()
		if final.Status != store.StatusFailed || final.JobVersion != nil || final.Error != pending {
			t.Errorf("final = %s v%v %q, want failed with no version and the register's error %q", final.Status, final.JobVersion, final.Error, pending)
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
		if job := e.nomad.Job("whoami"); job == nil || *job.Version != *first.JobVersion {
			t.Errorf("Nomad's job = %+v, want the first deploy's version untouched", job)
		}
	})
}

// A register that Nomad applies late, after its first "no such version" and inside the window: the deploy goes on as any
// other (task 63x3). Nothing marks it: no warning, no error, the new secrets stay, and Queued reads the wait.
func TestDeployRegisterStalledNomadAppliesItInsideTheWindow(t *testing.T) {
	e := newEnv(t)
	deployHealthy(t, e, tokenWhoami("old"))
	e.stallRegisterWithoutTaking()

	rec, err := e.svc.Deploy(context.Background(), tokenWhoami("new"), app.TriggerManual)
	if err != nil || rec.Status != store.StatusPending {
		t.Fatalf("Deploy() = %s, %v; want a started, pending deploy", rec.Status, err)
	}
	e.waitReads(t, 2) // Nomad said "no such version" more than once
	e.window.Advance(20 * time.Second)
	if applied := e.nomad.ApplyHeldRegisters(); applied != 1 {
		t.Fatalf("ApplyHeldRegisters = %d, want the one held register", applied)
	}

	final := waitFinal(t, e.store, rec.Deployment.ID)
	waitIdle(t, e.svc, "whoami")
	if final.Status != store.StatusHealthy || final.Error != "" || final.JobVersion == nil || *final.JobVersion != 1 || len(final.Warnings) != 0 {
		t.Errorf("final = %s v%v %q warnings %v; want healthy v1 with no error and no warning", final.Status, final.JobVersion, final.Error, final.Warnings)
	}
	if final.RegisteredAt == nil || !final.RegisteredAt.After(final.CreatedAt.Add(15*time.Second)) {
		t.Errorf("RegisteredAt = %v, CreatedAt = %v; want it after the wait, so Queued reads it", final.RegisteredAt, final.CreatedAt)
	}
	if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
		t.Errorf("live secrets = %v, want the new values", live)
	}
	if owner, _ := e.secrets.Kept("whoami"); owner != "" {
		t.Errorf("a kept copy is still owned by %q, want it committed", owner)
	}
}

// A Nomad that answers nothing at all: the deploy stays pending after the window, and Nomad's first answer decides
// (task 63x3): "no such version" fails it, the version follows it.
func TestDeployRegisterStalledSilentNomadPastTheWindow(t *testing.T) {
	setup := func(t *testing.T) (*env, store.DeploymentRecord) {
		e := newEnv(t)
		deployHealthy(t, e, tokenWhoami("old"))
		e.stallRegisterWithoutTaking()
		e.nomad.HoldVersionReads(true)
		rec, err := e.svc.Deploy(context.Background(), tokenWhoami("new"), app.TriggerManual)
		if err != nil || rec.Status != store.StatusPending {
			t.Fatalf("Deploy() = %s, %v; want a started, pending deploy", rec.Status, err)
		}
		e.pastWindow()
		time.Sleep(50 * time.Millisecond) // the background look has every chance to end it
		if got, _ := e.store.GetDeployment(context.Background(), rec.Deployment.ID); got.Status != store.StatusPending {
			t.Fatalf("past the window with Nomad silent: %s, want pending", got.Status)
		}
		if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
			t.Fatalf("live secrets = %v, want the new values until Nomad answers", live)
		}
		return e, rec
	}

	t.Run("its first answer is no such version", func(t *testing.T) {
		e, rec := setup(t)
		e.nomad.HoldVersionReads(false)
		final := waitFinal(t, e.store, rec.Deployment.ID)
		waitIdle(t, e.svc, "whoami")
		if final.Status != store.StatusFailed || final.Error != rec.Error {
			t.Errorf("final = %s %q, want failed with the register's error %q", final.Status, final.Error, rec.Error)
		}
		if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("old")) {
			t.Errorf("live secrets = %v, want the old values put back", live)
		}
	})

	t.Run("its first answer has the version", func(t *testing.T) {
		e, rec := setup(t)
		e.nomad.ApplyHeldRegisters() // Nomad took it after all
		e.nomad.HoldVersionReads(false)
		final := waitFinal(t, e.store, rec.Deployment.ID)
		waitIdle(t, e.svc, "whoami")
		if final.Status != store.StatusHealthy || final.Error != "" || final.JobVersion == nil || *final.JobVersion != 1 {
			t.Errorf("final = %s v%v %q, want healthy v1 with the error cleared", final.Status, final.JobVersion, final.Error)
		}
		if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
			t.Errorf("live secrets = %v, want the new values", live)
		}
	})
}

// A newer deploy asked for during the window (task 63x3): the older deploy's watcher keeps looking, but when its window
// ends with no version it leaves the newer deploy's secrets as they are.
func TestDeployRegisterStalledThenANewerDeploy(t *testing.T) {
	e := newEnv(t)
	deployHealthy(t, e, tokenWhoami("old"))
	e.stallRegisterWithoutTaking()
	older, err := e.svc.Deploy(context.Background(), tokenWhoami("older"), app.TriggerManual)
	if err != nil || older.Status != store.StatusPending {
		t.Fatalf("Deploy() = %s, %v; want a started, pending deploy", older.Status, err)
	}

	e.nomad.HoldJobRegisters(nil) // Nomad answers again
	// Not deployHealthy: it waits for the app's watchers, and the older deploy's is still looking.
	newer, err := e.svc.Deploy(context.Background(), tokenWhoami("newer"), app.TriggerManual)
	if err != nil {
		t.Fatalf("newer Deploy() = %v", err)
	}
	if got := waitFinal(t, e.store, newer.Deployment.ID); got.Status != store.StatusHealthy {
		t.Fatalf("newer = %s %q, want healthy", got.Status, got.Error)
	}
	if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("newer")) {
		t.Fatalf("live secrets = %v, want the newer deploy's", live)
	}

	e.pastWindow()
	final := waitFinal(t, e.store, older.Deployment.ID)
	waitIdle(t, e.svc, "whoami")
	if final.Status != store.StatusFailed || final.Error != older.Error {
		t.Errorf("older = %s %q, want failed with its register's error", final.Status, final.Error)
	}
	// Restore of a deployment that no longer owns the kept secrets changes nothing (secretstest and deploy.Variables).
	if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("newer")) {
		t.Errorf("live secrets = %v, want the newer deploy's values untouched", live)
	}
	if got, _ := e.store.GetDeployment(context.Background(), newer.Deployment.ID); got.Status != store.StatusHealthy {
		t.Errorf("newer = %s, want healthy", got.Status)
	}
}

// A Nomad call cut short before the register is not this: Nomad never had the new job, so the deploy fails at once with
// the register's words of p235, secrets put back, and no window (task 63x3).
func TestDeployCutShortBeforeTheRegisterFailsAtOnce(t *testing.T) {
	e := newEnv(t)
	first := deployHealthy(t, e, tokenWhoami("old"))
	e.windowClock()
	e.svc.budget, e.svc.registerLook, e.svc.registerRecheck = stallBudget, stallLook, stallRecheck
	e.nomad.HoldJobReads(true) // the read of the app's job, which the register starts with

	rec, err := e.svc.Deploy(context.Background(), tokenWhoami("new"), app.TriggerManual)
	if err == nil || !NomadTimedOut(err.Error()) {
		t.Fatalf("Deploy() error = %v, want \"Nomad didn't answer in time\"", err)
	}
	if rec.Status != store.StatusFailed || rec.JobVersion != nil || rec.Error != err.Error() {
		t.Errorf("record = %s v%v %q, want failed at once with no version and the error", rec.Status, rec.JobVersion, rec.Error)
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
		// The deadline's budget and the look: 1 s + 0.3 s, plus what the two take. The margin is wide for a loaded
		// machine and still short of the look's own 3 s (registerLookTimeout), which a deploy that ignored the
		// test's look would wait.
		if limit := stallBudget + (stallLook+registerLookTimeout)/2; elapsed < stallBudget || elapsed > limit {
			t.Errorf("Deploy took %v, want about budget %v + look %v (at most %v)", elapsed, stallBudget, stallLook, limit)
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

	t.Run("the job was never taken: Nomad's first no inside the window changes nothing, the one after it fails with the register's words", func(t *testing.T) {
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

		e.nomad.HoldVersionReads(false) // Nomad answers: it has no such version, inside the window
		e.waitReads(t, 2)
		if got, _ := e.store.GetDeployment(context.Background(), rec.Deployment.ID); got.Status != store.StatusPending || got.Error != pending {
			t.Errorf("after Nomad's first no = %s %q, want still pending with the register's error", got.Status, got.Error)
		}
		if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
			t.Errorf("live secrets inside the window = %v, want the new values", live)
		}

		e.pastWindow()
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

// A restart finds a pending deployment: when Nomad has no version for it and the window is over, a record that kept a
// cut-short register error fails with it (T8), and one that kept none says Caravana stopped.
func TestResumePendingDeploymentThatKeptARegisterError(t *testing.T) {
	ctx := context.Background()
	const cut = "nomad unavailable: register job whoami: Nomad at http://x didn't answer in time"
	tests := []struct {
		name    string
		kept    string
		wantErr string
	}{
		{"a cut-short register, past the window", cut, cut},
		{"nothing kept", "", "Caravana stopped before registering this deployment"},
		{"another error is not the register's", "something else", "Caravana stopped before registering this deployment"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.windowClock()
			rec := e.pendingRecord(t, tt.kept)
			e.pastWindow()
			e.svc.settle(ctx, rec)
			got, _ := e.store.GetDeployment(ctx, rec.Deployment.ID)
			if got.Status != store.StatusFailed || got.Error != tt.wantErr {
				t.Errorf("after resume = %s %q, want failed %q", got.Status, got.Error, tt.wantErr)
			}
		})
	}
}

// pendingRecord stores whoami and a pending deployment of it that kept error as its register's, as a restart finds it.
func (e *env) pendingRecord(t *testing.T, kept string) store.DeploymentRecord {
	t.Helper()
	ctx := context.Background()
	if _, err := e.store.SaveApp(ctx, whoami(), nil); err != nil {
		t.Fatal(err)
	}
	dep := app.Deployment{ID: "dep-resume", Trigger: app.TriggerManual, Digests: map[string]string{"web": "traefik/whoami@" + whoamiDigest}}
	rec, err := e.store.CreateDeployment(ctx, "whoami", dep, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if kept != "" {
		if rec, err = e.store.NoteDeploymentError(ctx, dep.ID, kept); err != nil {
			t.Fatal(err)
		}
	}
	return rec
}

// A restart inside the window (task 63x3): the resumed deployment keeps looking while Nomad says no such version, follows
// the job when it appears, and fails with the register's words once the window is over, or Nomad's first answer after it.
func TestResumePendingDeploymentInsideTheWindow(t *testing.T) {
	const cut = "nomad unavailable: register job whoami: Nomad at http://x didn't answer in time"
	// settleInBackground runs settle as a restart would and returns a channel closed when it ends.
	settleInBackground := func(e *env, rec store.DeploymentRecord) (done <-chan struct{}, stop func()) {
		ctx, cancel := context.WithCancel(context.Background())
		ended := make(chan struct{})
		go func() { e.svc.settle(ctx, rec); close(ended) }()
		return ended, func() { cancel(); <-ended }
	}
	stillWaiting := func(t *testing.T, e *env, rec store.DeploymentRecord, done <-chan struct{}) {
		t.Helper()
		e.waitReads(t, 2)
		select {
		case <-done:
			t.Fatal("settle ended while Nomad had no such version and the window was open")
		default:
		}
		if got, _ := e.store.GetDeployment(context.Background(), rec.Deployment.ID); got.Status != store.StatusPending || got.Error != cut {
			t.Fatalf("record = %s %q, want pending with the register's error", got.Status, got.Error)
		}
	}

	t.Run("the version appears: it is followed", func(t *testing.T) {
		e := newEnv(t)
		e.windowClock()
		e.svc.registerRecheck = stallRecheck
		rec := e.pendingRecord(t, cut)
		done, stop := settleInBackground(e, rec)
		defer stop()
		stillWaiting(t, e, rec, done)

		e.nomad.AddForeignJob(&api.Job{ID: new("whoami"), Name: new("whoami"),
			Meta: map[string]string{"caravana.app": "whoami", "caravana.deployment": rec.Deployment.ID}})
		final := waitFinal(t, e.store, rec.Deployment.ID)
		if final.Status != store.StatusHealthy || final.JobVersion == nil || final.Error != "" {
			t.Errorf("final = %s v%v %q, want healthy with a version and the error cleared", final.Status, final.JobVersion, final.Error)
		}
	})

	t.Run("the window ends with no version: it fails with the register's error", func(t *testing.T) {
		e := newEnv(t)
		e.windowClock()
		e.svc.registerRecheck = stallRecheck
		rec := e.pendingRecord(t, cut)
		done, stop := settleInBackground(e, rec)
		defer stop()
		stillWaiting(t, e, rec, done)

		e.pastWindow()
		final := waitFinal(t, e.store, rec.Deployment.ID)
		if final.Status != store.StatusFailed || final.Error != cut {
			t.Errorf("final = %s %q, want failed with the register's error", final.Status, final.Error)
		}
	})

	t.Run("a Nomad that answers nothing past the window: its first answer decides", func(t *testing.T) {
		e := newEnv(t)
		e.windowClock()
		e.svc.registerRecheck = stallRecheck
		e.nomad.HoldVersionReads(true)
		rec := e.pendingRecord(t, cut)
		e.pastWindow()
		done, stop := settleInBackground(e, rec)
		defer stop()
		time.Sleep(50 * time.Millisecond)
		select {
		case <-done:
			t.Fatal("settle ended with Nomad silent")
		default:
		}
		if got, _ := e.store.GetDeployment(context.Background(), rec.Deployment.ID); got.Status != store.StatusPending {
			t.Fatalf("record = %s, want pending while Nomad is silent", got.Status)
		}
		e.nomad.HoldVersionReads(false) // no such version, after the window
		final := waitFinal(t, e.store, rec.Deployment.ID)
		if final.Status != store.StatusFailed || final.Error != cut {
			t.Errorf("final = %s %q, want failed with the register's error", final.Status, final.Error)
		}
	})
}

// A look that Nomad refuses is as unanswered as one it holds: the record keeps the register's words, not the
// look's, and Nomad's answer after the window that it has no such version fails the deploy with them.
func TestDeployRegisterStalledLookErrorKeepsTheRegistersWords(t *testing.T) {
	e := newEnv(t)
	e.stallRegisterWithoutTaking()
	e.nomad.FailVersions(1) // the look is refused; the background look then gets its answer: no such version

	rec, err := e.svc.Deploy(context.Background(), whoami(), app.TriggerManual)
	if err != nil || rec.Status != store.StatusPending || !NomadTimedOut(rec.Error) {
		t.Fatalf("Deploy() = %s %q, %v; want pending with the register's words", rec.Status, rec.Error, err)
	}
	pending := rec.Error
	e.waitReads(t, 2)
	e.pastWindow()
	final := waitFinal(t, e.store, rec.Deployment.ID)
	if final.Status != store.StatusFailed || final.Error != pending || strings.Contains(final.Error, "scripted") {
		t.Errorf("final = %s %q, want failed with the register's error %q", final.Status, final.Error, pending)
	}
}

// A deploy that reaches its register long after its record was made (task 63x3 review): a deploy from Git is created when
// its build is queued, and any deploy may wait for the app's lock. The window counts from the moment the register ran
// out of time, so Nomad's first "no such version" still leaves it pending, and a register Nomad applies late is followed.
func TestDeployRegisterStalledAfterAWaitLongerThanTheWindow(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	deployHealthy(t, e, tokenWhoami("old"))
	e.stallRegisterWithoutTaking()

	unlock := e.svc.HoldAppLockForTests("whoami") // a volume run, say, holds the app
	type answer struct {
		rec store.DeploymentRecord
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		rec, err := e.svc.Deploy(ctx, tokenWhoami("new"), app.TriggerManual)
		answered <- answer{rec, err}
	}()
	waitFor(t, "the deploy's record", func() bool {
		recs, _ := e.store.ListDeployments(ctx, "whoami", 1)
		return len(recs) == 1 && recs[0].Status == store.StatusPending
	})
	e.pastWindow() // the deploy waits for the lock longer than the window
	unlock()

	got := <-answered
	if got.err != nil || got.rec.Status != store.StatusPending || !NomadTimedOut(got.rec.Error) {
		t.Fatalf("Deploy() = %s %q, %v; want a started, pending deploy with the register's error", got.rec.Status, got.rec.Error, got.err)
	}
	e.waitReads(t, 2) // Nomad said "no such version" more than once, and the deploy waits on
	if inside, _ := e.store.GetDeployment(ctx, got.rec.Deployment.ID); inside.Status != store.StatusPending {
		t.Fatalf("after Nomad's first no = %s %q, want pending: the window began when the register ran out of time", inside.Status, inside.Error)
	}
	if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
		t.Errorf("live secrets = %v, want the new values: Nomad may still apply the register", live)
	}

	if applied := e.nomad.ApplyHeldRegisters(); applied != 1 {
		t.Fatalf("ApplyHeldRegisters = %d, want the one held register", applied)
	}
	final := waitFinal(t, e.store, got.rec.Deployment.ID)
	waitIdle(t, e.svc, "whoami")
	if final.Status != store.StatusHealthy || final.Error != "" || len(final.Warnings) != 0 {
		t.Errorf("final = %s %q warnings %v; want healthy with neither", final.Status, final.Error, final.Warnings)
	}
	if live := e.secrets.Live("whoami"); !live.Equal(tokenSets("new")) {
		t.Errorf("live secrets = %v, want the new values", live)
	}
}
