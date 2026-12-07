package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Task jjg7: Nomad can answer an exec "exit 0, no output" before the command has started. Run a command
// and a schedule that runs in a copy never record that answer as a success.

const (
	// earlySentinel is in everything an early answer's command could have printed or been asked.
	earlySentinel = "s3cret-sentinel-jjg7-output"

	// The stored words, word for word (rulings R19, R24, R26, R28, R29 and R30 of 2026-12-07). The labs wait
	// less than a second for a start, so a command that never starts "hadn't started 1 s later".
	wantNoShell     = "its result couldn't be confirmed: the image has no shell to check with"
	wantNoShellIn   = "its result in copy c2 couldn't be confirmed: the image has no shell to check with"
	wantNotStarted  = "its result couldn't be confirmed: Nomad answered before the command started, and it hadn't started 1 s later, so it may not have run yet or may still start"
	wantNotStarted2 = "its result in copy c2 couldn't be confirmed: Nomad answered before the command started, and it hadn't started 1 s later, so it may not have run yet or may still start"
)

// noShell is Nomad's answer in an image with no shell: the wrapper can't run (Docker's text, exit 127), and the
// command run bare is answered early.
func noShell(deploytest.ExecRequest) deploytest.ExecReply {
	return deploytest.ExecReply{}
}

func noShellHook(req deploytest.ExecRequest) deploytest.ExecReply {
	if _, _, ok := deploytest.UnwrapCommand(req); ok {
		return deploytest.ExecReply{Stdout: "OCI runtime exec failed: \"sh\": executable file not found\n", ExitCode: 127}
	}
	return noShell(req)
}

func TestRunCommandResultNotConfirmed(t *testing.T) {
	ctx := context.Background()

	// Case A: an image with no shell, exit 0, nothing printed. A success with a note (R19, R23): exit 0, the
	// note in the action's Note (its Reason stays empty), no failure.
	t.Run("no shell: exit 0 with the note", func(t *testing.T) {
		l := newActionLab(t)
		l.nomad.OnExec(noShellHook)
		res, err := l.svc.RunCommand(ctx, "whoami", "c1", []string{"echo", earlySentinel}, app.TriggerConsole)
		if err != nil {
			t.Fatal(err)
		}
		if res.Unconfirmed != deploy.UnconfirmedNoShell || res.ExitCode == nil || *res.ExitCode != 0 || res.OutputLost ||
			res.TimedOut || res.FailedToStart || res.Stdout != "" || res.Stderr != "" {
			t.Errorf("result = %+v", res)
		}
		acts, _ := l.svc.ListActions(ctx, "whoami", 1)
		if len(acts) != 1 {
			t.Fatalf("actions = %+v", acts)
		}
		a := acts[0]
		if a.Status != store.ActionSucceeded || a.ExitCode == nil || *a.ExitCode != 0 || a.Error != "" || a.Reason != "" || a.Note != wantNoShell ||
			!ActionUnconfirmedNoShell(a) || ActionResultUnknown(a) {
			t.Errorf("action = %+v; want succeeded, exit 0, note %q and no reason", a, wantNoShell)
		}
		if strings.Contains(a.Note, earlySentinel) || strings.Contains(a.Program, earlySentinel) {
			t.Errorf("the action holds what the command was asked: %+v", a)
		}
	})

	// The note is only for exit 0 with nothing printed (R20).
	for _, tc := range []struct {
		name  string
		reply deploytest.ExecReply
		exit  int
	}{
		{"no shell: output printed", deploytest.ExecReply{Stdout: "hi\n"}, 0},
		{"no shell: a non-zero exit", deploytest.ExecReply{ExitCode: 3}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newActionLab(t)
			l.nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
				if _, _, ok := deploytest.UnwrapCommand(req); ok {
					return deploytest.ExecReply{Stdout: "OCI runtime exec failed: \"sh\": executable file not found\n", ExitCode: 127}
				}
				return tc.reply
			})
			res, err := l.svc.RunCommand(ctx, "whoami", "c1", []string{"prog"}, app.TriggerConsole)
			if err != nil || res.Unconfirmed != "" || res.ExitCode == nil || *res.ExitCode != tc.exit {
				t.Fatalf("result = %+v, %v", res, err)
			}
			acts, _ := l.svc.ListActions(ctx, "whoami", 1)
			if a := acts[0]; a.Reason != "" || a.Note != "" || ActionUnconfirmedNoShell(a) || ActionResultUnknown(a) {
				t.Errorf("action = %+v; want no note", a)
			}
		})
	}

	// Case B: Nomad answered early and the wrapper marked no start in time (R26, R28). The command is tried
	// once and never again; the action is stored failed with no exit code.
	t.Run("never started: unknown, tried once", func(t *testing.T) {
		l := newActionLab(t)
		l.nomad.OnExec(noShell)
		res, err := l.svc.RunCommand(ctx, "whoami", "c1", []string{"echo", earlySentinel}, app.TriggerConsole)
		if err != nil {
			t.Fatal(err)
		}
		if res.Unconfirmed != deploy.UnconfirmedNotStarted || res.ExitCode != nil || res.OutputLost || res.TimedOut ||
			res.FailedToStart || res.Stdout != "" || res.Stderr != "" || res.Waited <= 0 {
			t.Errorf("result = %+v", res)
		}
		if n := len(l.nomad.Execs()); n != 1 {
			t.Errorf("the command was tried %d times, want once", n)
		}
		acts, _ := l.svc.ListActions(ctx, "whoami", 1)
		if len(acts) != 1 {
			t.Fatalf("actions = %+v", acts)
		}
		a := acts[0]
		if a.Status != store.ActionFailed || a.ExitCode != nil || a.Error != wantNotStarted || a.Reason != "" || a.Note != "" || !ActionResultUnknown(a) ||
			ActionUnconfirmedNoShell(a) {
			t.Errorf("action = %+v; want failed, no exit code, %q", a, wantNotStarted)
		}
		if strings.Contains(a.Error, earlySentinel) || strings.Contains(a.Program, earlySentinel) {
			t.Errorf("the action holds what the command was asked: %+v", a)
		}
	})

	t.Run("an exit 0 that is real is no unknown", func(t *testing.T) {
		l := newActionLab(t)
		l.nomad.OnCommand(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{} })
		res, err := l.svc.RunCommand(ctx, "whoami", "c1", []string{"true"}, app.TriggerConsole)
		if err != nil || res.Unconfirmed != "" || res.ExitCode == nil || *res.ExitCode != 0 {
			t.Fatalf("result = %+v, %v", res, err)
		}
		acts, _ := l.svc.ListActions(ctx, "whoami", 1)
		if acts[0].Status != store.ActionSucceeded || ActionResultUnknown(acts[0]) {
			t.Errorf("action = %+v", acts[0])
		}
	})

	t.Run("an early answer followed to its exit code: it ran, its output is lost", func(t *testing.T) {
		l := newActionLab(t)
		l.nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := deploytest.UnwrapCommand(req); ok {
				l.nomad.WriteAllocFile("c1", req.Command[4], "caravana-started 1\ncaravana-exit 1 3\n")
			}
			return deploytest.ExecReply{}
		})
		l.svc.deployer.Timing.UnansweredWaits = []time.Duration{200 * time.Millisecond}
		res, err := l.svc.RunCommand(ctx, "whoami", "c1", []string{"sh", "-c", "exit 3"}, app.TriggerConsole)
		if err != nil {
			t.Fatal(err)
		}
		if !res.OutputLost || res.ExitCode == nil || *res.ExitCode != 3 || res.Unconfirmed != "" || res.Stdout != "" {
			t.Errorf("result = %+v", res)
		}
		acts, _ := l.svc.ListActions(ctx, "whoami", 1)
		a := acts[0]
		if a.Status != store.ActionSucceeded || a.ExitCode == nil || *a.ExitCode != 3 || a.Error != "" || ActionResultUnknown(a) {
			t.Errorf("action = %+v; want succeeded with exit 3 and no message", a)
		}
	})
}

// A run in a copy whose command never marked its start: a failed run with no exit code, in the words of rulings R29
// and R30; a followed exit code is as any exit code (R10). The output of a command Nomad answered early is never kept.
func TestCopyRunResultNotConfirmed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		all   bool
		hook  func(deploytest.ExecRequest) deploytest.ExecReply
		words string
	}{
		{"one copy, never started", false, noShell, wantNotStarted},
		// c1 runs well (the wrapper's answer); c2 is the unconfirmed one.
		{"two copies, never started", true, func(req deploytest.ExecRequest) deploytest.ExecReply {
			if req.Copy == "c1" {
				return deploytest.ExecReply{Stderr: "caravana-started 1\n"}
			}
			return noShell(req)
		}, wantNotStarted2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newCopyLab(t)
			l.nomad.OnExec(tc.hook)
			sc := l.createCopy("purge", tc.all, "sh", "-c", earlySentinel)
			r := l.runNow(sc.ID)
			row := l.waitSettled(r.ID)
			if row.Status != store.RunFailed || row.ExitCode != nil || row.Error != tc.words || row.Note != "" || row.OutputKept ||
				row.Stdout != "" || row.Stderr != "" {
				t.Errorf("row = %s exit %v %q; want failed, no exit code, %q", row.Status, row.ExitCode, row.Error, tc.words)
			}
			// The action row of the copy that couldn't be confirmed says so without naming a copy.
			var unknown int
			for _, a := range l.actions() {
				if ActionResultUnknown(a) {
					unknown++
					if strings.Contains(a.Error, " in copy ") || a.ExitCode != nil || a.Status != store.ActionFailed {
						t.Errorf("action = %+v", a)
					}
				}
			}
			if unknown != 1 {
				t.Errorf("%d unknown action rows, want one", unknown)
			}

			// The owner hears of it as of any failed run, with no exit code to name.
			items := attentionKinds(t, l.svc, AttentionScheduleFailed)
			if len(items) != 1 || items[0].ExitCode != nil {
				t.Fatalf("attention = %+v, want one failed run with no exit code", items)
			}
			wantDetail := strings.ToUpper(tc.words[:1]) + tc.words[1:] + "."
			if items[0].Detail != wantDetail {
				t.Errorf("detail = %q, want %q", items[0].Detail, wantDetail)
			}
			ev := problemEvent(items[0], "https://caravana.example.com", time.Now())
			if strings.Contains(ev.Title, "(exit") || ev.ExitCode != nil || !strings.HasSuffix(ev.Title, " failed") {
				t.Errorf("notification title = %q, exit %v; want no exit code in it", ev.Title, ev.ExitCode)
			}
			if strings.Contains(row.Error, "times in a row") || strings.Contains(row.Error, "has no shell") {
				t.Errorf("a failed run says %q", row.Error)
			}
		})
	}

	// Case A in a copy (R24): the run is ok, with exit 0 and the note; no copy failed, so no needs-you item
	// (and so no notification), and the action row is a success that carries the note.
	for _, tc := range []struct {
		name  string
		all   bool
		hook  func(deploytest.ExecRequest) deploytest.ExecReply
		words string
	}{
		{"one copy, no shell", false, noShellHook, wantNoShell},
		// c1 runs well, c2 has no shell: the note names c2.
		{"two copies, no shell in the second", true, func(req deploytest.ExecRequest) deploytest.ExecReply {
			if req.Copy == "c1" {
				return deploytest.ExecReply{Stderr: "caravana-started 1\n"}
			}
			return noShellHook(req)
		}, wantNoShellIn},
		// Both have no shell: the first copy is the one named.
		{"two copies, no shell in both", true, noShellHook, "its result in copy c1 couldn't be confirmed: the image has no shell to check with"},
	} {
		t.Run("ok: "+tc.name, func(t *testing.T) {
			l := newCopyLab(t)
			l.nomad.OnExec(tc.hook)
			sched := l.createCopy("purge", tc.all, "sh", "-c", earlySentinel)
			row := l.waitSettled(l.runNow(sched.ID).ID)
			if row.Status != store.RunOK || row.ExitCode == nil || *row.ExitCode != 0 || row.Error != "" || row.Note != tc.words || row.OutputKept {
				t.Errorf("row = %s exit %v error %q note %q; want ok, exit 0, no error, note %q", row.Status, row.ExitCode, row.Error, row.Note, tc.words)
			}
			// The run as the console and the API read it carries the note too.
			if got, err := l.svc.GetScheduleRun(context.Background(), sched.ID, row.ID); err != nil || got.Note != tc.words || got.Error != "" {
				t.Errorf("GetScheduleRun = note %q error %q, err %v; want note %q, no error", got.Note, got.Error, err, tc.words)
			}
			if items := attentionKinds(t, l.svc, AttentionScheduleFailed); len(items) != 0 {
				t.Errorf("attention = %+v, want none: an ok run needs nobody", items)
			}
			var noted int
			for _, a := range l.actions() {
				if ActionResultUnknown(a) || a.Status != store.ActionSucceeded || a.ExitCode == nil || *a.ExitCode != 0 || a.Error != "" {
					t.Errorf("action = %+v; want succeeded with exit 0", a)
				}
				if ActionUnconfirmedNoShell(a) {
					noted++
				}
			}
			if noted == 0 {
				t.Errorf("no action row carries the note: %+v", l.actions())
			}
		})
	}

	// A copy that failed keeps the run's words (R24): a failed copy beats the note of another.
	t.Run("a failed copy beats the note", func(t *testing.T) {
		l := newCopyLab(t)
		l.nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if req.Copy == "c1" {
				return noShellHook(req)
			}
			return deploytest.ExecReply{Stderr: "caravana-started 1\n", ExitCode: 3}
		})
		row := l.waitSettled(l.runNow(l.createCopy("purge", true, "sh", "-c", "exit 3").ID).ID)
		if row.Status != store.RunFailed || row.ExitCode == nil || *row.ExitCode != 3 || row.Error != "exit 3 in copy c2" || row.Note != "" {
			t.Errorf("row = %s exit %v %q note %q; want failed, exit 3 in copy c2, no note", row.Status, row.ExitCode, row.Error, row.Note)
		}
	})

	t.Run("a followed exit code is any exit code", func(t *testing.T) {
		l := newCopyLab(t)
		l.nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := deploytest.UnwrapCommand(req); ok {
				l.nomad.WriteAllocFile(req.Copy, req.Command[4], "caravana-started 1\ncaravana-exit 1 3\n")
			}
			return deploytest.ExecReply{}
		})
		l.svc.deployer.Timing.UnansweredWaits = []time.Duration{200 * time.Millisecond}
		l.setCopies(api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "running", CreateTime: 1000})
		row := l.waitSettled(l.runNow(l.createCopy("purge", false).ID).ID)
		if row.Status != store.RunFailed || row.ExitCode == nil || *row.ExitCode != 3 || row.Error != "exit 3" {
			t.Errorf("row = %s exit %v %q; want failed, exit 3", row.Status, row.ExitCode, row.Error)
		}
	})
}

// What Docker said about a wrapper it couldn't run, and what the command was asked, reach no row, file, log line or
// notice, whichever way an early answer ends (feature 020.5, FR-002: a command's output is shown in its answer and
// nowhere else).
func TestRunCommandNotConfirmedKeepsNoOutput(t *testing.T) {
	ctx := context.Background()
	l, logs := newLoggedActionLab(t)
	changes, stop := l.svc.Subscribe("")
	defer stop()

	l.nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
		_, _, wrapped := deploytest.UnwrapCommand(req)
		switch {
		case wrapped && req.Command[7] == "nostart":
			return deploytest.ExecReply{} // answered early on every try
		case wrapped:
			return deploytest.ExecReply{Stdout: sentinel + "\n", ExitCode: 127} // Docker's text: no shell
		}
		return deploytest.ExecReply{} // the bare command, answered early too
	})
	for _, command := range [][]string{{"noshell", argSentinel}, {"nostart", argSentinel}} {
		res, err := l.svc.RunCommand(ctx, "whoami", "c1", command, app.TriggerManual)
		if err != nil || res.Unconfirmed == "" || res.Stdout != "" || res.Stderr != "" {
			t.Fatalf("%s = %+v, %v; want an unconfirmed result with no output", command[0], res, err)
		}
	}
	acts, err := l.svc.ListActions(ctx, "whoami", 50)
	if err != nil || len(acts) != 2 {
		t.Fatalf("actions = %+v, %v", acts, err)
	}
	for what, text := range map[string]string{
		"the actions as the service lists them": fmt.Sprintf("%+v", acts),
		"the SQLite file and every row in it":   rawStore(t, l.dir),
		"the log":                               logs.String(),
		"the live notices":                      drainNotices(changes),
	} {
		for _, s := range []string{sentinel, argSentinel} {
			if strings.Contains(text, s) {
				t.Errorf("%s holds %q", what, s)
			}
		}
	}
}

func TestNotStartedWords(t *testing.T) {
	for _, tc := range []struct {
		waited time.Duration
		want   string
	}{
		{15 * time.Second, "Nomad answered before the command started, and it hadn't started 15 s later, so it may not have run yet or may still start"},
		// Whole seconds, and at least one.
		{200 * time.Millisecond, "Nomad answered before the command started, and it hadn't started 1 s later, so it may not have run yet or may still start"},
		{14600 * time.Millisecond, "Nomad answered before the command started, and it hadn't started 15 s later, so it may not have run yet or may still start"},
		{65 * time.Second, "Nomad answered before the command started, and it hadn't started 1 min 5 s later, so it may not have run yet or may still start"},
	} {
		if got := NotStartedWords(tc.waited); got != tc.want {
			t.Errorf("NotStartedWords(%v) = %q, want %q", tc.waited, got, tc.want)
		}
	}
}

// R14, R15, R16: a command Nomad answered early, followed and still running at the run's limit. Nothing stopped it,
// so the run fails saying it may still be running, never "stopped at the limit", with no exit code.
func TestCopyRunStillRunningAtTheLimit(t *testing.T) {
	const limit = 200 * time.Millisecond
	for _, tc := range []struct {
		name string
		all  bool
		want string
	}{
		{"one copy", false, "its command didn't finish in " + durationWords(limit) +
			" and may still be running: Nomad answered before the command started, so Caravana couldn't stop it"},
		{"two copies", true, "its command in copy c2 didn't finish in " + durationWords(limit) +
			" and may still be running: Nomad answered before the command started, so Caravana couldn't stop it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newCopyLab(t)
			l.svc.SetScheduleLimitForTests(limit)
			l.svc.deployer.Timing.UnansweredWaits = []time.Duration{time.Second}
			l.nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
				if req.Copy == "c1" && tc.all {
					return deploytest.ExecReply{Stderr: "caravana-started 1\n"}
				}
				// Answered early; the wrapper started and the command runs on.
				if _, _, ok := deploytest.UnwrapCommand(req); ok {
					l.nomad.WriteAllocFile(req.Copy, req.Command[4], "caravana-started 1\n")
				}
				return deploytest.ExecReply{}
			})
			row := l.waitSettled(l.runNow(l.createCopy("purge", tc.all, "sleep", "99").ID).ID)
			if row.Status != store.RunFailed || row.ExitCode != nil || row.Error != tc.want {
				t.Errorf("row = %s exit %v %q; want failed, no exit code, %q", row.Status, row.ExitCode, row.Error, tc.want)
			}
			items := attentionKinds(t, l.svc, AttentionScheduleFailed)
			if len(items) != 1 || items[0].ExitCode != nil || strings.Contains(items[0].Detail, "Stopped at the") ||
				items[0].Detail != strings.ToUpper(tc.want[:1])+tc.want[1:]+"." {
				t.Fatalf("attention = %+v", items)
			}
			if ev := problemEvent(items[0], "https://caravana.example.com", time.Now()); strings.Contains(ev.Title, "(exit") {
				t.Errorf("notification title = %q", ev.Title)
			}
		})
	}
}

// The Operator overview's Live activity (R25, R31): a command whose start was never marked is a warning that Caravana
// couldn't confirm it ran, never "didn't finish"; a no-shell success is the plain exit 0 line.
func TestActivityOfAnUnconfirmedCommand(t *testing.T) {
	text := func(p []TextPart) string {
		var b strings.Builder
		for _, part := range p {
			b.WriteString(part.Text)
		}
		return b.String()
	}
	row := store.ActivityRow{Label: store.ActionRun, Status: store.ActionFailed, Program: "php", Trigger: "console",
		Error: notStartedReason(15 * time.Second)}
	kind, status, p := actionWords(row, []TextPart{{Text: "whoami"}})
	if kind != ActivityCommand || status != ActivityWarning || text(p) != "Couldn't confirm that php ran in whoami from the console." {
		t.Errorf("activity = %s %s %q", kind, status, text(p))
	}
	if !p[1].Mono {
		t.Errorf("the program is not in mono: %+v", p)
	}
	// A command that timed out did not finish: those words stay.
	row.Error = "timed out after 1m0s"
	if _, status, p := actionWords(row, []TextPart{{Text: "whoami"}}); status != ActivityFailed || !strings.Contains(text(p), "didn't finish") {
		t.Errorf("a timed-out command is %s %q, want failed, didn't finish", status, text(p))
	}
	// Case A: a success with exit 0, as any.
	ok := store.ActivityRow{Label: store.ActionRun, Status: store.ActionSucceeded, Program: "php", Trigger: "console", ExitCode: new(0)}
	kind, status, p = actionWords(ok, []TextPart{{Text: "whoami"}})
	if kind != ActivityCommand || status != ActivityHealthy || text(p) != "php ran in whoami from the console, exit 0." {
		t.Errorf("activity = %s %s %q", kind, status, text(p))
	}
}

// A run in two copies whose first copy used up the run's limit without confirming a start: its reason settles the
// run, never "Stopped at the … limit" (nothing was stopped).
func TestCopyRunLimitUsedByAnUnconfirmedCopy(t *testing.T) {
	l := newCopyLab(t)
	l.svc.SetScheduleLimitForTests(200 * time.Millisecond)
	l.svc.deployer.Timing.UnansweredWaits = []time.Duration{time.Second}
	l.nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{} }) // early, never starts
	row := l.waitSettled(l.runNow(l.createCopy("purge", true, "sleep", "99").ID).ID)
	want := "its result in copy c1 couldn't be confirmed: Nomad answered before the command started, and it hadn't started 1 s later, so it may not have run yet or may still start"
	if row.Status != store.RunFailed || row.ExitCode != nil || row.Error != want {
		t.Errorf("row = %s exit %v %q; want failed, %q", row.Status, row.ExitCode, row.Error, want)
	}
}
