package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/store"
)

func TestRunScheduleNow(t *testing.T) {
	ctx := context.Background()
	l := newSchedLab(t)
	live, err := l.store.LatestHealthyDeployment(ctx, "whoami")
	if err != nil {
		t.Fatal(err)
	}
	sc := l.create("report", "0 3 * * *", "sh", "-c", "echo done")

	r := l.runNow(sc.ID)
	if r.Status != store.RunRunning || r.Trigger != RunTriggerOwner || r.SlotAt != nil ||
		r.DeploymentID == nil || *r.DeploymentID != live.Deployment.ID || r.JobVersion == nil ||
		!slices.Equal(r.Command, []string{"sh", "-c", "echo done"}) {
		t.Fatalf("run = %+v", r)
	}
	jobID := job(r.ID)
	j := l.nomad.Job(jobID)
	if j == nil {
		t.Fatalf("no job %s in Nomad", jobID)
	}
	task := j.TaskGroups[0].Tasks[0]
	if j.Meta["caravana.schedule"] != sc.ID || j.Meta["caravana.run"] != r.ID || task.Name != "web" ||
		task.Config["image"] != live.Deployment.Digests["web"] || *task.Resources.MemoryMB != 256 {
		t.Errorf("job meta %v, task %s, config %v", j.Meta, task.Name, task.Config)
	}
	path := nomadjob.ScheduleRunVariablePath(jobID)
	if got := l.nomad.Variable(path); got["API_TOKEN"] != schedSecret {
		t.Errorf("the run's variable = %v keys, want the service's secret", len(got))
	}
	if row := l.stored(r.ID); row.Status != store.RunRunning {
		t.Errorf("row = %s", row.Status)
	}

	t.Run("a second run while one goes is refused when the schedule skips", func(t *testing.T) {
		if _, err := l.svc.RunScheduleNow(ctx, sc.ID); !errors.Is(err, ErrRunGoing) {
			t.Fatalf("RunScheduleNow = %v, want ErrRunGoing", err)
		}
		if n := len(l.runs(sc.ID)); n != 1 {
			t.Errorf("%d rows, want 1: a refused owner run writes nothing", n)
		}
	})

	t.Run("the run ends, is recorded and its job and variable are gone", func(t *testing.T) {
		l.nomad.FinishRunExit(jobID, 0)
		l.nomad.SetRunLogs(jobID, []byte("done\n"), nil)
		l.follow()
		row := l.stored(r.ID)
		if row.Status != store.RunOK || row.ExitCode == nil || *row.ExitCode != 0 || !row.OutputKept || row.Stdout != "done\n" {
			t.Errorf("row = %+v", row)
		}
		if !l.nomad.Purged(jobID) || l.nomad.Variable(path) != nil {
			t.Errorf("purged %v, variable %v", l.nomad.Purged(jobID), l.nomad.Variable(path) != nil)
		}
	})

	t.Run("overlap allowed: three at once, not four", func(t *testing.T) {
		skip := false
		many, err := l.svc.CreateSchedule(ctx, NewSchedule{App: "whoami", Name: "many", Command: []string{"sleep", "60"},
			Cron: "0 3 * * *", SkipIfRunning: &skip})
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			l.runNow(many.ID)
		}
		if _, err := l.svc.RunScheduleNow(ctx, many.ID); !errors.Is(err, ErrRunGoing) {
			t.Fatalf("a fourth run = %v, want ErrRunGoing", err)
		}
	})
}

func TestRunScheduleNowRefusals(t *testing.T) {
	ctx := context.Background()

	t.Run("a stopped app", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		if err := l.store.SetAppStopped(ctx, "whoami", new(l.clock.Now())); err != nil {
			t.Fatal(err)
		}
		if _, err := l.svc.RunScheduleNow(ctx, sc.ID); !errors.Is(err, ErrAppStopped) {
			t.Errorf("RunScheduleNow = %v, want ErrAppStopped", err)
		}
	})
	t.Run("a deploy going", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		if _, err := l.store.CreateDeployment(ctx, "whoami", app.Deployment{ID: "dep-pending", Trigger: app.TriggerManual,
			Digests: map[string]string{"web": "traefik/whoami@" + whoamiDigest}}, nil, nil, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := l.svc.RunScheduleNow(ctx, sc.ID); !errors.Is(err, ErrNoLiveDeployment) {
			t.Errorf("RunScheduleNow = %v, want ErrNoLiveDeployment", err)
		}
		if n := len(l.runs(sc.ID)); n != 0 {
			t.Errorf("%d rows written", n)
		}
	})
	t.Run("Nomad refuses the job", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		l.nomad.RejectNext(400, "job is invalid")
		r, err := l.svc.RunScheduleNow(ctx, sc.ID)
		if err != nil {
			t.Fatalf("RunScheduleNow = %v, want the run back without an error", err)
		}
		if r.Status != store.RunCouldNotStart || r.Error != "Nomad refused the job" {
			t.Errorf("run = %s %q", r.Status, r.Error)
		}
		if row := l.stored(r.ID); row.Status != store.RunCouldNotStart || row.Error != "Nomad refused the job" {
			t.Errorf("row = %s %q", row.Status, row.Error)
		}
		// The start deletes nothing (tjrd): the watcher purges the variable the refused register left
		// (TestFailedStartIsPurgedByTheWatcher), here by a pass of our own.
		l.follow()
		if v := l.nomad.Variable(nomadjob.ScheduleRunVariablePath(job(r.ID))); v != nil {
			t.Error("the refused run's variable is still in Nomad after the watcher's pass")
		}
	})
	t.Run("Nomad can't be reached", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		l.nomad.Down()
		defer l.nomad.Up()
		r, err := l.svc.RunScheduleNow(ctx, sc.ID)
		if err == nil {
			t.Fatal("RunScheduleNow succeeded with Nomad down")
		}
		if row := l.stored(r.ID); row.Status != store.RunCouldNotStart || row.Error != "Nomad couldn't be reached" {
			t.Errorf("row = %s %q", row.Status, row.Error)
		}
		// Only a deadline is watched on every pass for a late register; any other failure is purged once,
		// trying again until it works (TestFailedStartIsPurgedByTheWatcher).
		if n := l.unpurged(); n != 1 {
			t.Errorf("%d jobs wait for a purge, want 1", n)
		}
		if n := l.stalledJobs(); n != 0 {
			t.Errorf("%d stalled jobs are watched, want none", n)
		}
	})
}

// unpurged is how many run jobs wait for the watcher's next purge.
func (l *schedLab) unpurged() int {
	l.svc.runMu.Lock()
	defer l.svc.runMu.Unlock()
	return len(l.svc.unpurged)
}

// stalledJobs is how many run jobs the watcher purges on every pass, as their register stalled.
func (l *schedLab) stalledJobs() int {
	l.svc.runMu.Lock()
	defer l.svc.runMu.Unlock()
	return len(l.svc.stalled)
}

// stallRegister makes Nomad stall every job register, with the run's budget set to a second so the
// stall ends the start. onHeld runs when the register request has arrived (nil: nothing).
func (l *schedLab) stallRegister(onHeld func()) {
	l.svc.budget = time.Second
	l.nomad.HoldJobRegisters(func() {
		if onHeld != nil {
			onHeld()
		}
	})
}

// A run where Nomad stalled (73nw, R1, R2, R12): the row is settled could_not_start with Nomad's
// stall in words, before it can stay "starting" for the watcher to call it lost. The caller going
// away during the stall changes nothing: startRun's context is WithoutCancel (R8's premise).
func TestRunNowNomadStalled(t *testing.T) {
	tests := []struct {
		name string
		// cancelCaller cancels the caller's context once Nomad holds the register.
		cancelCaller bool
	}{
		{name: "the caller waits"},
		{name: "the caller's context is cancelled during the stall: startRun's context is WithoutCancel", cancelCaller: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newSchedLab(t)
			sc := l.create("x", "0 3 * * *")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			onHeld := func() {}
			if tt.cancelCaller {
				onHeld = cancel
			}
			l.stallRegister(onHeld)

			r, err := l.svc.RunScheduleNow(ctx, sc.ID)
			if err == nil || !NomadTimedOut(err.Error()) {
				t.Fatalf("RunScheduleNow error = %v, want the stall", err)
			}
			if r.Status != store.RunCouldNotStart || r.Error != NomadTimedOutWords {
				t.Errorf("answer = %s %q, want could_not_start %q", r.Status, r.Error, NomadTimedOutWords)
			}
			row := l.stored(r.ID)
			if row.Status != store.RunCouldNotStart || row.Error != "Nomad didn't answer in time" || row.FinishedAt == nil {
				t.Fatalf("row = %s %q finished %v, want could_not_start \"Nomad didn't answer in time\"", row.Status, row.Error, row.FinishedAt)
			}

			// The watcher's next pass leaves it alone: it isn't "lost while Caravana was restarting".
			l.follow()
			if after := l.stored(r.ID); after.Status != row.Status || after.Error != row.Error || !after.FinishedAt.Equal(*row.FinishedAt) {
				t.Errorf("after a watcher pass = %s %q, want it unchanged (%s %q)", after.Status, after.Error, row.Status, row.Error)
			}

			// Needs-you says "Couldn't start." (R5), as for any run that couldn't.
			items := attentionKinds(t, l.svc, AttentionScheduleFailed)
			if len(items) != 1 || items[0].Detail != "Couldn't start." {
				t.Errorf("needs-you = %+v, want one item with \"Couldn't start.\"", items)
			}
		})
	}
}

// stalledSecretStore is a secret store whose read fails with err.
type stalledSecretStore struct {
	secrets.Provider
	err error
}

func (p stalledSecretStore) Read(context.Context, string) (secrets.Sets, error) { return nil, p.err }

// The secrets step of a run (R3): a read that Nomad stalled on says so, any other failure keeps "the
// secret store couldn't be read".
func TestRunNowSecretReadFails(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"a deadline text, as the Nomad variables store words it",
			fmt.Errorf("%w: %w: read nomad/jobs/whoami: Nomad at http://x didn't answer in time", secrets.ErrUnavailable, deploy.ErrNomadUnavailable),
			"Nomad didn't answer in time"},
		{"the store unreachable",
			fmt.Errorf("%w: %w: Nomad is unreachable at http://x (read nomad/jobs/whoami): dial tcp: i/o timeout", secrets.ErrUnavailable, deploy.ErrNomadUnavailable),
			"the secret store couldn't be read"},
		{"the store refusing", fmt.Errorf("%w: Nomad refused the token", secrets.ErrUnavailable), "the secret store couldn't be read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newSchedLab(t)
			sc := l.create("x", "0 3 * * *")
			l.svc.secrets = stalledSecretStore{Provider: l.svc.secrets, err: tt.err}
			r, err := l.svc.RunScheduleNow(context.Background(), sc.ID)
			if err == nil {
				t.Fatal("RunScheduleNow succeeded with the secret store failing")
			}
			if row := l.stored(r.ID); row.Status != store.RunCouldNotStart || row.Error != tt.want {
				t.Errorf("row = %s %q, want could_not_start %q", row.Status, row.Error, tt.want)
			}
		})
	}
}

// stalledOr words a stall for a run, and everything else (a dial that timed out included) as the
// caller's own words (R2, R3, R12).
func TestStalledOr(t *testing.T) {
	const other = "Nomad couldn't be reached"
	tests := []struct {
		name string
		err  string
		want string
	}{
		{"a register Nomad didn't answer", "nomad unavailable: register job whoami_run-1: Nomad at http://x didn't answer in time", NomadTimedOutWords},
		{"a variable write Nomad didn't answer", "nomad unavailable: write variable nomad/jobs/x: Nomad at http://x didn't answer in time", NomadTimedOutWords},
		{"a secret read, wrapped", "secret store unavailable: nomad unavailable: read variable: Nomad at http://x didn't answer in time", NomadTimedOutWords},
		{"a dial that timed out", "nomad unavailable: Nomad is unreachable at http://x (register job j): Put \"http://x/v1/jobs\": dial tcp 10.0.0.1:4646: i/o timeout", other},
		{"a refused connection", "nomad unavailable: Nomad is unreachable at http://x (register job j): dial tcp: connection refused", other},
		{"a call its caller cancelled", "nomad unavailable: register job j: cancelled before Nomad at http://x answered", other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stalledOr(errors.New(tt.err), other); got != tt.want {
				t.Errorf("stalledOr(%q) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

// After a stall at the register (73nw, decided 2026-12-16), the run's job and variable are purged by the
// watcher, not on the request: the caller's answer must arrive before the server's write timeout. The
// watcher purges the job on every pass for stalledPurgeWindow, as Nomad may apply the late register after
// a pass, and retries a purge Nomad couldn't take.
func TestStalledRegisterIsPurged(t *testing.T) {
	ctx := context.Background()
	path := func(runID string) string { return nomadjob.ScheduleRunVariablePath(job(runID)) }
	t.Run("the purge is off the request: the watcher's pass purges it", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		l.stallRegister(nil)
		r, _ := l.svc.RunScheduleNow(ctx, sc.ID)
		// The register never reached Nomad's store, so the purge finds no job (a 404 Nomad's fake
		// doesn't mark Purged): what counts is that the watcher asked, and the request didn't.
		if n := l.nomad.PurgeRequests(job(r.ID)); n != 0 {
			t.Errorf("Nomad was asked %d times to purge the job on the request", n)
		}
		if n := l.stalledJobs(); n != 1 {
			t.Fatalf("%d stalled jobs are watched, want 1", n)
		}
		l.follow()
		if l.nomad.PurgeRequests(job(r.ID)) == 0 || l.nomad.Job(job(r.ID)) != nil || l.nomad.Variable(path(r.ID)) != nil {
			t.Errorf("after the pass: %d purge requests, job %v, variable %v", l.nomad.PurgeRequests(job(r.ID)), l.nomad.Job(job(r.ID)), l.nomad.Variable(path(r.ID)))
		}
	})
	t.Run("Nomad is down at the pass: the entry stays and a later pass purges it", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		l.stallRegister(nil)
		r, _ := l.svc.RunScheduleNow(ctx, sc.ID)
		l.nomad.Down()
		l.follow()
		l.nomad.Up()
		if n := l.nomad.PurgeRequests(job(r.ID)); n != 0 {
			t.Errorf("%d purge requests reached a Nomad that was down", n)
		}
		if n := l.stalledJobs(); n != 1 {
			t.Errorf("%d stalled jobs are watched after a pass that couldn't reach Nomad, want 1", n)
		}
		l.follow()
		if l.nomad.PurgeRequests(job(r.ID)) == 0 || l.nomad.Job(job(r.ID)) != nil || l.nomad.Variable(path(r.ID)) != nil {
			t.Errorf("after the next pass: %d purge requests, job %v, variable %v", l.nomad.PurgeRequests(job(r.ID)), l.nomad.Job(job(r.ID)), l.nomad.Variable(path(r.ID)))
		}
	})
	t.Run("Nomad registers the job late, after a pass: the next pass purges it", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		l.stallRegister(nil)
		r, _ := l.svc.RunScheduleNow(ctx, sc.ID)
		l.follow()
		if n := l.nomad.ApplyHeldRegisters(); n != 1 {
			t.Fatalf("Nomad held %d registers, want 1", n)
		}
		if l.nomad.Job(job(r.ID)) == nil {
			t.Fatal("the late register didn't register the job")
		}
		l.follow()
		if l.nomad.Job(job(r.ID)) != nil || !l.nomad.Purged(job(r.ID)) {
			t.Errorf("after the next pass: job %v, purged %t", l.nomad.Job(job(r.ID)), l.nomad.Purged(job(r.ID)))
		}
		if row := l.stored(r.ID); row.Status != store.RunCouldNotStart || row.Error != NomadTimedOutWords {
			t.Errorf("row = %s %q, want it unchanged", row.Status, row.Error)
		}
	})
	t.Run("the answer doesn't wait on a purge: Nomad stalls purges too", func(t *testing.T) {
		// The review's case (73nw): the run's budget, then the request's answer, which must reach the
		// caller before the server's write timeout (cmd/caravana/main.go). A purge on the request would
		// add purgeTimeout on a Nomad that is stalling.
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		l.stallRegister(nil)
		l.nomad.HoldJobPurges(true)
		start := time.Now()
		r, err := l.svc.RunScheduleNow(ctx, sc.ID)
		elapsed := time.Since(start)
		if err == nil || !NomadTimedOut(err.Error()) {
			t.Fatalf("RunScheduleNow = %v, want the stall", err)
		}
		if limit := l.svc.budget + 2*time.Second; elapsed > limit {
			t.Errorf("RunScheduleNow answered after %v, want within the budget and a margin (%v)", elapsed, limit)
		}
		if n := l.nomad.PurgeRequests(job(r.ID)); n != 0 {
			t.Errorf("%d purge requests on the request", n)
		}
		if row := l.stored(r.ID); row.Status != store.RunCouldNotStart || row.Error != NomadTimedOutWords {
			t.Errorf("row = %s %q", row.Status, row.Error)
		}
		l.nomad.HoldJobPurges(false) // the test's clean-up purges too
	})
	t.Run("the window ends: the watcher lets the job go", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		l.stallRegister(nil)
		l.svc.RunScheduleNow(ctx, sc.ID)
		l.follow()
		if n := l.stalledJobs(); n != 1 {
			t.Fatalf("%d stalled jobs are watched inside the window, want 1", n)
		}
		l.clock.Advance(stalledPurgeWindow + time.Second)
		l.follow()
		if n := l.stalledJobs(); n != 0 {
			t.Errorf("%d stalled jobs are watched after the window, want 0", n)
		}
	})
}

// A start that fails for any reason but a stall (tjrd) deletes nothing on the request, as a Nomad that stalls the
// delete would hold the answer past the server's write timeout. The job and its variable go to the watcher,
// which purges them once and tries again until Nomad takes it.
func TestFailedStartIsPurgedByTheWatcher(t *testing.T) {
	ctx := context.Background()
	path := func(runID string) string { return nomadjob.ScheduleRunVariablePath(job(runID)) }
	// woken says the run watcher was woken since woke was taken: the failed start asked for its pass.
	woken := func(t *testing.T, woke <-chan struct{}) {
		t.Helper()
		select {
		case <-woke:
		default:
			t.Error("the failed start didn't wake the run watcher")
		}
	}
	t.Run("Nomad refuses the register and stalls every delete: the answer doesn't wait, the watcher purges later", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		l.nomad.RejectNext(400, "job is invalid")
		// A delete of the variable (or a purge) on the request would hold it for its own timeout, 5 s; the run
		// watcher, woken by the failed start, may try one too, and holds on it without being the request.
		l.nomad.HoldVariableDeletes(true)
		l.nomad.HoldJobPurges(true)
		t.Cleanup(func() { l.nomad.HoldVariableDeletes(false); l.nomad.HoldJobPurges(false) })
		woke := l.svc.wakes.channel(runsKey)
		start := time.Now()
		r, err := l.svc.RunScheduleNow(ctx, sc.ID)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("RunScheduleNow = %v, want the run back without an error", err)
		}
		if limit := purgeTimeout - time.Second; elapsed > limit {
			t.Errorf("RunScheduleNow answered after %v, want before any delete of Nomad's timeout (%v)", elapsed, limit)
		}
		woken(t, woke)
		if n := l.unpurged(); n != 1 {
			t.Fatalf("%d jobs wait for a purge, want 1", n)
		}
		if l.nomad.Variable(path(r.ID)) == nil {
			t.Error("the variable is gone while every delete stalls")
		}
		l.nomad.HoldVariableDeletes(false)
		l.nomad.HoldJobPurges(false)
		l.follow()
		if l.nomad.Variable(path(r.ID)) != nil || l.unpurged() != 0 {
			t.Errorf("after the pass: variable %v, %d waiting", l.nomad.Variable(path(r.ID)), l.unpurged())
		}
	})
	t.Run("Nomad can't be reached: the entry stays until a pass reaches Nomad", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("x", "0 3 * * *")
		l.nomad.Down()
		woke := l.svc.wakes.channel(runsKey)
		r, err := l.svc.RunScheduleNow(ctx, sc.ID)
		if err == nil {
			t.Fatal("RunScheduleNow succeeded with Nomad down")
		}
		woken(t, woke)
		if n := l.unpurged(); n != 1 {
			t.Fatalf("%d jobs wait for a purge, want 1", n)
		}
		l.follow() // Nomad is still down
		if n := l.unpurged(); n != 1 {
			t.Errorf("%d jobs wait after a pass that couldn't reach Nomad, want 1", n)
		}
		l.nomad.Up()
		l.follow()
		if n := l.unpurged(); n != 0 || l.nomad.PurgeRequests(job(r.ID)) == 0 {
			t.Errorf("after the pass that reached Nomad: %d waiting, %d purge requests, want none waiting and a purge", n, l.nomad.PurgeRequests(job(r.ID)))
		}
	})
}

func TestStopScheduleRun(t *testing.T) {
	ctx := context.Background()
	l := newSchedLab(t)
	sc := l.create("long", "0 3 * * *", "sleep", "600")
	r := l.runNow(sc.ID)
	l.nomad.StartRun(job(r.ID))

	got, err := l.svc.StopScheduleRun(ctx, sc.ID, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.RunRunning || l.nomad.Stops(job(r.ID)) != 1 {
		t.Errorf("after Stop: %s, %d stops", got.Status, l.nomad.Stops(job(r.ID)))
	}
	if row := l.stored(r.ID); row.StopReason != stopOwner || row.StopRequestedAt == nil {
		t.Errorf("intent = %q at %v", row.StopReason, row.StopRequestedAt)
	}
	l.follow()
	row := l.stored(r.ID)
	if row.Status != store.RunStopped || row.Error != "stopped by the owner" || row.ExitCode == nil || *row.ExitCode != 143 {
		t.Errorf("settled = %s %q %v", row.Status, row.Error, row.ExitCode)
	}
	if !l.nomad.Purged(job(r.ID)) {
		t.Error("the stopped run's job wasn't purged")
	}
	if _, err := l.svc.StopScheduleRun(ctx, sc.ID, r.ID); !errors.Is(err, ErrRunNotRunning) {
		t.Errorf("stopping it again = %v, want ErrRunNotRunning", err)
	}
	if _, err := l.svc.StopScheduleRun(ctx, sc.ID, "nope"); !errors.Is(err, ErrRunNotFound) {
		t.Errorf("an unknown run = %v, want ErrRunNotFound", err)
	}
}

func TestStopAppStopsRuns(t *testing.T) {
	ctx := context.Background()
	l := newSchedLab(t)
	sc := l.create("long", "0 3 * * *", "sleep", "600")
	r := l.runNow(sc.ID)
	l.nomad.StartRun(job(r.ID))
	if _, err := l.svc.StopApp(ctx, "whoami", app.TriggerManual); err != nil {
		t.Fatal(err)
	}
	if l.nomad.Stops(job(r.ID)) != 1 {
		t.Errorf("the run's job was stopped %d times, want 1", l.nomad.Stops(job(r.ID)))
	}
	l.follow()
	if row := l.stored(r.ID); row.Status != store.RunStopped || row.StopReason != stopAppStopped || row.Error != "the app was stopped" {
		t.Errorf("settled = %s %q (%s)", row.Status, row.Error, row.StopReason)
	}
}

// An app Nomad couldn't stop keeps its runs: no intent is written and no run
// job is stopped, so nothing is later recorded as "the app was stopped" while
// the app runs on.
func TestStopAppRefusedKeepsRuns(t *testing.T) {
	ctx := context.Background()
	l := newSchedLab(t)
	sc := l.create("long", "0 3 * * *", "sleep", "600")
	r := l.runNow(sc.ID)
	l.nomad.StartRun(job(r.ID))
	l.nomad.Down()
	if _, err := l.svc.StopApp(ctx, "whoami", app.TriggerManual); err == nil {
		t.Fatal("StopApp with Nomad down succeeded")
	}
	if l.nomad.Stops(job(r.ID)) != 0 {
		t.Errorf("the run's job was stopped %d times, want 0", l.nomad.Stops(job(r.ID)))
	}
	if row := l.stored(r.ID); row.Status != store.RunRunning || row.StopReason != "" {
		t.Errorf("run = %s with stop reason %q; want still running with no intent", row.Status, row.StopReason)
	}
}

func TestDeleteScheduleEndsItsRuns(t *testing.T) {
	ctx := context.Background()
	l := newSchedLab(t)
	sc := l.create("long", "0 3 * * *", "sleep", "600")
	r := l.runNow(sc.ID)
	l.nomad.StartRun(job(r.ID))
	if err := l.svc.DeleteSchedule(ctx, sc.ID); err != nil {
		t.Fatal(err)
	}
	if !l.nomad.Purged(job(r.ID)) || l.nomad.Variable(nomadjob.ScheduleRunVariablePath(job(r.ID))) != nil {
		t.Error("the run going was left in Nomad")
	}
	if _, err := l.store.GetRun(ctx, r.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the run's row = %v, want gone", err)
	}
}

func TestMaskSecrets(t *testing.T) {
	tests := []struct {
		name    string
		out     string
		secrets map[string]string
		want    string
	}{
		{"nothing to mask", "hello\n", map[string]string{"TOKEN": "abcdef123"}, "hello\n"},
		{"one value, twice", "a=abcdef123 b=abcdef123", map[string]string{"TOKEN": "abcdef123"},
			"a=[secret TOKEN] b=[secret TOKEN]"},
		{"values under 6 bytes stay", "on 12345 yes", map[string]string{"FLAG": "on", "PIN": "12345"}, "on 12345 yes"},
		{"exactly 6 bytes is masked", "pin=123456", map[string]string{"PIN": "123456"}, "pin=[secret PIN]"},
		{"the longer value wins where one holds the other", "postgres://u:hunter22@db",
			map[string]string{"PASSWORD": "hunter22", "URL": "postgres://u:hunter22@db"}, "[secret URL]"},
		{"a value inside a replacement's text isn't masked again", "x=secret!",
			map[string]string{"A": "secret!", "B": "[secret A]"}, "x=[secret A]"},
		{"no secrets", "abc", nil, "abc"},
		{"no output", "", map[string]string{"TOKEN": "abcdef123"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(maskSecrets([]byte(tt.out), tt.secrets)); got != tt.want {
				t.Errorf("maskSecrets = %q, want %q", got, tt.want)
			}
		})
	}
}
