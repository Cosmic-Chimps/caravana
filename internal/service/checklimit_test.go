package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy"
)

// A check job's removal, which no answer waits for (cd8x).

// removedCheck waits until no check job and none of their variables is left.
func removedCheck(t *testing.T, e *env) {
	t.Helper()
	waitFor(t, "the check job and its variable to be removed", func() bool {
		if len(e.nomad.JobIDs("_backup-check-")) != 0 {
			return false
		}
		for _, path := range e.nomad.VariablePaths() {
			if strings.HasPrefix(path, "nomad/jobs/_backup-check-") {
				return false
			}
		}
		return true
	})
}

func TestACheckIsRemovedAfterTheAnswer(t *testing.T) {
	newEnv := func(t *testing.T) *env {
		t.Helper()
		e := newEnv(t)
		setDestination(t, e)
		e.svc.SetKeepTryingForTests(stallLimit/2, 20*time.Millisecond, time.Minute)
		return e
	}

	t.Run("the answer doesn't wait for a removal Nomad doesn't answer", func(t *testing.T) {
		e := newEnv(t)
		locateHook(e, "caravana-check: ok\n")
		e.nomad.HoldJobPurges(true)
		start := time.Now()
		out, err := e.svc.TestBackupDestination(context.Background(), "main")
		if err != nil || !out.OK {
			t.Fatalf("test = %+v, %v", out, err)
		}
		wantWithin(t, start, backupAnswer)
		if len(e.nomad.JobIDs("_backup-check-")) != 1 {
			t.Error("the check job is gone though Nomad never answered its purge")
		}
		e.nomad.HoldJobPurges(false)
		removedCheck(t, e)
	})

	t.Run("after a cancelled request", func(t *testing.T) {
		e := newEnv(t)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := e.svc.TestBackupDestination(ctx, "main")
			done <- err
		}()
		waitFor(t, "the check job to be registered", func() bool { return len(e.nomad.JobIDs("_backup-check-")) == 1 })
		cancel()
		if err := <-done; err == nil {
			t.Error("test = nil, want the cancellation")
		}
		removedCheck(t, e)
	})

	t.Run("after a register Nomad took and didn't answer", func(t *testing.T) {
		e := newEnv(t)
		e.svc.deployer.Timing = deploy.Timing{CheckCall: stallLimit, PollGap: time.Millisecond}
		e.nomad.StallAppliedWrites("/v1/jobs")
		_, err := e.svc.TestBackupDestination(context.Background(), "main")
		wantTimedOut(t, err)
		e.nomad.ReleaseWrites()
		removedCheck(t, e)
	})

	t.Run("after a refused register", func(t *testing.T) {
		e := newEnv(t)
		e.nomad.RejectNext(500, "no room")
		if _, err := e.svc.TestBackupDestination(context.Background(), "main"); err == nil {
			t.Error("test = nil, want Nomad's refusal")
		}
		removedCheck(t, e)
	})
}
