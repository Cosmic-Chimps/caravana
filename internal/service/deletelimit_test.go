package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/deploy"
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
	e.svc.SetDeleteTimingForTests(150*time.Millisecond, time.Second)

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

	// A lock that is let go within the wait lets the delete through.
	go func() {
		time.Sleep(50 * time.Millisecond)
		state.mu.Unlock()
	}()
	e.svc.SetDeleteTimingForTests(5*time.Second, time.Second)
	if err := e.svc.DeleteApp(ctx, "whoami"); err != nil {
		t.Fatalf("DeleteApp after the lock was freed = %v", err)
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
	e.svc.SetDeleteTimingForTests(200*time.Millisecond, 300*time.Millisecond)

	e.nomad.HoldJobPurges(true)
	start := time.Now()
	err := e.svc.DeleteApp(ctx, "whoami")
	elapsed := time.Since(start)
	if err == nil || !NomadTimedOut(err.Error()) || !errors.Is(err, deploy.ErrNomadUnavailable) {
		t.Fatalf("DeleteApp = %v, want a Nomad that didn't answer in time", err)
	}
	if elapsed < 300*time.Millisecond || elapsed > 200*time.Millisecond+300*time.Millisecond+time.Second {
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
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel() // the page is left while Nomad holds the purge
	}()
	if err := e.svc.DeleteApp(ctx, "whoami"); err != nil {
		t.Fatalf("DeleteApp = %v, want the delete to finish after the caller went away", err)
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
