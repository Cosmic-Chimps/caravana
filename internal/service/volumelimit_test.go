package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Deleting a leftover volume against a Nomad that stalls (cd8x).

// volumeDeletes is where Nomad takes the delete of a host volume.
const volumeDeletes = "/v1/volume/host/"

// deleteVolume deletes the volume of orphanEnv, typed right.
func deleteVolume(ctx context.Context, e *clusterEnv, backUpFirst bool) (store.VolumeDeletion, error) {
	return e.svc.DeleteOrphanVolume(ctx, "shop_cache", "shop_cache", backUpFirst, app.TriggerConsole)
}

func newestDeletion(t *testing.T, e *clusterEnv) store.VolumeDeletion {
	t.Helper()
	d, err := e.store.NewestVolumeDeletion(context.Background(), "shop_cache")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// deletionEntry is the feed's line about the volume's deletion.
func deletionEntry(t *testing.T, e *clusterEnv) ActivityEntry {
	t.Helper()
	entries, err := e.svc.Activity(context.Background(), ActivityQuery{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range entries {
		if strings.HasPrefix(en.ID, store.ActivityDeletion) {
			return en
		}
	}
	t.Fatal("the deletion isn't in the feed")
	return ActivityEntry{}
}

// stalledDelete is a delete Nomad takes and doesn't answer.
func stalledDelete(t *testing.T) *clusterEnv {
	t.Helper()
	e := orphanEnv(t)
	e.nomad.StallAppliedWrites(volumeDeletes)
	t.Cleanup(e.nomad.ReleaseWrites)
	e.svc.budget = stallLimit
	_, err := deleteVolume(limited(), e, false)
	wantTimedOut(t, err)
	if !errors.Is(err, ErrVolumeMayBeGone) {
		t.Fatalf("error = %v, want ErrVolumeMayBeGone", err)
	}
	e.nomad.ReleaseWrites()
	return e
}

func TestAStalledDeleteIsFinishedByDeletingAgain(t *testing.T) {
	e := stalledDelete(t)
	if d := newestDeletion(t, e); d.Status != store.DeletionFailed || !NomadTimedOut(d.Error) {
		t.Fatalf("record = %+v", d)
	}
	en := deletionEntry(t, e)
	if en.Status != ActivityWarning || en.Sentence !=
		"Deleting the volume shop_cache of shop didn't finish: Nomad didn't answer in time, and its data may already be gone." {
		t.Errorf("the feed = %s %q", en.Status, en.Sentence)
	}

	first := newestDeletion(t, e)
	d, err := deleteVolume(limited(), e, false)
	if err != nil {
		t.Fatalf("the second delete: %v", err)
	}
	if d.ID != first.ID || d.Status != store.DeletionDone || d.Error != "" {
		t.Errorf("record = %+v, want the first one, done", d)
	}
	// Once settled, the volume is just not there.
	if _, err := deleteVolume(limited(), e, false); !errors.Is(err, ErrVolumeNotFound) {
		t.Errorf("a third delete = %v, want ErrVolumeNotFound", err)
	}
}

// A connection that broke after the delete left is the same to the owner as a stall: the volume may be gone.
func TestADeleteWhoseConnectionBreaksIsFinishedByDeletingAgain(t *testing.T) {
	e := orphanEnv(t)
	e.nomad.BreakAppliedWrites(volumeDeletes)
	t.Cleanup(e.nomad.ReleaseWrites)
	if _, err := deleteVolume(limited(), e, false); !errors.Is(err, ErrVolumeMayBeGone) {
		t.Fatalf("error = %v, want ErrVolumeMayBeGone", err)
	}
	e.nomad.ReleaseWrites()
	en := deletionEntry(t, e)
	if en.Status != ActivityWarning || en.Sentence !=
		"Deleting the volume shop_cache of shop didn't finish: Nomad didn't answer in time, and its data may already be gone." {
		t.Errorf("the feed = %s %q", en.Status, en.Sentence)
	}
	if d, err := deleteVolume(limited(), e, false); err != nil || d.Status != store.DeletionDone {
		t.Errorf("the second delete = %+v, %v; want the first one done", d, err)
	}
}

func TestASecondDeleteThatWasToBackUpFindsNothingLeft(t *testing.T) {
	e := stalledDelete(t)
	_, err := deleteVolume(limited(), e, true)
	if !errors.Is(err, ErrNothingLeftToBackUp) || !errors.Is(err, ErrVolumeNotFound) {
		t.Errorf("error = %v, want ErrNothingLeftToBackUp", err)
	}
	if d := newestDeletion(t, e); d.Status != store.DeletionDone {
		t.Errorf("record = %+v, want it settled done", d)
	}
}

// A delete that failed for another reason leaves a gone volume what it was: not found.
func TestAGoneVolumeAfterARefusedDeleteIsNotFound(t *testing.T) {
	e := orphanEnv(t)
	e.nomad.FailVolumeDeletes(500)
	if _, err := deleteVolume(limited(), e, false); !errors.Is(err, ErrDeleteUnfinished) {
		t.Fatalf("error = %v, want ErrDeleteUnfinished", err)
	}
	e.nomad.FailVolumeDeletes(0)
	if _, err := deleteVolume(limited(), e, false); err != nil {
		t.Fatal(err)
	}
	if _, err := deleteVolume(limited(), e, false); !errors.Is(err, ErrVolumeNotFound) {
		t.Errorf("error = %v, want ErrVolumeNotFound", err)
	}
}

// The delete is not cut by the page being closed: it goes on, and the record says how it ended.
func TestAClosedPageDoesNotCutAVolumeDelete(t *testing.T) {
	e := orphanEnv(t)
	writes := e.nomad.StallWrites(volumeDeletes)
	t.Cleanup(e.nomad.ReleaseWrites)
	req, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := deleteVolume(req, e, false)
		done <- err
	}()
	select {
	case <-writes:
	case err := <-done:
		t.Fatalf("ended before its delete: %v", err)
	}
	cancel()
	e.nomad.ReleaseWrites()
	if err := <-done; err != nil {
		t.Fatalf("DeleteOrphanVolume: %v", err)
	}
	if d := newestDeletion(t, e); d.Status != store.DeletionDone {
		t.Errorf("record = %+v", d)
	}
}

func TestAnArchivedVolumeWhoseDeleteStalls(t *testing.T) {
	const jobID = "shop_cache_archive"
	e := orphanEnv(t)
	setDestination(t, e.env)
	e.svc.volumeDeleteLimit = stallLimit
	e.nomad.FinishOnRegister(jobID, true, "", archiveEnds("812345"))
	e.nomad.StallAppliedWrites(volumeDeletes)
	t.Cleanup(e.nomad.ReleaseWrites)
	d, err := deleteVolume(context.Background(), e, true)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the deletion to settle", func() bool {
		d, err = e.svc.GetVolumeDeletion(context.Background(), "shop_cache", d.ID)
		return err == nil && d.Status == store.DeletionFailed
	})
	if !NomadTimedOut(d.Error) {
		t.Errorf("the stored error = %q, want its cause kept", d.Error)
	}
	en := deletionEntry(t, e)
	want := "Deleting the volume shop_cache of shop didn't finish: Nomad didn't answer in time, and its data may already be gone. " +
		"It was archived to " + d.ArchiveObject + "."
	if en.Status != ActivityWarning || en.Sentence != want {
		t.Errorf("the feed = %s %q", en.Status, en.Sentence)
	}
	start := time.Now()
	if _, err := deleteVolume(limited(), e, true); err != nil {
		t.Errorf("deleting again = %v, want the earlier one finished", err)
	}
	wantWithin(t, start, 5*time.Second)
}

// The stored text is cut at 300 bytes: its cause stands before the archive's object, so a long one can't cut it.
func TestTheStoredCauseSurvivesALongObjectName(t *testing.T) {
	stored := truncateBytes(deletionUnfinished+"nomad unavailable: delete volume "+
		"8f14e45f-ceea-467a-9575-1c4e7a0c1234: Nomad at https://nomad.internal.example.com:4646 didn't answer in time; the archive was made at "+
		strings.Repeat("a-long-object-name/", 20), 300)
	if !NomadTimedOut(stored) {
		t.Errorf("NomadTimedOut(%q) = false", stored)
	}
}
