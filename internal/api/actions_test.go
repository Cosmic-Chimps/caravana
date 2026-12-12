package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/service"
)

const (
	cmdSentinel    = "s3cret-sentinel-0205"
	cmdArgSentinel = "s3cret-arg-0205"
)

// deployedWithCopies deploys whoami, waits until it is healthy and gives it two
// running copies, c1 and c2.
func deployedWithCopies(t *testing.T) *testEnv {
	t.Helper()
	e := newTestEnv(t, "")
	d := deployOK(t, e, "whoami", whoamiBody)
	waitHealthy(t, e, "whoami", d.ID)
	e.Nomad.SetCopies("whoami",
		api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "running", JobVersion: 0},
		api.AllocationListStub{ID: "c2", TaskGroup: "web", ClientStatus: "running", JobVersion: 0})
	e.Nomad.SetRestartStop(0)
	return e
}

// US1: runCommand answers with the command's output and exit code, says it
// must not be cached, and the output is in no later answer or log line.
func TestRunCommand(t *testing.T) {
	e := deployedWithCopies(t)
	doc := loadContract(t)
	e.Nomad.OnCommand(func(r deploytest.ExecRequest) deploytest.ExecReply {
		switch r.Command[0] {
		case "nope":
			return deploytest.ExecReply{Fail: "exec: nope: not found"}
		case "big":
			return deploytest.ExecReply{Stdout: strings.Repeat("x", 70<<10)}
		}
		return deploytest.ExecReply{Stdout: cmdSentinel + "\n", Stderr: "warn\n", ExitCode: 3}
	})
	run := func(copyID, body string) (int, http.Header, []byte) {
		return call(t, http.MethodPost, e.URL+"/v1/apps/whoami/copies/"+copyID+"/run", "application/json", body)
	}

	t.Run("output, exit code, no-store", func(t *testing.T) {
		status, header, raw := run("c1", `{"command": ["echo", "--password=`+cmdArgSentinel+`"]}`)
		if status != http.StatusOK {
			t.Fatalf("run = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "CommandResult")
		if cc := header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}
		got := decodeAs[struct {
			ExitCode *int   `json:"exitCode"`
			Stdout   string `json:"stdout"`
			Stderr   string `json:"stderr"`
		}](t, raw)
		if got.ExitCode == nil || *got.ExitCode != 3 || got.Stdout != cmdSentinel+"\n" || got.Stderr != "warn\n" {
			t.Errorf("answer = %s", raw)
		}
	})

	t.Run("a long output is cut and says so", func(t *testing.T) {
		_, _, raw := run("c2", `{"command": ["big"]}`)
		checkSchema(t, doc, raw, "CommandResult")
		got := decodeAs[struct {
			Stdout          string `json:"stdout"`
			StdoutTruncated bool   `json:"stdoutTruncated"`
		}](t, raw)
		if len(got.Stdout) != 64<<10 || !got.StdoutTruncated {
			t.Errorf("stdout = %d bytes, truncated %v; want 65536, true", len(got.Stdout), got.StdoutTruncated)
		}
	})

	// An image with no shell answers the wrapper's sh with exit 127 and Docker's own text, so the command is
	// run bare, and Nomad can't start that.
	t.Run("a program the image doesn't have is a 200 saying so", func(t *testing.T) {
		e.Nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := deploytest.UnwrapCommand(req); ok {
				return deploytest.ExecReply{Stdout: "OCI runtime exec failed: \"sh\": executable file not found\n", ExitCode: 127}
			}
			return deploytest.ExecReply{Fail: "exec: nope: not found"}
		})
		status, _, raw := run("c1", `{"command": ["nope"]}`)
		checkSchema(t, doc, raw, "CommandResult")
		got := decodeAs[struct {
			ExitCode      *int   `json:"exitCode"`
			Stderr        string `json:"stderr"`
			FailedToStart bool   `json:"failedToStart"`
		}](t, raw)
		if status != http.StatusOK || !got.FailedToStart || got.ExitCode != nil || !strings.Contains(got.Stderr, "not found") {
			t.Errorf("answer = %d %s", status, raw)
		}
	})

	// An exec Nomad ends with an error may have started the wrapper (lab, 2026-12-07): with nothing marked the
	// answer is unconfirmed, not failedToStart, and none of Nomad's text is in it.
	t.Run("an exec Nomad drops, with nothing marked, is unconfirmed, not failedToStart", func(t *testing.T) {
		e.Nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Fail: "io: read/write on closed pipe"}
		})
		_, _, raw := run("c1", `{"command": ["nope"]}`)
		checkSchema(t, doc, raw, "CommandResult")
		got := decodeAs[struct {
			ExitCode      *int   `json:"exitCode"`
			Stderr        string `json:"stderr"`
			FailedToStart bool   `json:"failedToStart"`
			Unconfirmed   string `json:"unconfirmed"`
		}](t, raw)
		if got.FailedToStart || got.ExitCode != nil || got.Unconfirmed != "not_started" || got.Stderr != "" {
			t.Errorf("answer = %s", raw)
		}
	})

	// Task 4n6f: a wrapper Nomad started with its input never delivered, whose exec was answered early, is stopped; when the
	// stop finds nothing of it left the command never ran, and the answer says so, with no exit code and no unconfirmed.
	t.Run("a command Nomad never delivered, stopped, says neverRan", func(t *testing.T) {
		e.Nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if nomadjob.IsStopArgs(req.Command) {
				return deploytest.ExecReply{Stdout: fmt.Sprintf("caravana-stop %s %s 0\n", req.Command[5], req.Command[7])}
			}
			if _, try, ok := deploytest.UnwrapCommand(req); ok {
				e.Nomad.WriteAllocFile(req.Copy, req.Command[4], fmt.Sprintf("caravana-session %d 4321\n", try))
			}
			return deploytest.ExecReply{}
		})
		status, _, raw := run("c1", `{"command": ["sleep", "9"]}`)
		checkSchema(t, doc, raw, "CommandResult")
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		got := decodeAs[struct {
			NeverRan    bool   `json:"neverRan"`
			Stopped     bool   `json:"stopped"`
			TimedOut    bool   `json:"timedOut"`
			Unconfirmed string `json:"unconfirmed"`
		}](t, raw)
		if _, has := fields["exitCode"]; status != http.StatusOK || !got.NeverRan || !got.Stopped || got.TimedOut || got.Unconfirmed != "" || has ||
			!strings.Contains(string(raw), `"neverRan":true`) {
			t.Errorf("answer = %d %s", status, raw)
		}
	})

	t.Run("neverRan is false in an answer that isn't one", func(t *testing.T) {
		e.Nomad.OnExec(nil)
		e.Nomad.OnCommand(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{Stdout: "x\n"} })
		_, _, raw := run("c1", `{"command": ["true"]}`)
		if got := decodeAs[struct {
			NeverRan bool `json:"neverRan"`
		}](t, raw); got.NeverRan || !strings.Contains(string(raw), `"neverRan":false`) {
			t.Errorf("answer = %s", raw)
		}
	})

	// Nomad's early answer (exit 0, no output, before the command started) is never the command's end: the answer says
	// what Caravana knows (task jjg7).
	t.Run("an early answer followed to its exit code says the output is lost", func(t *testing.T) {
		e.Nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := deploytest.UnwrapCommand(req); ok {
				e.Nomad.WriteAllocFile(req.Copy, req.Command[4], "caravana-started 1\ncaravana-exit 1 3\n")
			}
			return deploytest.ExecReply{}
		})
		_, _, raw := run("c1", `{"command": ["sh", "-c", "exit 3"]}`)
		checkSchema(t, doc, raw, "CommandResult")
		got := decodeAs[struct {
			ExitCode    *int   `json:"exitCode"`
			OutputLost  bool   `json:"outputLost"`
			Unconfirmed string `json:"unconfirmed"`
			Stdout      string `json:"stdout"`
		}](t, raw)
		if got.ExitCode == nil || *got.ExitCode != 3 || !got.OutputLost || got.Unconfirmed != "" || got.Stdout != "" {
			t.Errorf("answer = %s", raw)
		}
	})

	// An image with no shell, exit 0 and nothing printed: a success whose note is in `note`, never in `reason`.
	t.Run("no shell: a success with its note in note, not in reason", func(t *testing.T) {
		e.Nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := deploytest.UnwrapCommand(req); ok {
				return deploytest.ExecReply{Stdout: "OCI runtime exec failed: \"sh\": executable file not found\n", ExitCode: 127}
			}
			return deploytest.ExecReply{}
		})
		_, _, raw := run("c1", `{"command": ["true"]}`)
		checkSchema(t, doc, raw, "CommandResult")
		if got := decodeAs[struct {
			ExitCode    *int   `json:"exitCode"`
			Unconfirmed string `json:"unconfirmed"`
		}](t, raw); got.ExitCode == nil || *got.ExitCode != 0 || got.Unconfirmed != "no_shell" {
			t.Fatalf("answer = %s", raw)
		}
		status, _, list := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/actions", "", "")
		var items []json.RawMessage
		if status != http.StatusOK || json.Unmarshal(list, &items) != nil || len(items) == 0 {
			t.Fatalf("actions = %d %s", status, list)
		}
		checkSchema(t, doc, items[0], "AppAction")
		got := decodeAs[map[string]any](t, items[0])
		if got["status"] != "succeeded" || got["note"] != service.NoShellNote {
			t.Errorf("action = %s; want succeeded with the note in note", items[0])
		}
		if _, ok := got["reason"]; ok {
			t.Errorf("action = %s; want no reason", items[0])
		}
		if _, ok := got["error"]; ok {
			t.Errorf("action = %s; want no error", items[0])
		}
	})

	t.Run("a result that can't be confirmed has no exit code and says why", func(t *testing.T) {
		e.Nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{} })
		_, _, raw := run("c1", `{"command": ["true"]}`)
		checkSchema(t, doc, raw, "CommandResult")
		got := decodeAs[struct {
			ExitCode    *int   `json:"exitCode"`
			OutputLost  bool   `json:"outputLost"`
			Unconfirmed string `json:"unconfirmed"`
		}](t, raw)
		if got.ExitCode != nil || got.OutputLost || got.Unconfirmed != "not_started" {
			t.Errorf("answer = %s", raw)
		}
		status, _, list := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/actions", "", "")
		acts := decodeAs[[]struct {
			Status   string `json:"status"`
			ExitCode *int   `json:"exitCode"`
			Error    string `json:"error"`
		}](t, list)
		if status != http.StatusOK || len(acts) == 0 || acts[0].Status != "failed" || acts[0].ExitCode != nil ||
			!strings.HasPrefix(acts[0].Error, "its result couldn't be confirmed: ") {
			t.Errorf("actions = %d %s; want the newest failed with the reason and no exit code", status, list)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		tests := []struct {
			name, copyID, contentType, body string
			status                          int
			code, field                     string
		}{
			{"no command", "c1", "application/json", `{"command": []}`, 400, "invalid_field", "command"},
			{"an empty program", "c1", "application/json", `{"command": [""]}`, 400, "invalid_field", "command"},
			{"too many items", "c1", "application/json", `{"command": [` + strings.TrimSuffix(strings.Repeat(`"x",`, 65), ",") + `]}`, 400, "invalid_field", "command"},
			{"a NUL byte", "c1", "application/json", `{"command": ["a\u0000b"]}`, 400, "invalid_field", "command"},
			{"another field", "c1", "application/json", `{"command": ["true"], "tty": true}`, 400, "unknown_field", "tty"},
			{"no body", "c1", "application/json", ``, 400, "bad_request", ""},
			{"not JSON", "c1", "text/plain", `true`, 415, "unsupported_media_type", ""},
			{"not the app's copy", "other", "application/json", `{"command": ["true"]}`, 404, "not_found", ""},
		}
		for _, tt := range tests {
			status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/copies/"+tt.copyID+"/run", tt.contentType, tt.body)
			got := decodeAs[errorBody](t, raw)
			if status != tt.status || got.Error.Code != tt.code || got.Error.Field != tt.field {
				t.Errorf("%s: %d %s, want %d %s field %q", tt.name, status, raw, tt.status, tt.code, tt.field)
			}
			checkSchema(t, doc, raw, "Error")
		}
		if status, _, _ := call(t, http.MethodPost, e.URL+"/v1/apps/ghost/copies/c1/run", "application/json", `{"command": ["true"]}`); status != http.StatusNotFound {
			t.Errorf("run in an unknown app = %d, want 404", status)
		}

		e.Nomad.SetCopies("whoami", api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "complete", JobVersion: 0})
		status, _, raw := run("c1", `{"command": ["true"]}`)
		if got := decodeAs[errorBody](t, raw); status != http.StatusConflict || got.Error.Code != "copy_not_running" {
			t.Errorf("run in an ended copy = %d %s, want 409 copy_not_running", status, raw)
		}
	})

	t.Run("the output and arguments are in no later answer and no log line", func(t *testing.T) {
		e.Nomad.SetCopies("whoami", api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "running", JobVersion: 0})
		e.Nomad.OnCommand(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: cmdSentinel, Stderr: cmdSentinel}
		})
		run("c1", `{"command": ["echo", "`+cmdArgSentinel+`"]}`)

		var seen []string
		for _, p := range []string{"/v1/apps/whoami/actions", "/v1/apps/whoami", "/v1/apps", "/v1/apps/whoami/copies",
			"/v1/apps/whoami/deployments", "/v1/attention", "/v1/deployments", "/v1/apps/whoami/volumes", "/v1/apps/whoami/backups"} {
			_, _, raw := call(t, http.MethodGet, e.URL+p, "", "")
			seen = append(seen, p+" "+string(raw))
		}
		seen = append(seen, "the log: "+e.Logs.String())
		for _, s := range seen {
			for _, sentinel := range []string{cmdSentinel, cmdArgSentinel} {
				if strings.Contains(s, sentinel) {
					head, _, _ := strings.Cut(s, " ")
					t.Errorf("%s holds %q", head, sentinel)
				}
			}
		}

		_, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/actions", "", "")
		acts := decodeAs[[]struct {
			Action   string `json:"action"`
			Program  string `json:"program"`
			Status   string `json:"status"`
			Trigger  string `json:"trigger"`
			ExitCode *int   `json:"exitCode"`
			CopyID   string `json:"copyId"`
		}](t, raw)
		if len(acts) == 0 || acts[0].Action != "run" || acts[0].Program != "echo" || acts[0].Trigger != "manual" ||
			acts[0].ExitCode == nil || *acts[0].ExitCode != 0 || acts[0].CopyID != "c1" {
			t.Errorf("newest action = %+v, want echo run in c1 through the API, exit 0", acts)
		}
	})
}

// listRaw is the body of a GET that must answer 200.
func listRaw(t *testing.T, url string) []byte {
	t.Helper()
	status, _, raw := call(t, http.MethodGet, url, "", "")
	if status != http.StatusOK {
		t.Fatalf("GET %s = %d %s", url, status, raw)
	}
	return raw
}

// US2: stop and start through the API.
func TestStopStartApp(t *testing.T) {
	e := deployedWithCopies(t)
	doc := loadContract(t)
	_, _, tokRaw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/webhook", "", "")
	token := decodeAs[struct {
		Token string `json:"token"`
	}](t, tokRaw).Token

	status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/stop", "", "")
	if status != http.StatusOK {
		t.Fatalf("stop = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "AppSummary")
	got := decodeAs[struct {
		StoppedAt *time.Time `json:"stoppedAt"`
		Status    struct {
			State string `json:"state"`
		} `json:"status"`
	}](t, raw)
	if got.Status.State != "stopped" || got.StoppedAt == nil {
		t.Errorf("stop answered %s, want state stopped with stoppedAt", raw)
	}
	if job := e.Nomad.Job("whoami"); job == nil || !*job.Stop {
		t.Errorf("Nomad's job after stop = %+v, want it stopped, not purged", job)
	}

	_, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami", "", "")
	checkSchema(t, doc, raw, "AppRecord")
	if rec := decodeAs[struct {
		StoppedAt *time.Time `json:"stoppedAt"`
	}](t, raw); rec.StoppedAt == nil {
		t.Errorf("getApp = %s, want stoppedAt", raw)
	}
	_, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps", "", "")
	checkSchema(t, doc, raw, "AppSummaryList")

	refused := func(what, method, path, body string, wantCode string) {
		t.Helper()
		ct := ""
		if body != "" {
			ct = "application/json"
		}
		status, header, raw := call(t, method, e.URL+path, ct, body)
		if got := decodeAs[errorBody](t, raw); status != http.StatusConflict || got.Error.Code != wantCode {
			t.Errorf("%s = %d %s, want 409 %s", what, status, raw, wantCode)
		}
		if loc := header.Get("Location"); loc != "" {
			t.Errorf("%s has Location %q: nothing was recorded", what, loc)
		}
		checkSchema(t, doc, raw, "Error")
	}
	regs := e.Nomad.Registrations()
	refused("deployApp", http.MethodPost, "/v1/apps/whoami/deployments", whoamiBody, "app_stopped")
	refused("redeploy as stored", http.MethodPost, "/v1/apps/whoami/deployments", "{}", "app_stopped")
	status, _, raw = hook(t, e.URL, "whoami", token, "", "", "")
	if got := decodeAs[errorBody](t, raw); status != http.StatusConflict || got.Error.Code != "app_stopped" {
		t.Errorf("webhook = %d %s, want 409 app_stopped", status, raw)
	}
	refused("stop again", http.MethodPost, "/v1/apps/whoami/stop", "", "app_stopped")
	refused("restart", http.MethodPost, "/v1/apps/whoami/restart", "", "app_stopped")
	if got := e.Nomad.Registrations(); got != regs {
		t.Errorf("registrations = %d, want %d: a refused deploy reached Nomad", got, regs)
	}
	deps := decodeAs[struct {
		Deployments []struct{ ID string } `json:"deployments"`
	}](t, listRaw(t, e.URL+"/v1/apps/whoami/deployments"))
	if len(deps.Deployments) != 1 {
		t.Errorf("deployments = %d, want the one: refusals record nothing", len(deps.Deployments))
	}

	status, _, raw = call(t, http.MethodPost, e.URL+"/v1/apps/whoami/start", "", "")
	if status != http.StatusOK {
		t.Fatalf("start = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "AppSummary")
	if sum := decodeAs[struct {
		StoppedAt *time.Time `json:"stoppedAt"`
	}](t, raw); sum.StoppedAt != nil {
		t.Errorf("start answered %s, want no stoppedAt", raw)
	}
	refused("start again", http.MethodPost, "/v1/apps/whoami/start", "", "app_not_stopped")

	_, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/actions", "", "")
	acts := decodeAs[[]struct {
		Action string `json:"action"`
		Status string `json:"status"`
	}](t, raw)
	if len(acts) != 2 || acts[0].Action != "start" || acts[1].Action != "stop" || acts[0].Status != "succeeded" {
		t.Errorf("actions = %s, want start, then stop", raw)
	}
	for _, item := range decodeAs[[]json.RawMessage](t, raw) {
		checkSchema(t, doc, item, "AppAction")
	}

	for _, path := range []string{"/v1/apps/ghost/stop", "/v1/apps/ghost/start", "/v1/apps/ghost/restart", "/v1/apps/ghost/actions"} {
		method := http.MethodPost
		if strings.HasSuffix(path, "actions") {
			method = http.MethodGet
		}
		if status, _, _ := call(t, method, e.URL+path, "", ""); status != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", method, path, status)
		}
	}
}

// US3: restart answers 202 with the action, which ends succeeded.
func TestRestartApp(t *testing.T) {
	e := deployedWithCopies(t)
	doc := loadContract(t)

	status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/restart", "", "")
	if status != http.StatusAccepted {
		t.Fatalf("restart = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "AppAction")
	act := decodeAs[struct {
		ID, Action, Status, Trigger string
	}](t, raw)
	if act.Action != "restart" || act.Status != "running" || act.Trigger != "manual" {
		t.Errorf("answer = %s", raw)
	}
	waitUntil(t, func() bool {
		_, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/actions", "", "")
		a := decodeAs[[]struct{ ID, Status string }](t, raw)
		return len(a) == 1 && a[0].ID == act.ID && a[0].Status == "succeeded"
	})
	if rs := e.Nomad.Restarts(); len(rs) != 2 {
		t.Errorf("restarts = %+v, want both copies", rs)
	}

	e.Nomad.SetCopies("whoami")
	status, _, raw = call(t, http.MethodPost, e.URL+"/v1/apps/whoami/restart", "", "")
	if got := decodeAs[errorBody](t, raw); status != http.StatusConflict || got.Error.Code != "no_running_copy" {
		t.Errorf("restart without copies = %d %s, want 409 no_running_copy", status, raw)
	}
}

// An app that was never deployed has nothing to stop, start or restart.
func TestActionsOfAnUndeployedApp(t *testing.T) {
	e := newTestEnv(t, "")
	if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps?deploy=false", "application/json", strings.Replace(whoamiBody, "{", `{"id": "whoami",`, 1)); status != http.StatusCreated {
		t.Fatalf("create = %d %s", status, raw)
	}
	for _, op := range []string{"stop", "start", "restart"} {
		status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/"+op, "", "")
		if got := decodeAs[errorBody](t, raw); status != http.StatusConflict || got.Error.Code != "no_live_deployment" {
			t.Errorf("%s = %d %s, want 409 no_live_deployment", op, status, raw)
		}
	}
}

func TestActionErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
		code   string
	}{
		{service.ErrAppStopped, 409, "app_stopped"},
		{service.ErrAppNotStopped, 409, "app_not_stopped"},
		{service.ErrAppBusy, 409, "app_busy"},
		{service.ErrCopyNotRunning, 409, "copy_not_running"},
		{service.ErrStopping, 503, "stopping"},
		{fmt.Errorf("run a command in copy %q: %w: %w", "c1", service.ErrStopping, context.Canceled), 503, "stopping"},
		{errors.New("other"), 0, ""},
	}
	for _, tt := range tests {
		e := actionError(tt.err)
		if tt.code == "" {
			if e != nil {
				t.Errorf("actionError(%v) = %+v, want nil", tt.err, e)
			}
			continue
		}
		if e == nil || e.Status != tt.status || e.Code != tt.code {
			t.Errorf("actionError(%v) = %+v, want %d %s", tt.err, e, tt.status, tt.code)
		}
	}
}

// A Run a command that meets Caravana stopping is a 503 `stopping`: its words are fixed, and say whether the command
// was never run (with a Retry-After) or was cut short (without one).
func TestStoppingWords(t *testing.T) {
	refused := actionError(service.ErrStopping)
	inFlight := actionError(fmt.Errorf("run a command in copy %q: %w: %w", "c1", service.ErrStopping, context.Canceled))
	if refused.Message != "Caravana is stopping, so nothing was run. Try again once it's back." {
		t.Errorf("refused: %q", refused.Message)
	}
	if inFlight.Message != "Caravana stopped while the command ran. Recent actions say how it ended." {
		t.Errorf("in flight: %q", inFlight.Message)
	}
	if refused.RetryAfter != 30*time.Second {
		t.Errorf("refused: RetryAfter = %v, want 30s", refused.RetryAfter)
	}
	// The command cut short ran, and may still be running: no Retry-After, or a client could run it twice.
	if inFlight.RetryAfter != 0 {
		t.Errorf("in flight: RetryAfter = %v, want none", inFlight.RetryAfter)
	}
}

// Over HTTP: a command asked for once Caravana is stopping is answered 503 with the code, the words and Retry-After,
// and nothing reaches Nomad.
func TestRunCommandWhileStopping(t *testing.T) {
	e := deployedWithCopies(t)
	doc := loadContract(t)
	e.Service.RefuseCommandsForTests()
	status, header, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/copies/c1/run", "application/json", `{"command": ["true"]}`)
	got := decodeAs[errorBody](t, raw)
	if status != http.StatusServiceUnavailable || got.Error.Code != "stopping" || got.Error.Message != service.StoppingWords(service.ErrStopping) {
		t.Errorf("run = %d %s, want 503 stopping with its words", status, raw)
	}
	if ra := header.Get("Retry-After"); ra != "30" {
		t.Errorf("Retry-After = %q, want 30", ra)
	}
	checkSchema(t, doc, raw, "Error")
	if n := len(e.Nomad.Execs()); n != 0 {
		t.Errorf("%d commands reached Nomad, want none", n)
	}
}

// A command still running at its limit answers `timedOut`, and `stopped` says whether Caravana proved it stopped (always
// written, like timedOut): true when a stop found no process of it left, false when nothing could prove it.
func TestRunCommandTimedOutSaysWhetherItStopped(t *testing.T) {
	e := newTestEnvWith(t, "", func(s *service.Service) { s.SetCommandTimeoutForTests(150 * time.Millisecond) })
	d := deployOK(t, e, "whoami", whoamiBody)
	waitHealthy(t, e, "whoami", d.ID)
	e.Nomad.SetCopies("whoami", api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "running", JobVersion: 0})
	doc := loadContract(t)

	for _, session := range []int{0, 4321} {
		t.Run(fmt.Sprintf("session %d", session), func(t *testing.T) {
			e.Nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
				if nomadjob.IsStopArgs(req.Command) {
					return deploytest.ExecReply{Stdout: fmt.Sprintf("caravana-stop %s %s 0\n", req.Command[5], req.Command[7])}
				}
				if _, try, ok := deploytest.UnwrapCommand(req); ok {
					text := fmt.Sprintf("caravana-started %d\n", try)
					if session != 0 {
						text = fmt.Sprintf("caravana-session %d %d\n", try, session) + text
					}
					e.Nomad.WriteAllocFile(req.Copy, req.Command[4], text)
					return deploytest.ExecReply{Stderr: fmt.Sprintf("caravana-started %d\n", try), Hold: true}
				}
				return deploytest.ExecReply{}
			})
			status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/copies/c1/run", "application/json", `{"command": ["sleep", "99"]}`)
			if status != http.StatusOK {
				t.Fatalf("run = %d %s", status, raw)
			}
			checkSchema(t, doc, raw, "CommandResult")
			got := decodeAs[map[string]any](t, raw)
			if got["timedOut"] != true || got["stopped"] != (session != 0) {
				t.Errorf("answer = %s; want timedOut, stopped %v", raw, session != 0)
			}
			if _, ok := got["exitCode"]; ok {
				t.Errorf("answer = %s; want no exit code", raw)
			}
		})
	}
}

// writeDeadlineRecorder is a response that remembers the write deadline the handler set on it.
type writeDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (w *writeDeadlineRecorder) SetWriteDeadline(t time.Time) error {
	w.deadline = t
	return nil
}

// Run a command answers after the command's limit plus the stop of what ran past it, longer than the server's own
// 30 s write timeout, which drops any answer written later: the handler sets its own write deadline.
func TestRunCommandSetsItsWriteDeadline(t *testing.T) {
	e := deployedWithCopies(t)
	h := New(Deps{Service: e.Service, Auth: e.Auth, Store: e.Store, Log: e.log, Version: "1.2.3-test"})
	req := httptest.NewRequest(http.MethodPost, "/v1/apps/whoami/copies/c1/run", strings.NewReader(`{"command": ["true"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.Token)
	w := &writeDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	before := time.Now()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("run = %d %s", w.Code, w.Body)
	}
	if got, min := w.deadline.Sub(before), e.Service.CommandAnswerWithin()-time.Second; got < min {
		t.Errorf("write deadline in %s, want about %s (the limit, the stop and a margin)", got, e.Service.CommandAnswerWithin())
	}
}
