package service

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Back up now and Restore when Nomad stalls, refuses or a deploy has the app.

const (
	restoreJob = "whoami_web_restore"
	// backupAnswer is well over every limit these tests set, and well under a test that hangs.
	backupAnswer = 5 * time.Second
)

// restoresOf are the app's restore records.
func restoresOf(t *testing.T, e *env) []store.RestoreRecord {
	t.Helper()
	got, err := e.store.ListRestores(context.Background(), "whoami", 0)
	if err != nil {
		t.Fatalf("ListRestores: %v", err)
	}
	return got
}

func TestRestoreDumpWhenNomadStalls(t *testing.T) {
	newEnv := func(t *testing.T) (*env, store.BackupRecord, context.Context) {
		t.Helper()
		e, b, _ := newPlacesEnv(t)
		e.svc.SetNomadReadLimitForTests(stallLimit)
		e.svc.budget = stallLimit
		return e, b, e.svc.LimitNomadReads(context.Background())
	}
	// started is what a Register that may have landed leaves: the record beside the error, still running.
	started := func(t *testing.T, e *env, r store.RestoreRecord, err error) {
		t.Helper()
		if err == nil || errors.Is(err, ErrNothingRestored) {
			t.Fatalf("error = %v, want one that doesn't say nothing was restored", err)
		}
		list := restoresOf(t, e)
		if r.ID == "" || len(list) != 1 || list[0].ID != r.ID || list[0].Status != store.BackupRunning {
			t.Fatalf("record = %+v, stored %+v; want one running restore", r, list)
		}
		events := auditEntries(t, e.store)
		if len(events) == 0 || events[0].Action != audit.ActionRestored {
			t.Errorf("audit = %+v, want the restore noted", events)
		}
	}

	t.Run("a stall before the place is known restores nothing", func(t *testing.T) {
		e, b, ctx := newEnv(t)
		e.nomad.StallReads("/v1/jobs")
		start := time.Now()
		r, err := e.svc.Restore(ctx, "whoami", b.ID, "main")
		wantTimedOut(t, err)
		wantWithin(t, start, backupAnswer)
		if !errors.Is(err, ErrNothingRestored) || r.ID != "" || len(restoresOf(t, e)) != 0 {
			t.Errorf("Restore = %+v, %v; want nothing restored and no record", r, err)
		}
	})

	t.Run("another restore began while the backup was looked for", func(t *testing.T) {
		e, b, _ := newPlacesEnv(t)
		e.nomad.FinishOnRegisterPrefix("_backup-check-", true, "", func(*api.Job) (string, string) {
			if err := e.store.SaveRestore(context.Background(), store.RestoreRecord{ID: "other", AppID: "whoami", Service: "web",
				BackupID: b.ID, Engine: b.Engine, Status: store.BackupRunning, CreatedAt: time.Now().UTC()}); err != nil {
				t.Error(err)
			}
			return "caravana-check: found 1\n", ""
		})
		r, err := e.svc.Restore(context.Background(), "whoami", b.ID, "")
		if !errors.Is(err, ErrBackupRunning) || r.ID != "" {
			t.Errorf("Restore = %+v, %v; want ErrBackupRunning", r, err)
		}
		if e.nomad.Job(restoreJob) != nil {
			t.Error("the restore's job was registered")
		}
	})

	t.Run("the register lands and isn't answered", func(t *testing.T) {
		e, b, ctx := newEnv(t)
		e.nomad.StallAppliedWrites("/v1/jobs")
		start := time.Now()
		r, err := e.svc.Restore(ctx, "whoami", b.ID, "main")
		wantWithin(t, start, backupAnswer)
		wantTimedOut(t, err)
		started(t, e, r, err)
		if e.nomad.Job(restoreJob) == nil {
			t.Error("the job isn't there")
		}
		e.nomad.ReleaseWrites()
		if _, err := e.svc.Restore(context.Background(), "whoami", b.ID, "main"); !errors.Is(err, ErrBackupRunning) {
			t.Errorf("a second restore = %v, want ErrBackupRunning", err)
		}
	})

	t.Run("the register never lands: the record was there first, and fails after the window", func(t *testing.T) {
		e, b, ctx := newEnv(t)
		arrived := e.nomad.StallWrites("/v1/jobs")
		var r store.RestoreRecord
		var err error
		done := make(chan struct{})
		go func() {
			defer close(done)
			r, err = e.svc.Restore(ctx, "whoami", b.ID, "main")
		}()
		<-arrived
		if list := restoresOf(t, e); len(list) != 1 || list[0].Status != store.BackupRunning {
			t.Errorf("records when the register arrived = %+v, want the running restore", list)
		}
		<-done
		wantTimedOut(t, err)
		started(t, e, r, err)
		e.nomad.ReleaseWrites()

		e.svc.recordRestores(context.Background())
		if got := restoresOf(t, e)[0]; got.Status != store.BackupRunning {
			t.Fatalf("within the window the restore is %q, want running: Nomad may take the register late", got.Status)
		}
		// The record is aged rather than the window shortened, which the watcher reads meanwhile.
		db, err := sql.Open("sqlite", filepath.Join(e.dir, "caravana.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("UPDATE restores SET created_at = '2000-01-01T00:00:00Z' WHERE id = ?", r.ID); err != nil {
			t.Fatal(err)
		}
		e.svc.recordRestores(context.Background())
		if got := restoresOf(t, e)[0]; got.Status != store.BackupFailed || got.FinishedAt == nil {
			t.Errorf("after the window the restore is %+v, want failed", got)
		}
	})

	t.Run("the connection breaks after the register left", func(t *testing.T) {
		e, b, ctx := newEnv(t)
		e.nomad.BreakWrites("/v1/jobs")
		r, err := e.svc.Restore(ctx, "whoami", b.ID, "main")
		if !errors.Is(err, deploy.ErrMayHaveLanded) {
			t.Fatalf("error = %v, want one Nomad may have taken", err)
		}
		started(t, e, r, err)
	})

	t.Run("a refused register leaves no record", func(t *testing.T) {
		e, b, ctx := newEnv(t)
		e.nomad.RejectNext(500, "no room")
		r, err := e.svc.Restore(ctx, "whoami", b.ID, "main")
		if err == nil || r.ID != "" || errors.Is(err, ErrNothingRestored) {
			t.Fatalf("Restore = %+v, %v; want Nomad's refusal alone", r, err)
		}
		if list := restoresOf(t, e); len(list) != 0 {
			t.Fatalf("records = %+v, want none", list)
		}
		if _, err := e.svc.Restore(context.Background(), "whoami", b.ID, "main"); err != nil {
			t.Errorf("a second restore = %v, want it to start", err)
		}
	})
}

// A deploy that has the app holds the owner's backup and restore for a while, not for ever; the
// schedule's waits as long as it takes.
func TestVolumeRunsWhileADeployHasTheApp(t *testing.T) {
	const lockWait = 200 * time.Millisecond
	l := newVolumeLab(t)
	l.svc.SetRunLockWaitForTests(lockWait)
	ctx := context.Background()
	l.render(l.id(0))
	l.answer(l.id(0), labSuccess)
	first, err := l.svc.BackUpNow(ctx, "whoami", "web")
	if err != nil {
		t.Fatalf("BackUpNow: %v", err)
	}
	l.settled(first.ID)
	l.released()

	state := l.svc.stateOf("whoami")
	state.mu.Lock() // as a deploy does
	for name, run := range map[string]func() error{
		"back up now": func() error { _, err := l.svc.BackUpNow(ctx, "whoami", "web"); return err },
		"restore":     func() error { _, err := l.svc.Restore(ctx, "whoami", first.ID, ""); return err },
	} {
		start := time.Now()
		if err := run(); !errors.Is(err, ErrAppBusy) {
			t.Errorf("%s = %v, want ErrAppBusy", name, err)
		}
		wantWithin(t, start, backupAnswer)
	}

	l.render(l.id(1))
	l.answer(l.id(1), labSuccess)
	done := make(chan error, 1)
	go func() {
		_, err := l.svc.backUpNow(ctx, "whoami", "web", store.BackupTriggerTimer)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the scheduled backup didn't wait for the deploy: %v", err)
	case <-time.After(3 * lockWait):
	}
	state.mu.Unlock()
	if err := <-done; err != nil {
		t.Fatalf("the scheduled backup = %v, want it to start once the deploy ended", err)
	}
	l.settled(l.id(1))
}

func TestVolumeBackupStartThatDoesNotEndWell(t *testing.T) {
	t.Run("the copy goes away", func(t *testing.T) {
		l := newVolumeLab(t)
		reads := l.nomad.StallReads("/v1/client/fs/cat/")
		done := make(chan error, 1)
		go func() {
			_, err := l.svc.BackUpNow(context.Background(), "whoami", "web")
			done <- err
		}()
		<-reads
		l.nomad.SetCopies("whoami")
		l.nomad.ReleaseReads()
		err := <-done
		if !errors.Is(err, ErrCopyGone) || !errors.Is(err, ErrNoRunningCopy) {
			t.Fatalf("BackUpNow = %v, want ErrCopyGone", err)
		}
		waitFor(t, "the request to be cleared", func() bool { return l.request() == "" })
		l.released()
	})

	t.Run("a write Nomad doesn't answer", func(t *testing.T) {
		l := newVolumeLab(t)
		l.svc.budget = stallLimit
		l.svc.SetNomadReadLimitForTests(stallLimit)
		l.nomad.StallWrites("/v1/var/")
		start := time.Now()
		_, err := l.svc.BackUpNow(l.svc.LimitNomadReads(context.Background()), "whoami", "web")
		wantTimedOut(t, err)
		wantWithin(t, start, backupAnswer)
		if list, _ := l.store.ListBackups(context.Background(), "whoami", 0); len(list) != 0 {
			t.Errorf("records = %+v, want none", list)
		}
		l.nomad.ReleaseWrites()
		l.released()
	})

	t.Run("the budget ends while the copy hasn't shown the request: the run goes on", func(t *testing.T) {
		l := newVolumeLab(t)
		l.svc.budget = time.Second
		l.svc.deployer.Timing.RenderWait = time.Minute
		l.answer(l.id(0), labSuccess)
		rec, err := l.svc.BackUpNow(context.Background(), "whoami", "web")
		if err != nil {
			t.Fatalf("BackUpNow = %v, want the run started", err)
		}
		if got := l.settled(rec.ID); got.Status != store.BackupSucceeded {
			t.Errorf("run = %+v, want it succeeded", got)
		}
		l.released()
	})
}

// A scheduled restore whose Register wasn't answered is one record, the running one: no second record
// says it was refused.
func TestScheduledRestoreThatMayHaveStarted(t *testing.T) {
	ctx := context.Background()
	e := newCopyEnv(t)
	freezeCopies(t, e)
	b := seedBackup(t, e, 0, false)
	clock := e.svc.clock.(*fakeClock)
	if _, err := e.store.PinBackup(ctx, "whoami", b.ID, "golden", clock.Now()); err != nil {
		t.Fatal(err)
	}
	l := &volumeLab{env: e, t: t, t0: clock.Now(), clock: clock}
	l.setRestoreSchedule("0 4 * * *", "golden")
	clock.Set(time.Date(clock.Now().Year(), clock.Now().Month(), clock.Now().Day(), 4, 0, 20, 0, time.UTC))
	e.svc.budget = stallLimit
	e.nomad.StallAppliedWrites("/v1/jobs")

	e.svc.runDueRestores(ctx, map[string]string{})

	list := restoresOf(t, e)
	if len(list) != 1 || list[0].Status != store.BackupRunning || list[0].Trigger != store.RestoreTriggerSchedule {
		t.Fatalf("restores = %+v, want one running scheduled restore", list)
	}
}
