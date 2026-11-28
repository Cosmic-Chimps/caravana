package cli

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

const logsJSON = `{"lines":[` +
	`{"copy":"0123456789abcdef","service":"web","stream":"stdout","text":"hello  world","time":"2026-11-02T10:00:00Z"},` +
	`{"copy":"0123456789abcdef","service":"web","stream":"stderr","text":"  oops [31m is text now"},` +
	`{"copy":"fedcba98","service":"web","stream":"stdout","text":"","time":"2026-11-02T10:00:02Z"}]}`

func TestLogs(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web/logs", 200, logsJSON)

	res := run(t, f, setup{}, "logs", "web")
	want := "2026-11-02T10:00:00Z 01234567 stdout hello  world\n" +
		"- 01234567 stderr   oops [31m is text now\n" +
		"2026-11-02T10:00:02Z fedcba98 stdout \n"
	if res.code != 0 || res.stdout != want {
		t.Errorf("logs = %d\n%q\nwant\n%q", res.code, res.stdout, want)
	}
	if got := f.Requests()[0].Query; got != "" {
		t.Errorf("a plain logs sent %q", got)
	}

	res = run(t, f, setup{}, "logs", "web", "--json")
	if res.stdout != logsJSON+"\n" {
		t.Errorf("--json = %q", res.stdout)
	}

	run(t, f, setup{}, "logs", "--lines", "50", "--copy", "abc-1", "web", "--stream", "stderr")
	reqs := f.Requests()
	if got := reqs[len(reqs)-1].Query; got != "copy=abc-1&lines=50&stream=stderr" {
		t.Errorf("query = %q", got)
	}
}

func TestLogsMistakes(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web/logs", 502, errorJSON("nomad_unavailable", "Nomad can't be read"))
	for _, args := range [][]string{
		{"logs", "web", "--lines", "0x"}, {"logs", "web", "--lines", "501"}, {"logs", "web", "--lines", "-3"},
		{"logs", "web", "--stream", "all"}, {"logs", "web", "--copy", "a b"}, {"logs"},
	} {
		if res := run(t, f, setup{}, args...); res.code != 2 {
			t.Errorf("%v = %d, want 2 (%s)", args, res.code, res.stderr)
		}
	}
	if res := run(t, f, setup{}, "logs", "web"); res.code != 1 || !strings.Contains(res.stderr, "nomad_unavailable") {
		t.Errorf("a refusal = %d %q", res.code, res.stderr)
	}
	if n := len(f.Requests()); n != 1 {
		t.Errorf("%d requests, want only the last, valid, command's", n)
	}
}

const sseStream = ": a comment, ignored\n" +
	"event: log\ndata: {\"copy\":\"0123456789abcdef\",\"service\":\"web\",\"stream\":\"stdout\",\"text\":\"one\",\"time\":\"2026-11-02T10:00:00Z\"}\n\n" +
	": 20 s later, idle\n\n" +
	"event: log\ndata: {\"copy\":\"0123456789abcdef\",\"service\":\"web\",\"stream\":\"stderr\",\"text\":\"two\"}\n\n" +
	"event: ended\n\n" +
	"event: log\ndata: {\"copy\":\"x\",\"service\":\"web\",\"stream\":\"stdout\",\"text\":\"after the end\"}\n\n"

func sseHandler(stream string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, stream)
	}
}

func TestLogsFollow(t *testing.T) {
	f := apitest.NewFake(t)
	f.On("GET /v1/apps/web/logs", sseHandler(sseStream))

	res := run(t, f, setup{}, "logs", "web", "--follow", "--lines", "10")
	want := "2026-11-02T10:00:00Z 01234567 stdout one\n- 01234567 stderr two\n"
	if res.code != 0 || res.stdout != want {
		t.Errorf("follow = %d %q, want %q", res.code, res.stdout, want)
	}
	req := f.Requests()[0]
	if req.Query != "follow=true&lines=10" || req.Header.Get("Accept") != "text/event-stream" {
		t.Errorf("follow request: query %q accept %q", req.Query, req.Header.Get("Accept"))
	}

	// --json --follow is one JSON object per line, as the API sent each.
	res = run(t, f, setup{}, "logs", "web", "--follow", "--json")
	lines := strings.Split(strings.TrimSpace(res.stdout), "\n")
	if res.code != 0 || len(lines) != 2 || !strings.HasPrefix(lines[0], `{"copy":"0123456789abcdef"`) || !strings.Contains(lines[1], `"text":"two"`) {
		t.Errorf("--follow --json = %d %q", res.code, res.stdout)
	}
}

// A stream that just closes, with no ended event, is the end of a follow too.
func TestLogsFollowEndsWithTheStream(t *testing.T) {
	f := apitest.NewFake(t)
	f.On("GET /v1/apps/web/logs", sseHandler("event: log\ndata: {\"copy\":\"c\",\"service\":\"web\",\"stream\":\"stdout\",\"text\":\"last\"}"))
	res := run(t, f, setup{}, "logs", "web", "--follow")
	if res.code != 0 || res.stdout != "- c stdout last\n" {
		t.Errorf("follow = %d %q", res.code, res.stdout)
	}
}

// Ctrl-C ends a follow with 0.
func TestLogsFollowCtrlC(t *testing.T) {
	f := apitest.NewFake(t)
	f.On("GET /v1/apps/web/logs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: log\ndata: {\"copy\":\"c\",\"service\":\"web\",\"stream\":\"stdout\",\"text\":\"first\"}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	res := run(t, f, setup{ctx: ctx}, "logs", "web", "--follow")
	if res.code != 0 || res.stdout != "- c stdout first\n" || res.stderr != "" {
		t.Errorf("Ctrl-C = %d %q %q", res.code, res.stdout, res.stderr)
	}
}

func TestLogsFollowRefused(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web/logs", 404, errorJSON("not_found", "no app web"))
	res := run(t, f, setup{}, "logs", "web", "--follow")
	if res.code != 1 || !strings.Contains(res.stderr, "not_found") {
		t.Errorf("follow refused = %d %q", res.code, res.stderr)
	}
}

func TestReadEvents(t *testing.T) {
	type ev struct{ event, data string }
	var got []ev
	err := readEvents(strings.NewReader("event: a\ndata: 1\ndata: 2\n\n:c\n\nevent:b\ndata:x\n\ndata: tail"), func(e, d string) bool {
		got = append(got, ev{e, d})
		return false
	})
	want := []ev{{"a", "1\n2"}, {"b", "x"}, {"", "tail"}}
	if err != nil || len(got) != len(want) {
		t.Fatalf("got %v, %v", got, err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %v, want %v", i, got[i], want[i])
		}
	}
}
