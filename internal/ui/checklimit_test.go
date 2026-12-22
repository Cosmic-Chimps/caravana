package ui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// A destination's Test and a restore that looks for its backup, which run a check job and wait for it (cd8x).

const (
	testDestination = "/settings/backups/test"
	restorePlaced   = "/apps/duo/backups/web-1700000000/restore"
)

var confirmWeb = url.Values{"confirm": {"web"}}

// checkCall is the limit of each call around a check job: what a stalled one is waited for.
const checkCall = time.Second

// checkEnv is duo with a backup in main and a copy in offsite, so that its restore has to look for it, and a
// check job that answers output; with no output it never ends. wait is the job's own limit.
func checkEnv(t *testing.T, wait time.Duration, output string) *consoleEnv {
	t.Helper()
	e := backupsEnvWith(t, true, func(s *service.Service, _ *deploytest.Nomad) { s.SetCheckTimingForTests(wait, checkCall) })
	addDest(t, e, "offsite", "offsite-bkt", placesSentinel, "prefix", "caravana")
	e.saveBackupAt(t, "web-1700000000", time.Now().Add(-time.Hour), false,
		store.BackupCopy{Destination: "offsite", Status: store.CopySucceeded, Object: "offsite-bkt/web.dump"})
	if output != "" {
		e.Nomad.FinishOnRegisterPrefix("_backup-check-", true, "", func(*api.Job) (string, string) { return output, "" })
	}
	e.Svc.SetNomadReadLimitForTests(stallLimit)
	t.Cleanup(e.Nomad.ReleaseWrites)
	t.Cleanup(e.Nomad.ReleaseReads)
	return e
}

// rowError is the error a destination's row draws.
var rowError = regexp.MustCompile(`(?s)<p class="cv-conn-note" role="alert"><span class="cv-mark[^>]*></span>(.*?)</p>`)

// wantRowError is wantSentence for a sentence drawn on the destination's row.
func wantRowError(t *testing.T, resp *http.Response, body, want string) {
	t.Helper()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502:\n%s", resp.StatusCode, text(body))
	}
	m := rowError.FindStringSubmatch(body)
	got := ""
	if m != nil {
		got = strings.TrimSpace(text(m[1]))
	}
	switch {
	case strings.HasSuffix(want, ": ") && strings.HasPrefix(got, want):
		wantNoWrappers(t, got)
	case got != want:
		t.Errorf("the row says %q, want %q", got, want)
	}
}

func TestADestinationTestWithNoOutcome(t *testing.T) {
	const (
		stalled     = "Nomad didn't answer in time, so the test has no outcome. Test it again in a moment."
		unreachable = "Nomad can't be reached right now, so the test has no outcome. Test it again in a moment."
		answered    = "Nomad answered with an error, so the test has no outcome: "
		unfinished  = "The check didn't end within 90 s, so the test has no outcome. Test it again in a moment."
		passed      = "listed, wrote and removed a test object tested"
	)
	for _, c := range []struct {
		name  string
		fault func(e *consoleEnv)
		want  string
	}{
		{"the register isn't answered", func(e *consoleEnv) { e.Nomad.StallWrites("/v1/jobs") }, stalled},
		{"the destination's key isn't read", func(e *consoleEnv) { e.Nomad.StallReads("/v1/var/") }, stalled},
		{"failed dial", func(e *consoleEnv) { e.Nomad.Close() }, unreachable},
		{"403", func(e *consoleEnv) { e.Nomad.FailVariables(http.StatusForbidden) }, answered},
		{"500", func(e *consoleEnv) { e.Nomad.FailVariables(http.StatusInternalServerError) }, answered},
		{"the job doesn't end", func(*consoleEnv) {}, unfinished},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := checkEnv(t, 500*time.Millisecond, "")
			last := store.DestinationTest{OK: true, Message: "listed, wrote and removed a test object", TestedAt: time.Now().UTC()}
			if err := e.Store.SaveBackupDestinationTest(t.Context(), "offsite", last); err != nil {
				t.Fatal(err)
			}
			c.fault(e)
			resp, body := e.postBounded(t, testDestination, url.Values{"name": {"offsite"}})
			wantRowError(t, resp, body, c.want)
			if strings.Contains(body, placesSentinel) {
				t.Error("the page holds the destination's secret key")
			}
			// What the last test that had an outcome said stays.
			if !strings.Contains(text(body), passed) {
				t.Errorf("the row lost its last outcome:\n%s", text(body))
			}
		})
	}
}

func TestARestoreThatCannotLookForItsBackup(t *testing.T) {
	for _, c := range []struct {
		name, output string
		fault        func(e *consoleEnv)
		want         string
	}{
		{"the register isn't answered", "", func(e *consoleEnv) { e.Nomad.StallWrites("/v1/jobs") }, nothingRestored},
		{"the job doesn't end", "", func(*consoleEnv) {},
			"Caravana couldn't find the backup within 90 s, so nothing was restored. Choose a place under Restore from, or try again."},
		{"one place can't be reached", "caravana-check: unreachable 1\ncaravana-check: missing 2\n", func(*consoleEnv) {},
			"The backup isn't in offsite any more, and main couldn't be reached, so nothing was restored. Try again in a moment."},
		{"no place can be reached", "caravana-check: unreachable 1\ncaravana-check: unreachable 2\n", func(*consoleEnv) {},
			"None of the backup's places could be reached (main and offsite), so nothing was restored. Try again in a moment."},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := checkEnv(t, 500*time.Millisecond, c.output)
			c.fault(e)
			resp, body := e.postBounded(t, restorePlaced, confirmWeb)
			wantBackupAlert(t, resp, body, http.StatusBadGateway, c.want)
			if strings.Contains(body, placesSentinel) {
				t.Error("the page holds the destination's secret key")
			}
			if list, err := e.Store.ListRestores(t.Context(), "duo", 0); err != nil || len(list) != 0 {
				t.Errorf("restores = %+v, %v; want none", list, err)
			}
		})
	}
}

// The check takes longer than the server's write timeout, and the answers still come: the handlers move their
// write deadline.
func TestCheckAnswersOutlastTheServersWriteTimeout(t *testing.T) {
	e := checkEnv(t, 10*time.Second, "")
	var verdict atomic.Value
	verdict.Store("caravana-check: unreachable 1\ncaravana-check: unreachable 2\n")
	e.Nomad.FinishOnRegisterPrefix("_backup-check-", true, "", func(*api.Job) (string, string) { return verdict.Load().(string), "" })
	e.Nomad.DelayReads(700*time.Millisecond, "/v1/job/_backup-check-")
	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL

	resp, body := e.postBounded(t, restorePlaced, confirmWeb)
	wantBackupAlert(t, resp, body, http.StatusBadGateway,
		"None of the backup's places could be reached (main and offsite), so nothing was restored. Try again in a moment.")
	verdict.Store("caravana-check: found 1\n")
	if resp, body = e.postBounded(t, restorePlaced, confirmWeb); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("restore = %d, want 303:\n%s", resp.StatusCode, text(body))
	}
	verdict.Store("caravana-check: ok\n")
	resp, body = e.postBounded(t, testDestination, url.Values{"name": {"offsite"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(text(body), "Tested now: listed, wrote and removed a test object.") {
		t.Errorf("test = %d:\n%s", resp.StatusCode, text(body))
	}
	e.Nomad.FailVariables(http.StatusInternalServerError)
	resp, body = e.postBounded(t, testDestination, url.Values{"name": {"offsite"}})
	wantRowError(t, resp, body, "Nomad answered with an error, so the test has no outcome: ")
}
