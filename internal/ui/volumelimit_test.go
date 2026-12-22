package ui

import (
	"net/http"
	"net/url"
	"testing"
)

// Deleting a leftover volume against a Nomad that fails (cd8x). The sentences are the designer's, word for word.

const leftover = "/ops/servers/fsn-1/volumes/shop_uploads/delete"

// faultedVolume is the console with the leftover volume, and Nomad failing as fault says.
func faultedVolume(t *testing.T, fault func(e *consoleEnv)) *consoleEnv {
	t.Helper()
	e, _ := spaceCluster(t)
	e.Svc.SetNomadReadLimitForTests(stallLimit)
	e.Svc.SetBudgetForTests(stallLimit)
	fault(e)
	t.Cleanup(e.Nomad.ReleaseWrites)
	t.Cleanup(e.Nomad.ReleaseReads)
	return e
}

func typedRight() url.Values { return url.Values{"confirm": {"shop_uploads"}} }

func TestDeletingAVolumeSaysWhatNomadDidNotDo(t *testing.T) {
	const unfinished = "Nomad didn't answer in time, so the delete didn't finish. The volume's data may already be gone. Delete it again to finish."
	for _, c := range []struct {
		name  string
		fault func(e *consoleEnv)
		want  string
	}{
		{"a stalled read", func(e *consoleEnv) { e.Nomad.StallReads("/v1/volume") },
			"Nomad didn't answer in time, so nothing was deleted. Try again in a moment."},
		{"failed dial", func(e *consoleEnv) { e.Nomad.Close() },
			"Nomad can't be reached right now, so nothing was deleted. Try again in a moment."},
		{"403 at the reads", func(e *consoleEnv) { e.Nomad.FailVolumes(http.StatusForbidden) },
			"Nomad answered with an error, so nothing was deleted: "},
		{"500 at the reads", func(e *consoleEnv) { e.Nomad.FailVolumes(http.StatusInternalServerError) },
			"Nomad answered with an error, so nothing was deleted: "},
		{"403 at the delete", func(e *consoleEnv) { e.Nomad.FailVolumeDeletes(http.StatusForbidden) },
			"Nomad answered with an error, so the delete didn't finish: "},
		{"500 at the delete", func(e *consoleEnv) { e.Nomad.FailVolumeDeletes(http.StatusInternalServerError) },
			"Nomad answered with an error, so the delete didn't finish: "},
		{"a stalled delete", func(e *consoleEnv) { e.Nomad.StallWrites("/v1/volume/host/") }, unfinished},
		{"a broken delete", func(e *consoleEnv) { e.Nomad.BreakWrites("/v1/volume/host/") }, unfinished},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := faultedVolume(t, c.fault)
			resp, body := e.postBounded(t, leftover, typedRight())
			wantSentence(t, resp, body, c.want)
		})
	}
}

func TestTheVolumePageSaysItCannotTellWhetherTheVolumeIsThere(t *testing.T) {
	e := faultedVolume(t, func(e *consoleEnv) { e.Nomad.FailVolumes(http.StatusInternalServerError) })
	resp, body := e.getBounded(t, leftover)
	wantAlert(t, resp, body, http.StatusBadGateway,
		"Nomad couldn't be read, so caravana can't tell whether the volume is still there. Try again in a moment.")
}

func TestDeletingAgainAfterAStalledDelete(t *testing.T) {
	stall := func(e *consoleEnv) { e.Nomad.StallAppliedWrites("/v1/volume/host/") }
	t.Run("it was deleted", func(t *testing.T) {
		e := faultedVolume(t, stall)
		e.postBounded(t, leftover, typedRight())
		e.Nomad.ReleaseWrites()
		resp, body := e.postBounded(t, leftover, typedRight())
		if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/ops/servers/fsn-1?deleted=shop_uploads#space" {
			t.Fatalf("POST = %d to %q:\n%s", resp.StatusCode, location(t, resp), text(body))
		}
	})
	t.Run("its connection broke, and it was deleted", func(t *testing.T) {
		e := faultedVolume(t, func(e *consoleEnv) { e.Nomad.BreakAppliedWrites("/v1/volume/host/") })
		e.postBounded(t, leftover, typedRight())
		e.Nomad.ReleaseWrites()
		resp, body := e.postBounded(t, leftover, typedRight())
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("POST = %d:\n%s", resp.StatusCode, text(body))
		}
	})
	t.Run("nothing left to back up", func(t *testing.T) {
		e := faultedVolume(t, stall)
		e.postBounded(t, leftover, typedRight())
		e.Nomad.ReleaseWrites()
		form := typedRight()
		form.Set("backUp", "1")
		resp, body := e.postBounded(t, leftover, form)
		wantAlert(t, resp, body, http.StatusNotFound, "The earlier delete finished, so there was nothing left to back up.")
	})
}
