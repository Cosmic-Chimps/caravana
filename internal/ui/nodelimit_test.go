package ui

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/service"
)

// The actions that change a server's node, against a Nomad that stalls, can't be reached, loses the
// connection or answers with an error (cd8x). The sentences are the designer's, word for word.

// nomadFault is one way a call to Nomad fails. write breaks only what changes something (the node's writes);
// the others fail every call.
type nomadFault struct {
	name  string
	apply func(e *consoleEnv, writes string)
}

var (
	stallsWrite = nomadFault{"stall", func(e *consoleEnv, writes string) { e.Nomad.StallWrites(writes) }}
	breaksWrite = nomadFault{"broken connection", func(e *consoleEnv, writes string) { e.Nomad.BreakWrites(writes) }}
	noDial      = nomadFault{"failed dial", func(e *consoleEnv, _ string) { e.Nomad.Close() }}
	refuses403  = nomadFault{"403", func(e *consoleEnv, _ string) { e.Nomad.FailNodeWrites(http.StatusForbidden) }}
	fails500    = nomadFault{"500", func(e *consoleEnv, _ string) { e.Nomad.FailNodeWrites(http.StatusInternalServerError) }}
)

// faultedServer is a console with a second server, fsn-1, whose node's writes (prefix writes) fail as f says.
func faultedServer(t *testing.T, f nomadFault, writes string) *consoleEnv {
	t.Helper()
	e := serversEnv(t)
	e.readyServer(t, "fsn-1")
	e.Svc.SetNomadReadLimitForTests(stallLimit)
	f.apply(e, writes)
	t.Cleanup(e.Nomad.ReleaseWrites)
	t.Cleanup(e.Nomad.ReleaseReads)
	return e
}

// wantSentence is wantAlert at 502, and for a sentence that ends with its cause, that the cause holds none of
// caravana's wrappers.
func wantSentence(t *testing.T, resp *http.Response, body, want string) {
	t.Helper()
	got := wantAlert(t, resp, body, http.StatusBadGateway, want)
	if strings.HasSuffix(want, ": ") {
		wantNoWrappers(t, got)
	}
}

const keepsTrying = "Nomad hasn't taken them yet."

func TestServerLabelsWhenNomadDoesNotTakeThem(t *testing.T) {
	for _, f := range []nomadFault{stallsWrite, breaksWrite, noDial} {
		t.Run(f.name, func(t *testing.T) {
			e := faultedServer(t, f, "/v1/client/metadata")
			resp, body := e.postBounded(t, "/ops/servers/fsn-1/labels", url.Values{"labels": {"ssd=true"}})
			if resp.StatusCode != http.StatusSeeOther {
				t.Fatalf("status = %d, want 303:\n%s", resp.StatusCode, text(body))
			}
			_, page := e.getBounded(t, "/ops/servers/fsn-1")
			if !strings.Contains(text(page), keepsTrying) {
				t.Errorf("the server page lacks the note:\n%s", text(page))
			}
		})
	}
	for _, f := range []nomadFault{refuses403, fails500} {
		t.Run(f.name, func(t *testing.T) {
			e := faultedServer(t, f, "/v1/client/metadata")
			resp, body := e.postBounded(t, "/ops/servers/fsn-1/labels", url.Values{"labels": {"ssd=true"}})
			wantNoWrappers(t, wantAlert(t, resp, body, http.StatusBadGateway,
				"Saved, but Nomad answered with an error, so the server may not have the labels yet: "))
			if strings.Contains(text(body), keepsTrying) {
				t.Errorf("the page says both that Nomad refused and that caravana keeps trying:\n%s", text(body))
			}
		})
	}
}

func TestMoveWorkOffSaysWhatNomadDidNotDo(t *testing.T) {
	form := url.Values{"deadline": {strconv.Itoa(moveDeadlineDefault)}}
	const none = "Nomad didn't answer in time, so no work was moved. Try again in a moment."
	for _, c := range []struct {
		fault nomadFault
		want  string
	}{
		{stallsWrite, none},
		{breaksWrite, none},
		{noDial, "Nomad can't be reached right now, so no work was moved. Try again in a moment."},
		{refuses403, "Nomad answered with an error, so no work was moved: "},
		{fails500, "Nomad answered with an error, so no work was moved: "},
	} {
		t.Run(c.fault.name, func(t *testing.T) {
			e := faultedServer(t, c.fault, "/v1/node/")
			resp, body := e.postBounded(t, "/ops/servers/fsn-1/move", form)
			wantSentence(t, resp, body, c.want)
		})
	}

	t.Run("the look can't tell", func(t *testing.T) {
		e := serversEnv(t)
		e.readyServer(t, "fsn-1")
		e.Svc.SetNomadReadLimitForTests(stallLimit)
		writes := e.Nomad.StallAppliedWrites("/v1/node/")
		t.Cleanup(e.Nomad.ReleaseWrites)
		t.Cleanup(e.Nomad.ReleaseReads)
		go func() {
			<-writes // the write is held until the request's time runs out: the look comes after
			e.Nomad.StallReads("/v1/node/")
		}()
		resp, body := e.postBounded(t, "/ops/servers/fsn-1/move", form)
		wantAlert(t, resp, body, http.StatusBadGateway, "Nomad didn't answer in time, so no work was moved, but fsn-1 "+
			"may have stopped taking new work. Try again, or accept work again on its page.")
	})
}

func TestTheMoveConfirmationSaysWhatItCannotTell(t *testing.T) {
	const cantTell = "so caravana can't tell what would move"
	for _, c := range []struct {
		name  string
		fault func(e *consoleEnv)
		want  string
	}{
		{"stall", func(e *consoleEnv) { e.Nomad.StallReads() },
			"Nomad didn't answer in time, " + cantTell + ". Try again in a moment."},
		{"failed dial", func(e *consoleEnv) { e.Nomad.Close() },
			"Nomad can't be reached right now, " + cantTell + ". Try again in a moment."},
		{"403", func(e *consoleEnv) { e.Nomad.FailNodeReads(http.StatusForbidden) },
			"Nomad answered with an error, " + cantTell + ": "},
		{"500", func(e *consoleEnv) { e.Nomad.FailNodeReads(http.StatusInternalServerError) },
			"Nomad answered with an error, " + cantTell + ": "},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := serversEnv(t)
			e.readyServer(t, "fsn-1")
			e.Svc.SetNomadReadLimitForTests(stallLimit)
			c.fault(e)
			t.Cleanup(e.Nomad.ReleaseReads)
			resp, body := e.getBounded(t, "/ops/servers/fsn-1/move")
			wantSentence(t, resp, body, c.want)
			// The redraw after a deadline the select can't have sent says the same.
			resp, body = e.postBounded(t, "/ops/servers/fsn-1/move", url.Values{"deadline": {"7"}})
			wantAlert(t, resp, body, http.StatusBadGateway, c.want)
		})
	}
}

func TestAcceptWorkWhileTheMoveStops(t *testing.T) {
	got := acceptSentence(service.ErrServerMoving, "fsn-1").String()
	if want := "The move is still stopping, so fsn-1 may still not take new work. Try again in a moment."; got != want {
		t.Errorf("sentence = %q, want %q", got, want)
	}
}

func TestAcceptWorkSaysWhatNomadDidNotDo(t *testing.T) {
	const still = "fsn-1 may still not take new work"
	const slow = "Nomad didn't answer in time, so " + still + ". Try again in a moment."
	for _, c := range []struct {
		fault nomadFault
		want  string
	}{
		{stallsWrite, slow},
		{breaksWrite, slow},
		{noDial, "Nomad can't be reached right now, so " + still + ". Try again in a moment."},
		{refuses403, "Nomad answered with an error, so " + still + ": "},
		{fails500, "Nomad answered with an error, so " + still + ": "},
	} {
		t.Run(c.fault.name, func(t *testing.T) {
			e := faultedServer(t, c.fault, "/v1/node/")
			resp, body := e.postBounded(t, "/ops/servers/fsn-1/accept", url.Values{})
			wantSentence(t, resp, body, c.want)
		})
	}
}
