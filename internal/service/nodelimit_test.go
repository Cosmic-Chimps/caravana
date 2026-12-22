package service

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/store"
)

// The actions that change a server's node, against a Nomad that stalls (cd8x).

// metaPath is where Nomad takes a node's metadata.
const metaPath = "/v1/client/metadata"

func TestSetServerLabelsWhenNomadStalls(t *testing.T) {
	want := map[string]string{"ssd": "true"}
	for name, setup := range map[string]func(e *clusterEnv){
		"the write stalls": func(e *clusterEnv) {
			e.nomad.StallWrites(metaPath)
			t.Cleanup(e.nomad.ReleaseWrites)
		},
		"the write lands and isn't answered": func(e *clusterEnv) {
			e.nomad.StallAppliedWrites(metaPath)
			t.Cleanup(e.nomad.ReleaseWrites)
		},
		"Nomad is down":            func(e *clusterEnv) { e.nomad.Close() },
		"the connection is broken": func(e *clusterEnv) { e.nomad.Down() },
	} {
		t.Run(name, func(t *testing.T) {
			e := newClusterEnv(t)
			e.addReadyServer(t, "two")
			setup(e)
			start := time.Now()
			v, err := e.svc.SetServerLabels(limited(), "two", want)
			if err != nil {
				t.Fatalf("SetServerLabels: %v, want the labels pending", err)
			}
			wantWithin(t, start, 10*time.Second)
			if v.LabelsApplied && name != "the write lands and isn't answered" {
				t.Error("LabelsApplied is true")
			}
			if row, err := e.store.ServerByName(context.Background(), "two"); err != nil || row.Labels["ssd"] != "true" {
				t.Errorf("stored labels = %v, %v", row.Labels, err)
			}
		})
	}
}

// The reconcile holds labelMu while it asks Nomad: a save doesn't wait for it past labelLockWait, and the
// labels are written once the lock is free.
func TestSetServerLabelsDoesNotWaitForABusyReconcile(t *testing.T) {
	e := newClusterEnv(t)
	e.addReadyServer(t, "two")
	e.svc.labelMu.Lock()
	start := time.Now()
	v, err := e.svc.SetServerLabels(limited(), "two", map[string]string{"ssd": "true"})
	if err != nil || v.LabelsApplied {
		t.Errorf("SetServerLabels = applied %v, %v; want pending", v.LabelsApplied, err)
	}
	wantWithin(t, start, labelLockWait+5*time.Second)
	e.svc.labelMu.Unlock()
	waitFor(t, "the reconcile to write the labels", func() bool {
		return e.nomad.NodeMeta("node-2")["caravana.label.ssd"] == "true"
	})
}

// Two saves that meet at the lock both write what the row holds by then, so the later one wins.
func TestSetServerLabelsEndsWithTheLaterSave(t *testing.T) {
	e := newClusterEnv(t)
	e.addReadyServer(t, "two")
	stored := func(value string) func() bool {
		return func() bool {
			row, err := e.store.ServerByName(context.Background(), "two")
			return err == nil && row.Labels["disk"] == value
		}
	}
	e.svc.labelMu.Lock()
	done := make(chan error, 2)
	for _, value := range []string{"first", "second"} {
		go func() {
			_, err := e.svc.SetServerLabels(context.Background(), "two", map[string]string{"disk": value})
			done <- err
		}()
		waitFor(t, "the labels "+value+" to be stored", stored(value))
	}
	e.svc.labelMu.Unlock()
	for range 2 {
		if err := <-done; err != nil {
			t.Fatalf("SetServerLabels: %v", err)
		}
	}
	waitFor(t, "the node to have the later label", func() bool {
		return e.nomad.NodeMeta("node-2")["caravana.label.disk"] == "second"
	})
}

// eligibilityPath is where Nomad takes whether a node is given new work.
const eligibilityPath = "/v1/node/node-2/eligibility"

// eligible says whether Nomad gives the second server's node new work.
func eligible(t *testing.T, e *moveEnv) bool {
	t.Helper()
	yes, err := e.svc.deployer.NodeEligible(context.Background(), "node-2")
	if err != nil {
		t.Fatalf("NodeEligible: %v", err)
	}
	return yes
}

func moveCount(t *testing.T, e *moveEnv) int {
	t.Helper()
	open, err := e.store.OpenServerMoves(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return len(open)
}

// D4: a move whose eligibility write Nomad didn't answer is settled by a look at the node.
func TestMoveWorkOffWhenTheEligibilityWriteIsNotAnswered(t *testing.T) {
	setup := func(t *testing.T) *moveEnv {
		e := newMoveEnv(t)
		e.saveApp(t, "blog", nil, map[string][]string{"web": {"2"}})
		t.Cleanup(e.nomad.ReleaseWrites)
		t.Cleanup(e.nomad.ReleaseReads)
		return e
	}

	t.Run("it landed, so the move goes on", func(t *testing.T) {
		e := setup(t)
		e.nomad.StallAppliedWrites(eligibilityPath)
		start := time.Now()
		v, err := e.svc.MoveWorkOff(limited(), "two", time.Minute)
		if err != nil {
			t.Fatalf("MoveWorkOff: %v", err)
		}
		wantWithin(t, start, 10*time.Second)
		if v.Move == nil {
			t.Fatal("no move is recorded")
		}
		e.waitMove(t, store.MoveDone)
	})

	t.Run("it didn't land, so nothing moves", func(t *testing.T) {
		e := setup(t)
		e.nomad.StallWrites(eligibilityPath)
		_, err := e.svc.MoveWorkOff(limited(), "two", time.Minute)
		wantTimedOut(t, err)
		if errors.Is(err, ErrMayNotAcceptWork) {
			t.Errorf("error = %v, want the look to have answered", err)
		}
		if moveCount(t, e) != 0 || !eligible(t, e) {
			t.Error("a move was recorded, or the server takes no work")
		}
	})

	t.Run("the look gets no answer either", func(t *testing.T) {
		e := setup(t)
		writes := e.nomad.StallAppliedWrites(eligibilityPath)
		done := make(chan error, 1)
		go func() {
			_, err := e.svc.MoveWorkOff(limited(), "two", time.Minute)
			done <- err
		}()
		select {
		case <-writes:
		case err := <-done:
			t.Fatalf("ended before its write: %v", err)
		}
		e.nomad.StallReads("/v1/node/node-2")
		start := time.Now()
		err := <-done
		wantTimedOut(t, err)
		wantWithin(t, start, stallLimit+nodeLookTimeout+5*time.Second)
		if !errors.Is(err, ErrMayNotAcceptWork) || !strings.Contains(err.Error(), "may have stopped taking new work") {
			t.Errorf("error = %v, want ErrMayNotAcceptWork", err)
		}
		if moveCount(t, e) != 0 {
			t.Error("a move was recorded")
		}
	})

	t.Run("a move that can't be recorded lets the server take work again", func(t *testing.T) {
		e := setup(t)
		db, err := sql.Open("sqlite", filepath.Join(e.dir, "caravana.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("CREATE TRIGGER no_moves BEFORE INSERT ON server_moves BEGIN SELECT RAISE(ABORT, 'no moves'); END"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.MoveWorkOff(limited(), "two", time.Minute); err == nil {
			t.Fatal("MoveWorkOff succeeded")
		}
		if !eligible(t, e) {
			t.Error("the server takes no work")
		}
	})
}

func TestAcceptWorkWhenItCannotFinish(t *testing.T) {
	t.Run("the write stalls", func(t *testing.T) {
		e := newMoveEnv(t)
		e.nomad.StallWrites(eligibilityPath)
		t.Cleanup(e.nomad.ReleaseWrites)
		_, err := e.svc.AcceptWork(limited(), "two")
		wantTimedOut(t, err)
	})

	t.Run("a cancelled move doesn't settle", func(t *testing.T) {
		e := newMoveEnv(t)
		e.svc.move.endWait = 20 * time.Millisecond
		now := e.svc.clock.Now()
		mv, err := e.store.InsertServerMove(context.Background(), store.ServerMove{ID: "mv_stuck", ServerIdx: e.two.Index,
			State: store.MoveMoving, StartedAt: now, DeadlineAt: now.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		e.svc.moveRunsMu.Lock()
		e.svc.moveRuns[mv.ID] = &moveRun{cancel: func() {}, done: make(chan struct{})}
		e.svc.moveRunsMu.Unlock()
		if _, err := e.svc.AcceptWork(limited(), "two"); !errors.Is(err, ErrServerMoving) {
			t.Errorf("AcceptWork = %v, want ErrServerMoving", err)
		}
		if len(e.nomad.EligibilityRequests()) != 0 {
			t.Error("Nomad was written")
		}
	})
}
