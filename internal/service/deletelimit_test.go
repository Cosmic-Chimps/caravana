package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// deletedEntries counts the audit entries that say appID was deleted.
func deletedEntries(t *testing.T, st *store.Store, appID string) int {
	t.Helper()
	n := 0
	for _, ev := range auditRows(t, st) {
		if ev.Action == audit.ActionDeleted && ev.Resource.Kind == audit.KindApp && ev.Resource.ID == appID {
			n++
		}
	}
	return n
}

// A delete waits for the app's lock only up to its limit, then says the app is busy and has touched nothing.
func TestDeleteAppBusyPastTheLockWait(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	deployHealthy(t, e, whoami())
	e.svc.SetDeleteTimingForTests(150*time.Millisecond, time.Second, time.Second)

	state := e.svc.stateOf("whoami")
	state.mu.Lock()
	start := time.Now()
	err := e.svc.DeleteApp(ctx, "whoami")
	waited := time.Since(start)
	if !errors.Is(err, ErrAppBusy) {
		state.mu.Unlock()
		t.Fatalf("DeleteApp = %v, want ErrAppBusy", err)
	}
	if waited < 150*time.Millisecond {
		t.Errorf("gave up after %v, before the lock wait", waited)
	}
	if n := e.nomad.PurgeRequests("whoami"); n != 0 {
		t.Errorf("Nomad was asked to purge %d times by a delete that didn't get the lock", n)
	}
	if _, err := e.svc.GetApp(ctx, "whoami"); err != nil {
		t.Errorf("the app is gone: %v", err)
	}
	if n := deletedEntries(t, e.store, "whoami"); n != 0 {
		t.Errorf("a refused delete left %d entries", n)
	}

	state.mu.Unlock()
}

// A delete that starts while a deploy holds the app's lock waits it out: the lock is let go within the wait, as a
// deploy does when it ends, and the delete goes on and deletes the app.
func TestDeleteAppWaitsOutADeploy(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	deployHealthy(t, e, whoami())
	e.svc.SetDeleteTimingForTests(2*time.Second, time.Second, time.Second)

	state := e.svc.stateOf("whoami")
	state.mu.Lock()
	go func() {
		time.Sleep(300 * time.Millisecond)
		state.mu.Unlock()
	}()
	start := time.Now()
	if err := e.svc.DeleteApp(ctx, "whoami"); err != nil {
		t.Fatalf("DeleteApp behind a lock that was let go = %v", err)
	}
	if waited := time.Since(start); waited < 300*time.Millisecond {
		t.Errorf("the delete took %v, it didn't wait for the lock", waited)
	}
	if _, err := e.svc.GetApp(ctx, "whoami"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetApp after the delete = %v, want store.ErrNotFound", err)
	}
	if n := deletedEntries(t, e.store, "whoami"); n != 1 {
		t.Errorf("entries of the delete = %d, want 1", n)
	}
}

// Caravana stopping ends a delete that still waits for the lock, with ErrStopping (the servers' context is
// cancelled with it as its cause), and nothing was touched.
func TestDeleteAppStoppingWhileWaitingForTheLock(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	e := newEnv(t)
	deployHealthy(t, e, whoami())
	e.svc.SetDeleteTimingForTests(time.Minute, time.Second, time.Second)

	state := e.svc.stateOf("whoami")
	state.mu.Lock()
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel(ErrStopping)
	}()
	err := e.svc.DeleteApp(ctx, "whoami")
	state.mu.Unlock()
	if !errors.Is(err, ErrStopping) {
		t.Fatalf("DeleteApp = %v, want ErrStopping", err)
	}
	if n := e.nomad.PurgeRequests("whoami"); n != 0 {
		t.Errorf("Nomad was asked to purge %d times by a delete that never got the lock", n)
	}
	if _, err := e.svc.GetApp(context.Background(), "whoami"); err != nil {
		t.Errorf("the app is gone: %v", err)
	}
	if n := deletedEntries(t, e.store, "whoami"); n != 0 {
		t.Errorf("a delete that stopped left %d entries", n)
	}
}

// Caravana stopping under a delete's first read of the app (task 55c9) is ErrStopping, not the read's bare
// "context canceled", and not wrapped with context.Canceled (that would drop its Retry-After); nothing was touched.
// A caller that went away while Caravana runs keeps its own context.Canceled.
func TestDeleteAppStoppingAtItsFirstRead(t *testing.T) {
	e := newEnv(t)
	deployHealthy(t, e, whoami())

	stopped, stop := context.WithCancelCause(context.Background())
	e.svc.SetBeforeDeleteReadForTests(func() { stop(ErrStopping) })
	err := e.svc.DeleteApp(stopped, "whoami")
	if !errors.Is(err, ErrStopping) || errors.Is(err, context.Canceled) {
		t.Fatalf("DeleteApp = %v, want ErrStopping without context.Canceled", err)
	}
	if n := e.nomad.PurgeRequests("whoami"); n != 0 {
		t.Errorf("Nomad was asked to purge %d times by a delete that stopped at its first read", n)
	}
	if _, err := e.svc.GetApp(context.Background(), "whoami"); err != nil {
		t.Errorf("the app is gone: %v", err)
	}
	if n := deletedEntries(t, e.store, "whoami"); n != 0 {
		t.Errorf("a delete that stopped left %d entries", n)
	}

	gone, cancel := context.WithCancel(context.Background())
	e.svc.SetBeforeDeleteReadForTests(cancel)
	if err := e.svc.DeleteApp(gone, "whoami"); errors.Is(err, ErrStopping) || !errors.Is(err, context.Canceled) {
		t.Errorf("DeleteApp with the caller gone = %v, want context.Canceled", err)
	}
	if _, err := e.svc.GetApp(context.Background(), "whoami"); err != nil {
		t.Errorf("the app is gone after the caller left: %v", err)
	}
}

// lockAppWithin stops waiting when its context ends, and an app deleted meanwhile is not found.
func TestLockAppWithin(t *testing.T) {
	e := newEnv(t)
	deployHealthy(t, e, whoami())
	state := e.svc.stateOf("whoami")
	state.mu.Lock()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := e.svc.lockAppWithin(ctx, "whoami", time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("lockAppWithin with a context that ended = %v, want its error", err)
	}

	state.deleted = true
	state.mu.Unlock()
	if _, err := e.svc.lockAppWithin(context.Background(), "whoami", time.Second); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("lockAppWithin on a deleted app = %v, want store.ErrNotFound", err)
	}
	waitFor(t, "the lock to be free again", func() bool {
		if !state.mu.TryLock() {
			return false
		}
		state.mu.Unlock()
		return true
	})
}

// A Nomad that stalls on a delete step ends the delete at its budget, with the stalled-Nomad error, the app kept; a
// second delete, with Nomad answering, finishes it.
func TestDeleteAppStalledNomadEndsAtItsBudget(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	deployHealthy(t, e, whoami())
	e.svc.SetDeleteTimingForTests(200*time.Millisecond, 300*time.Millisecond, time.Second)

	e.nomad.HoldJobPurges(true)
	start := time.Now()
	err := e.svc.DeleteApp(ctx, "whoami")
	elapsed := time.Since(start)
	if err == nil || !NomadTimedOut(err.Error()) || !errors.Is(err, deploy.ErrNomadUnavailable) {
		t.Fatalf("DeleteApp = %v, want a Nomad that didn't answer in time", err)
	}
	// The margin is a loaded machine's: a delete without its budget would wait on the held purge for good.
	if elapsed < 300*time.Millisecond || elapsed > 200*time.Millisecond+300*time.Millisecond+5*time.Second {
		t.Errorf("the delete took %v, want about its budget (300ms)", elapsed)
	}
	if _, err := e.svc.GetApp(ctx, "whoami"); err != nil {
		t.Errorf("the app is gone: %v", err)
	}
	if n := deletedEntries(t, e.store, "whoami"); n != 0 {
		t.Errorf("a delete that didn't finish left %d entries", n)
	}

	e.nomad.HoldJobPurges(false)
	if err := e.svc.DeleteApp(ctx, "whoami"); err != nil {
		t.Fatalf("second DeleteApp = %v", err)
	}
	if _, err := e.svc.GetApp(ctx, "whoami"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetApp after the second delete = %v, want store.ErrNotFound", err)
	}
	if n := deletedEntries(t, e.store, "whoami"); n != 1 {
		t.Errorf("entries of the delete = %d, want 1", n)
	}
}

// A caller that goes away while Nomad is still on a step doesn't leave the app half deleted: the delete goes on
// when Nomad answers, and notes itself once.
func TestDeleteAppFinishesWhenTheCallerGoesAway(t *testing.T) {
	e := newEnv(t)
	deployHealthy(t, e, whoami())
	e.nomad.DelayJobPurges(300 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	arrivals := e.nomad.PurgeArrivals()
	go func() {
		for id := range arrivals {
			if id == "whoami" {
				cancel() // the page is left while Nomad holds the purge
				return
			}
		}
	}()
	if err := e.svc.DeleteApp(ctx, "whoami"); err != nil {
		t.Fatalf("DeleteApp = %v, want the delete to finish after the caller went away", err)
	}
	if ctx.Err() == nil {
		t.Fatal("the caller never went away: no purge of whoami reached Nomad")
	}
	if _, err := e.store.GetApp(context.Background(), "whoami"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetApp = %v, want the app gone", err)
	}
	if !e.nomad.Purged("whoami") {
		t.Error("the job wasn't purged")
	}
	if n := deletedEntries(t, e.store, "whoami"); n != 1 {
		t.Errorf("entries of the delete = %d, want 1", n)
	}
}

// A service with a volume stops with its stop timeout (30 s unless it sets one) after Traefik's 5 s, and Nomad
// refuses to delete the volume until then: the delete's time for that is the app's stop wait on top of the budget.
func TestDeleteAppWaitsForTheCopiesWithVolumesToStop(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := withData()
	a.Services[0].StopTimeout = 1 // a stop wait of 5 s + 1 s = 6 s
	deployHealthy(t, e, a)
	if got := deploy.VolumeStopWait(a); got != 6*time.Second {
		t.Fatalf("VolumeStopWait = %v, want 6s", got)
	}
	// The budget of the steps alone is shorter than the time the copy takes to let go of its volume.
	e.svc.SetDeleteTimingForTests(time.Second, 200*time.Millisecond, time.Second)
	e.nomad.ClaimHostVolume("whoami_data", "stopping-copy")
	time.AfterFunc(1500*time.Millisecond, func() { e.nomad.ClaimHostVolume("whoami_data") })

	if err := e.svc.DeleteApp(ctx, "whoami"); err != nil {
		t.Fatalf("DeleteApp = %v, want the delete to wait for the copy to stop", err)
	}
	if got := e.nomad.HostVolumes(); len(got) != 0 {
		t.Errorf("volumes after the delete = %v", got)
	}
	if _, err := e.svc.GetApp(ctx, "whoami"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetApp = %v, want store.ErrNotFound", err)
	}
}

// An app with no volume gets the plain budget, whatever its stop timeout: a stall ends near it.
func TestDeleteAppWithoutVolumesGetsThePlainBudget(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := whoami()
	a.Services[0].StopTimeout = 30
	deployHealthy(t, e, a)
	if got := deploy.VolumeStopWait(a); got != 0 {
		t.Fatalf("VolumeStopWait of an app without volumes = %v, want 0", got)
	}
	e.svc.SetDeleteTimingForTests(time.Second, 300*time.Millisecond, time.Second)
	e.nomad.HoldJobPurges(true)
	start := time.Now()
	err := e.svc.DeleteApp(ctx, "whoami")
	elapsed := time.Since(start)
	if err == nil || !NomadTimedOut(err.Error()) {
		t.Fatalf("DeleteApp = %v, want a Nomad that didn't answer in time", err)
	}
	// The margin is a loaded machine's, well short of the stop timeout's 35 s.
	if elapsed > 300*time.Millisecond+5*time.Second {
		t.Errorf("the delete took %v, want about its budget (300ms), not the stop timeout", elapsed)
	}
}

// DeleteAnswerWithin covers the longest delete: the lock wait, the budget, the longest stop wait of any app, the
// steps that only log, and the store.
func TestDeleteAnswerWithin(t *testing.T) {
	e := newEnv(t)
	if DeleteLockWait != 35*time.Second {
		t.Errorf("DeleteLockWait = %v, want 35s: a deploy's budget, its look and its note, and 2s", DeleteLockWait)
	}
	if got, want := e.svc.DeleteAnswerWithin(), 35*time.Second+15*time.Second+35*time.Second+5*time.Second+5*time.Second; got != want {
		t.Errorf("DeleteAnswerWithin = %v, want %v", got, want)
	}
}

// A delete the app's lock refuses must not stop the app's build: a build doesn't hold the lock, so the refusal has
// to come before anything is touched. A delete that gets the lock cancels it.
func TestDeleteAppBusyLeavesTheBuildRunning(t *testing.T) {
	ctx := context.Background()
	l := newBuildLab(t, func(deploytest.PlayedBuild) deploytest.BuildPlay {
		p := succeedingBuild()
		p.Hold = true
		return p
	})
	rec := l.deploy(t, builtApp())
	buildJob := "shop_build-" + rec.Build.ID
	// The build is running (its record moves from queued to running a moment after its job is registered),
	// so the records can only change from here if the delete cancels it.
	var before store.BuildRecord
	waitFor(t, "the build to run", func() bool {
		b, err := l.store.GetBuildOfDeployment(ctx, rec.Deployment.ID)
		before = b
		return err == nil && b.Status == store.BuildRunning && len(l.nomad.JobIDs("shop_build-")) == 1
	})
	depBefore, err := l.store.GetDeployment(ctx, rec.Deployment.ID)
	if err != nil {
		t.Fatal(err)
	}

	l.svc.SetDeleteTimingForTests(100*time.Millisecond, time.Second, time.Second)
	unlock := l.svc.HoldAppLockForTests("shop")
	err = l.svc.DeleteApp(ctx, "shop")
	unlock()
	if !errors.Is(err, ErrAppBusy) {
		t.Fatalf("DeleteApp = %v, want ErrAppBusy", err)
	}
	time.Sleep(50 * time.Millisecond) // a build cancelled by mistake is purged and recorded soon after
	if l.nomad.Purged(buildJob) {
		t.Error("a refused delete purged the build's job")
	}
	after, _ := l.store.GetBuildOfDeployment(ctx, rec.Deployment.ID)
	depAfter, _ := l.store.GetDeployment(ctx, rec.Deployment.ID)
	if after.Status != before.Status || after.Status == store.BuildCancelled || depAfter.Status != depBefore.Status || depAfter.Error != depBefore.Error {
		t.Errorf("records changed: build %s → %s, deployment %s → %s (%q)", before.Status, after.Status, depBefore.Status, depAfter.Status, depAfter.Error)
	}

	l.svc.SetDeleteTimingForTests(5*time.Second, time.Second, time.Second)
	if err := l.svc.DeleteApp(ctx, "shop"); err != nil {
		t.Fatalf("DeleteApp with the lock free = %v", err)
	}
	waitFor(t, "the build's job to be purged", func() bool { return l.nomad.Purged(buildJob) })
	if _, err := l.svc.GetApp(ctx, "shop"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetApp = %v, want store.ErrNotFound", err)
	}
}
