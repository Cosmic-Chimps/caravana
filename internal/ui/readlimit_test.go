package ui

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The console's live reads of Nomad have a limit (task 75bk): a Nomad that doesn't answer leaves no page
// loading. These tests stall every read of a fake Nomad, give the console a short limit, and look at what
// each page says. The fake holds a request until its caller gives up, so a page that ignored the limit would
// hang: each answer is waited for with a generous bound, and the limit is what ends it.

const stallLimit = 200 * time.Millisecond

// stallNomad makes every GET of the fake Nomad wait and gives the console a short read limit. The reads are
// let go when the test ends, so the sampler's calls and the server's close don't wait on them.
func (e *consoleEnv) stallNomad(t *testing.T) <-chan string {
	t.Helper()
	e.Svc.SetNomadReadLimitForTests(stallLimit)
	arrived := e.Nomad.StallReads()
	t.Cleanup(e.Nomad.ReleaseReads)
	return arrived
}

// getBounded is e.get with a bound on the wait, so a page that never answers fails the test and doesn't hang it.
func (e *consoleEnv) getBounded(t *testing.T, path string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(e.Cookie)
	client := &http.Client{Timeout: 60 * time.Second, CheckRedirect: noRedirects.CheckRedirect}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v (a page that waits for a stalled Nomad never answers)", path, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(raw)
}

// A stalled Nomad: each page answers within the limit and says "Nomad didn't answer in time, so …" in the
// place of its "can't be reached right now, so …", with the status that sibling has.
func TestStalledNomadPagesSayItDidNotAnswerInTime(t *testing.T) {
	copiesFirst := "/apps/whoami/copies/" + actCopy1
	tests := []struct {
		name   string
		env    func(*testing.T) *consoleEnv
		path   string
		status int
		want   []string // in the page's text
		not    []string // in the page's text
		rawNot []string // in the page's markup
	}{
		{
			name: "L2 the copies region, in the page", env: runningEnv, path: "/apps/whoami", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time, so copies can't be shown."},
			not:  []string{"can't be reached", "No copies are running."},
		},
		{
			name: "L2 the copies region, as a part", env: runningEnv, path: "/parts/apps/whoami/copies", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time, so copies can't be shown."},
			not:  []string{"can't be reached", "No copies are running."},
		},
		{
			name: "L4 and L5 the app summary, without Nomad's text under it", env: runningEnv, path: "/apps/whoami", status: http.StatusOK,
			want:   []string{"Nomad didn't answer in time, so caravana can't say what's running. Last deployed "},
			not:    []string{"can't say what's running. Never deployed", "can't be reached right now, so caravana"},
			rawNot: []string{"cv-detail"},
		},
		{
			name: "L3 the home card", env: func(t *testing.T) *consoleEnv { return rolloutEnv(t, nil) }, path: "/apps", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time, so the copies aren't shown."},
			not:  []string{"Nomad can't be reached right now, so the copies aren't shown."},
		},
		{
			name: "L6 the Apps line and L7 the needs-you notice", env: runningEnv, path: "/apps", status: http.StatusOK,
			want: []string{
				"Nomad didn't answer in time; showing what caravana last recorded.",
				"Copies couldn't be checked: Nomad didn't answer in time.",
			},
			not: []string{"Nomad can't be reached"},
		},
		{
			name: "L8 the rollout's progress on the Deployments tab", env: func(t *testing.T) *consoleEnv { return rolloutEnv(t, nil) },
			path: "/apps/whoami/deployments", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time, so the rollout's progress isn't shown."},
			not:  []string{"Nomad can't be reached right now, so the rollout"},
		},
		{
			name: "L9 Files: a folder", env: filesEnv, path: filesURL(actCopy1, "web/local"), status: http.StatusBadGateway,
			want: []string{"Nomad didn't answer in time.", "The files come from Nomad. Try again in a moment.", "copy " + shortID(actCopy1)},
			not:  []string{"Nomad can't be reached.", "read-fs"},
		},
		{
			name: "L9 Files: the root", env: filesEnv, path: filesURL(actCopy1, ""), status: http.StatusBadGateway,
			want: []string{"Nomad didn't answer in time.", "The files come from Nomad. Try again in a moment."},
		},
		{
			name: "L9 Files: a text view", env: filesEnv, path: filesURL(actCopy1, "web/local/caravana-files/0"), status: http.StatusBadGateway,
			want: []string{"Nomad didn't answer in time.", "The files come from Nomad. Try again in a moment."},
		},
		{
			name: "L10 the terminal page", env: actionsEnv, path: copiesFirst + "/terminal", status: http.StatusBadGateway,
			want: []string{"Nomad didn't answer in time.", "The terminal needs to know the app's copies. Try again in a moment."},
			not:  []string{"Nomad can't be reached."},
		},
		{
			name: "L11 the Logs region", env: func(t *testing.T) *consoleEnv { return logsPageEnv(t).consoleEnv }, path: "/logs", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time, so logs can't be read."},
			not:  []string{"can't be reached right now, so logs"},
		},
		{
			name: "L11 the Logs region as a part", env: func(t *testing.T) *consoleEnv { return logsPageEnv(t).consoleEnv }, path: "/parts/logs", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time, so logs can't be read."},
		},
		{
			name: "L11 the lines around one", env: func(t *testing.T) *consoleEnv { return logsPageEnv(t).consoleEnv },
			path: "/logs?copy=aaaa1111&at=aaaa1111.stdout.0.0", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time, so logs can't be read."},
		},
		{
			name: "L12 the Requests region", env: func(t *testing.T) *consoleEnv { return requestsPageEnv(t).consoleEnv }, path: "/requests", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time, so requests can't be read."},
			not:  []string{"can't be reached right now, so requests"},
		},
		{
			name: "L13 the Operator overview", env: srvEnv, path: "/ops", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time, so the server's state isn't shown."},
			not:  []string{"Nomad can't be reached right now, so the server's state"},
		},
		{
			name: "L14 the Operator server page", env: srvEnv, path: "/ops/servers/lab", status: http.StatusOK,
			want: []string{"Nomad didn't answer in time. The numbers and facts here are the last ones Caravana read."},
			not:  []string{"Nomad can't be reached right now. The numbers"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := tc.env(t)
			arrived := e.stallNomad(t)
			resp, body := e.getBounded(t, tc.path)
			if resp.StatusCode != tc.status {
				t.Errorf("GET %s = %d, want %d:\n%s", tc.path, resp.StatusCode, tc.status, text(body))
			}
			got := text(body)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("GET %s lacks %q:\n%s", tc.path, w, got)
				}
			}
			for _, w := range tc.not {
				if strings.Contains(got, w) {
					t.Errorf("GET %s has %q:\n%s", tc.path, w, got)
				}
			}
			for _, w := range tc.rawNot {
				if strings.Contains(body, w) {
					t.Errorf("GET %s has %q in its markup", tc.path, w)
				}
			}
			select {
			case <-arrived: // Nomad was asked, and didn't answer
			default:
				t.Error("the page never asked Nomad")
			}
		})
	}
}

// The pages that read a Nomad variable or list its volumes behind their data (a channel's token, the scanner's
// server) answer within the limit too, with the words they already have for a read that failed: the channel
// is listed without its token mark, the scanner without its server. They have no "didn't answer in time"
// words of their own (L16).
func TestStalledNomadVariableAndVolumeReadsEndAtTheLimit(t *testing.T) {
	t.Run("the Notifications settings with an ntfy channel", func(t *testing.T) {
		e := newConsoleEnv(t)
		rcv := newNotifyReceiver(t)
		in := serviceInput("ntfy", "phone", rcv.URL+"/topic")
		in.Token = "tk_sentinel"
		if _, err := e.Svc.CreateNotificationChannel(context.Background(), in); err != nil {
			t.Fatal(err)
		}
		arrived := e.stallNomad(t)
		for _, path := range []string{"/settings/notifications", "/settings"} {
			resp, body := e.getBounded(t, path)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("GET %s = %d, want 200:\n%s", path, resp.StatusCode, text(body))
			}
			if got := text(body); strings.Contains(got, "tk_sentinel") || strings.Contains(got, service.NomadTimedOutWords) {
				t.Errorf("GET %s:\n%s", path, got)
			}
		}
		select {
		case p := <-arrived:
			if !strings.HasPrefix(p, "/v1/var/") {
				t.Errorf("the page's first read of Nomad was %s, want its variable", p)
			}
		default:
			t.Error("the settings never read the channel's secret from Nomad")
		}
		resp, body := e.getBounded(t, "/settings/notifications")
		if got := text(body); resp.StatusCode != http.StatusOK || !strings.Contains(got, "phone") {
			t.Errorf("the channel isn't listed while Nomad stalls (%d):\n%s", resp.StatusCode, got)
		}
	})
	t.Run("Operator Security with the scanner installed", func(t *testing.T) {
		e := newConsoleEnv(t)
		e.setAddon(t, store.AddonInstalled, "")
		arrived := e.stallNomad(t)
		resp, body := e.getBounded(t, "/ops/security")
		got := text(body)
		if resp.StatusCode != http.StatusOK || strings.Contains(got, service.NomadTimedOutWords) {
			t.Errorf("GET /ops/security = %d:\n%s", resp.StatusCode, got)
		}
		select {
		case p := <-arrived:
			if !strings.HasPrefix(p, "/v1/volumes") {
				t.Errorf("the page's first read of Nomad was %s, want its volumes", p)
			}
		default:
			t.Error("the page never asked Nomad where the scanner's volume is")
		}
	})
}

// A Nomad that can't be reached keeps the old words, and the detail under the summary that only that case has.
func TestUnreachableNomadKeepsItsWords(t *testing.T) {
	e := runningEnv(t)
	e.Nomad.Down()
	resp, body := e.get(t, "/apps/whoami")
	got := text(body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /apps/whoami = %d", resp.StatusCode)
	}
	for _, want := range []string{
		"Nomad can't be reached right now, so copies can't be shown.",
		"Nomad can't be reached right now, so caravana can't say what's running.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the page lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, service.NomadTimedOutWords) {
		t.Errorf("an unreachable Nomad is called a stall:\n%s", got)
	}
	if !strings.Contains(body, "cv-detail") {
		t.Error("the unreachable case lost Nomad's own text under the summary")
	}
}

// The sampler says Nomad was unreadable and the live read stalled: the cause isn't known to be a stall, so the
// unreachable words stand (the Operator pages).
func TestOperatorPagesKeepUnreachableWordsWhenTheSamplerSawNomadDown(t *testing.T) {
	e := srvEnv(t)
	e.Nomad.Down()
	waitForSampler(t, "the sampler to find Nomad unreachable", func() bool {
		h, err := e.Svc.Host(context.Background(), "")
		return err == nil && nomadUnread(h)
	})
	e.Svc.SetNomadReadLimitForTests(stallLimit)
	e.Nomad.StallReads()
	t.Cleanup(e.Nomad.ReleaseReads)
	e.Nomad.Up()

	_, body := e.getBounded(t, "/ops")
	got := text(body)
	// The page's other regions read Nomad live and did stall; only the Server section has the sampler to ask.
	if !strings.Contains(got, "Nomad can't be reached right now, so the server's state isn't shown.") || strings.Contains(got, "didn't answer in time, so the server's state") {
		t.Errorf("/ops:\n%s", got)
	}
	_, body = e.getBounded(t, "/ops/servers/lab")
	got = text(body)
	if !strings.Contains(got, "Nomad can't be reached right now. The numbers and facts here are the last ones Caravana read.") || strings.Contains(got, "didn't answer in time. The numbers") {
		t.Errorf("/ops/servers/lab:\n%s", got)
	}
}

// waitForSampler polls cond until it holds. It waits for a background pass (the sampler's) to reach a state,
// which has no event to wait on.
func waitForSampler(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The needs-you notice says "didn't answer in time" only when the reads behind it all did; one unreachable read
// gives the unreachable words (service.Attention.CopiesTimedOut).
func TestCopiesUnknownWords(t *testing.T) {
	for _, tc := range []struct {
		timedOut bool
		want     string
	}{
		{true, "Copies couldn't be checked: Nomad didn't answer in time."},
		{false, "Copies couldn't be checked: Nomad can't be reached."},
	} {
		if got := copiesUnknownWords(tc.timedOut); got != tc.want {
			t.Errorf("copiesUnknownWords(%v) = %q, want %q", tc.timedOut, got, tc.want)
		}
	}
}

// A busy Logs reader makes a page wait for its turn, which is not Nomad's time: held past the limit, the page is
// neither "didn't answer in time" nor an error, and reads normally when its turn comes (L18).
func TestLogsWaitForATurnIsNotNomadsStall(t *testing.T) {
	e := logsPageEnv(t)
	e.Svc.SetNomadReadLimitForTests(stallLimit)
	release := e.Svc.HoldLogTurnsForTests()
	type answer struct {
		resp *http.Response
		body string
	}
	answered := make(chan answer, 1)
	go func() {
		// Not e.get: it fails the test from a goroutine. This one reports to the test's own.
		req, _ := http.NewRequest(http.MethodGet, e.URL+"/logs", nil)
		req.AddCookie(e.Cookie)
		resp, err := noRedirects.Do(req)
		if err != nil {
			answered <- answer{}
			return
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		answered <- answer{resp, string(raw)}
	}()
	select {
	case <-answered:
		t.Fatal("the page answered while every turn at the log readers was held")
	case <-time.After(5 * stallLimit): // past the limit: the wait must not have ended
	}
	release()
	a := <-answered
	if a.resp == nil {
		t.Fatal("the page's request failed")
	}
	got := text(a.body)
	if a.resp.StatusCode != http.StatusOK || strings.Contains(got, service.NomadTimedOutWords) || !strings.Contains(got, "listening on :8080") {
		t.Errorf("GET /logs after a long wait for its turn = %d:\n%s", a.resp.StatusCode, got)
	}
}

// A read that is long by design isn't cut by the limit: a Files download and a Logs download go on past it.
func TestLongReadsOutliveTheLimit(t *testing.T) {
	t.Run("a Files download", func(t *testing.T) {
		e := filesEnv(t)
		e.Svc.SetNomadReadLimitForTests(stallLimit)
		// Every read of the file's chunks waits twice the limit: a read on the limit's clock would be cut.
		e.Nomad.DelayReads(2*stallLimit, "/v1/client/fs/readat/")
		resp, body := e.getBounded(t, "/apps/whoami/copies/"+actCopy1+"/files/download?path=web%2Flocal%2Fdump.bin")
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "PK") {
			t.Errorf("a download that takes longer than the limit = %d: %.200q", resp.StatusCode, body)
		}
	})
	t.Run("a Logs download", func(t *testing.T) {
		e := logsPageEnv(t)
		e.Svc.SetNomadReadLimitForTests(stallLimit)
		// Every read of a log file's lines waits twice the limit, as above.
		e.Nomad.DelayReads(2*stallLimit, "/v1/client/fs/readat/")
		resp, body := e.getBounded(t, "/logs/download?levels=error%2Cwarn%2Cinfo%2Cdebug")
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "connection refused to db") || strings.Contains(text(body), service.NomadTimedOutWords) {
			t.Errorf("a logs download that takes longer than the limit = %d: %.300q", resp.StatusCode, body)
		}
	})
}
