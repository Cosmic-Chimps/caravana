package ui

import (
	"html"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Task jjg7: Nomad can answer a command "exit 0, no output" before it has started. The console says what Caravana
// knows (design rulings R1, R2, R19 to R34): a followed exit code with the output lost, a success in an image with no
// shell with a note, or a command that never marked its start.

const (
	// The sentences, word for word.
	wantLostOutput = "It finished with exit code 3. What it printed was lost: Nomad answered before the command started."
	// R21: exit 0 from an image with no shell, nothing printed.
	wantNoShellMsg = "It finished with exit code 0. Its result couldn't be confirmed: the image has no shell to check with."
	// R27, with the wait of the test console (under a second: "1 s").
	wantNotStartedMsg = "Its result couldn't be confirmed: Nomad answered before the command started, and it hadn't started 1 s later, " +
		"so it may not have run yet or may still start. Check whether it ran before you run it again."
	// R23: the recent actions row's note, in sans.
	wantNoShellNote = "Its result couldn't be confirmed: the image has no shell to check with."
)

// outputBlocks are what a result with no output leaves out (R2, R5).
var outputBlocks = []string{"Output (stdout)", "Errors (stderr)", "Nothing.", "This output is shown once", `<pre class="cv-output"`}

func TestRunCommandEarlyAnswerInTheConsole(t *testing.T) {
	e := actionsEnv(t)

	t.Run("R1, R2: followed to its exit code, the output is lost and the blocks are left out", func(t *testing.T) {
		e.Nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := deploytest.UnwrapCommand(req); ok {
				e.Nomad.WriteAllocFile(req.Copy, req.Command[4], "caravana-started 1\ncaravana-exit 1 3\n")
			}
			return deploytest.ExecReply{}
		})
		resp, body := e.runIn(t, actCopy1, `sh -c 'exit 3'`)
		body = resultRegion(t, body)
		got := text(body)
		if resp.StatusCode != http.StatusOK || !strings.Contains(got, wantLostOutput) {
			t.Fatalf("run = %d, want %q in: %s", resp.StatusCode, wantLostOutput, got)
		}
		if !strings.Contains(body, "cv-pill-warning") || !strings.Contains(got, "finished") {
			t.Errorf("a followed non-zero exit isn't the warning 'finished' pill: %s", got)
		}
		for _, bad := range outputBlocks {
			if strings.Contains(body, bad) || strings.Contains(got, bad) {
				t.Errorf("the answer has %q", bad)
			}
		}
	})

	t.Run("R21, R22: no shell, a success with the note, no blocks", func(t *testing.T) {
		e.Nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := deploytest.UnwrapCommand(req); ok {
				return deploytest.ExecReply{Stdout: "OCI runtime exec failed\n", ExitCode: 127}
			}
			return deploytest.ExecReply{}
		})
		resp, body := e.runIn(t, actCopy1, "true")
		region := resultRegion(t, body)
		got := text(region)
		if resp.StatusCode != http.StatusOK || !strings.Contains(got, wantNoShellMsg) {
			t.Fatalf("run = %d, want %q in: %s", resp.StatusCode, wantNoShellMsg, got)
		}
		if !strings.Contains(region, "cv-pill-healthy") || !strings.Contains(region, "cv-mark-healthy") || !strings.Contains(got, "finished") {
			t.Errorf("the pill isn't the healthy 'finished': %s", got)
		}
		for _, bad := range append(outputBlocks, "unknown", "cv-mark-warning", "cv-pill-warning") {
			if strings.Contains(region, bad) || strings.Contains(got, bad) {
				t.Errorf("the result has %q", bad)
			}
		}
	})

	t.Run("R27: never started, unknown, no blocks", func(t *testing.T) {
		e.Nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{} })
		resp, body := e.runIn(t, actCopy1, "true")
		checkUnknown(t, resp, body, wantNotStartedMsg)
	})

	t.Run("R23, R28: the no-shell run is a plain exit 0 row with its note, the unknown one a warning row, the followed one a plain exit chip", func(t *testing.T) {
		// The three runs above, newest first.
		acts := e.waitActions(t, "whoami", 3)
		var rows []actionRow
		for _, a := range acts {
			if a.Action == store.ActionRun && a.Trigger == "console" && a.Program != "" {
				rows = append(rows, actionRowOf(time.Now(), a))
			}
		}
		var unknown, followed, noShell int
		for _, r := range rows {
			switch r.Status.Word {
			case "unknown":
				unknown++
				if r.Status.Kind != "warning" || !r.ErrorProse || r.Reason != "" || strings.Contains(r.Error, " in copy ") ||
					r.Error != "Its result couldn't be confirmed: Nomad answered before the command started, and it hadn't started 1 s later, "+
						"so it may not have run yet or may still start." {
					t.Errorf("unknown row = %+v", r)
				}
			case "exit 3":
				followed++
				if r.Status.Kind != "warning" || r.Error != "" || r.Reason != "" {
					t.Errorf("followed row = %+v; want the exit chip and no detail line (R7)", r)
				}
			case "exit 0":
				noShell++
				if r.Status.Kind != "healthy" || !r.ReasonProse || r.Reason != wantNoShellNote || r.Error != "" {
					t.Errorf("no-shell row = %+v; want a healthy exit 0 with %q in sans", r, wantNoShellNote)
				}
			}
		}
		if unknown != 1 || followed != 1 || noShell != 1 {
			t.Errorf("%d unknown rows, %d followed rows and %d no-shell rows, want 1 of each", unknown, followed, noShell)
		}
		_, page := e.get(t, "/apps/whoami")
		pt := text(page)
		if strings.Contains(pt, "failed Run") || !strings.Contains(pt, "unknown Run") {
			t.Errorf("the recent actions: %s", pt)
		}
		if !strings.Contains(pt, wantNoShellNote) || !strings.Contains(page, `<span class="cv-detail-lead">`+html.EscapeString(wantNoShellNote)+`</span>`) {
			t.Errorf("the no-shell note isn't drawn in sans on the page: %s", pt)
		}
	})
}

// resultRegion is the part of the answer that draws the result: the page also lists the copies, whose "Up for" says "not started".
func resultRegion(t *testing.T, body string) string {
	t.Helper()
	i := strings.Index(body, `aria-label="Command result"`)
	if i < 0 {
		t.Fatalf("the answer has no result:\n%s", text(body))
	}
	region := body[i:]
	if j := strings.Index(region, "<form"); j >= 0 {
		region = region[:j]
	}
	return region
}

// checkUnknown checks the answer to a run whose result couldn't be confirmed.
func checkUnknown(t *testing.T, resp *http.Response, body, want string) {
	t.Helper()
	region := resultRegion(t, body)
	got := text(region)
	if resp.StatusCode != http.StatusOK || !strings.Contains(got, want) {
		t.Fatalf("run = %d, want %q in: %s", resp.StatusCode, want, got)
	}
	if !strings.Contains(region, "cv-pill-warning") || !strings.Contains(region, "cv-mark-warning") || !strings.Contains(got, "unknown") {
		t.Errorf("the pill isn't the warning 'unknown': %s", got)
	}
	for _, bad := range append(outputBlocks, "exit code 0", "not started") {
		if strings.Contains(region, bad) || strings.Contains(got, bad) {
			t.Errorf("the result has %q", bad)
		}
	}
}

// R28: an action whose start was never marked is the "unknown" row; the same row with any other failure is "failed".
func TestActionRowOfAnUnknownResult(t *testing.T) {
	now := time.Now()
	run := store.ActionRecord{Action: store.ActionRun, Status: store.ActionFailed, Program: "echo",
		Error: "its result couldn't be confirmed: Nomad answered before the command started, and it hadn't started 15 s later, so it may not have run yet or may still start"}
	row := actionRowOf(now, run)
	if row.Status != (statusView{"warning", "unknown"}) ||
		row.Error != "Its result couldn't be confirmed: Nomad answered before the command started, and it hadn't started 15 s later, so it may not have run yet or may still start." {
		t.Errorf("row = %+v", row)
	}
	run.Error = "timed out after 1m"
	if row := actionRowOf(now, run); row.Status != (statusView{"failed", "failed"}) || row.Error != "timed out after 1m" {
		t.Errorf("a timeout = %+v", row)
	}
	// The same words on an action that isn't a run are no unknown result.
	run.Action, run.Error = store.ActionRestart, "its result couldn't be confirmed: x"
	if row := actionRowOf(now, run); row.Status.Word != "failed" {
		t.Errorf("a restart = %+v", row)
	}
}

// R23: a run in an image with no shell is a healthy "exit 0" row with the note under it, in sans; the note alone, on a run
// that printed or on another action, makes no such row.
func TestActionRowOfANoShellSuccess(t *testing.T) {
	now := time.Now()
	run := store.ActionRecord{Action: store.ActionRun, Status: store.ActionSucceeded, ExitCode: new(0), Program: "echo",
		Reason: "its result couldn't be confirmed: the image has no shell to check with"}
	row := actionRowOf(now, run)
	if row.Status != (statusView{"healthy", "exit 0"}) || row.Reason != wantNoShellNote || !row.ReasonProse || row.Error != "" {
		t.Errorf("row = %+v", row)
	}
	run.Reason = ""
	if row := actionRowOf(now, run); row.Status != (statusView{"healthy", "exit 0"}) || row.Reason != "" || row.ReasonProse {
		t.Errorf("a plain exit 0 = %+v", row)
	}
}

// R24, R29, R30: the run's sentence and the needs-you line; no exit code is named.
func TestScheduleRunNotConfirmedWords(t *testing.T) {
	now := time.Now()
	sc := service.Schedule{Name: "nightly"}
	const notStarted = "Nomad answered before the command started, and it hadn't started 15 s later, so it may not have run yet or may still start"
	for _, tc := range []struct{ stored, want string }{
		{"its result couldn't be confirmed: " + notStarted, "Its result couldn't be confirmed: " + notStarted + "."},
		{"its result in copy abcd1234 couldn't be confirmed: " + notStarted, "Its result in copy abcd1234 couldn't be confirmed: " + notStarted + "."},
	} {
		got := runSentence(now, sc, service.ScheduleRun{Status: store.RunFailed, Error: tc.stored}).String()
		if got != tc.want {
			t.Errorf("runSentence = %q, want %q", got, tc.want)
		}
		if strings.Contains(got, "Exited with code") || strings.Contains(got, "(exit") || strings.Contains(got, "has no shell") ||
			strings.Contains(got, "times in a row") {
			t.Errorf("runSentence says %q", got)
		}
	}

	// R24: an ok run with the note.
	took := 2
	ok := service.ScheduleRun{Status: store.RunOK, ExitCode: new(0), DurationSeconds: &took}
	ok.Error = "its result couldn't be confirmed: the image has no shell to check with"
	if got, want := runSentence(now, sc, ok).String(), "Finished in 2 s. Its result couldn't be confirmed: the image has no shell to check with."; got != want {
		t.Errorf("ok runSentence = %q, want %q", got, want)
	}
	ok.Error = "its result in copy abcd1234 couldn't be confirmed: the image has no shell to check with"
	s := runSentence(now, sc, ok)
	if got, want := s.String(), "Finished in 2 s. Its result in copy abcd1234 couldn't be confirmed: the image has no shell to check with."; got != want {
		t.Errorf("ok runSentence = %q, want %q", got, want)
	}
	if mono := s[slices.IndexFunc(s, func(p part) bool { return p.Mono })]; mono.Text != "abcd1234" {
		t.Errorf("the copy isn't drawn in mono: %+v", s)
	}
	ok.Error = ""
	if got := runSentence(now, sc, ok).String(); got != "Finished in 2 s." {
		t.Errorf("a plain ok run = %q", got)
	}

	// The needs-you line.
	e := newConsoleEnv(t)
	row := e.Server.attentionRow(now, service.AttentionItem{Kind: service.AttentionScheduleFailed, AppID: "blog", Service: "web",
		Schedule: "nightly", ScheduleID: "abc123", When: now,
		Detail: "Its result couldn't be confirmed: " + notStarted + "."},
		places{}, nil)
	want := "blog: the last run of nightly failed. Its result couldn't be confirmed: " + notStarted + "."
	if row.Text.String() != want {
		t.Errorf("needs-you = %q, want %q", row.Text.String(), want)
	}
}

// A command answered early, followed and still running at the limit: no output to show (R2), and the
// sentence says it was lost, not that it is below.
func TestTimedOutAfterAnEarlyAnswer(t *testing.T) {
	r := resultOf("sleep 99", "abcdef0123456789", service.CommandResult{TimedOut: true, OutputLost: true}, "web")
	if !r.NoOutput || r.Kind != "failed" {
		t.Errorf("result = %+v, want failed with no output blocks", r)
	}
	want := "It didn't finish in time and may still be running: Nomad answered before the command started, " +
		"so Caravana couldn't stop it, and what it printed was lost. Check whether it ended before you run it again."
	if got := r.Outcome.String(); got != want {
		t.Errorf("outcome = %q, want %q", got, want)
	}
}

// The reason of an unknown run is Caravana's sentence, drawn in sans (Mono-Is-Real); other reasons stay as they are.
func TestUnknownRowReasonIsProse(t *testing.T) {
	unknown := store.ActionRecord{ID: "a1", Action: store.ActionRun, Status: store.ActionFailed, Program: "true",
		Error: "its result couldn't be confirmed: Nomad answered before the command started, and it hadn't started 15 s later, so it may not have run yet or may still start"}
	if row := actionRowOf(time.Now(), unknown); !row.ErrorProse {
		t.Errorf("unknown row = %+v, want ErrorProse", row)
	}
	failed := store.ActionRecord{ID: "a2", Action: store.ActionRun, Status: store.ActionFailed, Program: "true", Error: "failed to start"}
	if row := actionRowOf(time.Now(), failed); row.ErrorProse {
		t.Errorf("failed row = %+v, want no ErrorProse", row)
	}
}
