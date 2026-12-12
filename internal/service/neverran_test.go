package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Task 4n6f: a wrapper Nomad started with its input never delivered sits at its read. Once Caravana stops it and finds
// nothing of it left, the command never ran: it is stored failed with "never ran: …" (ActionNeverRan), the answer says
// NeverRan, and a schedule run in a copy could not start. The words are the designer's rulings R74 to R89.

const (
	neverRanSentinel = "s3cret-sentinel-4n6f-output"
	// The wait of these labs is under a second: "1 s".
	wantNeverRan      = "never ran: Nomad didn't deliver the command to its copy within 1 s"
	wantNeverRanRun1  = "Nomad didn't deliver the command to its copy within 1 s"
	wantNeverRanRunC1 = "Nomad didn't deliver the command to copy c1 within 1 s"
)

// heldAtInput scripts a wrapper that Nomad started with its input never delivered: it marks its session and no start.
// early answers its exec as Nomad can (exit 0, no output), else the exec is held open. Each stop exec finds left
// processes of the run (0: none, so the stop is proven) after delay.
func heldAtInput(nomad *deploytest.Nomad, session int, early bool, left int, delay time.Duration) {
	nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
		if nomadjob.IsStopArgs(req.Command) {
			time.Sleep(delay)
			return deploytest.ExecReply{Stdout: fmt.Sprintf("caravana-stop %s %s %d\n", req.Command[5], req.Command[7], left)}
		}
		_, try, ok := deploytest.UnwrapCommand(req)
		if !ok {
			return deploytest.ExecReply{}
		}
		if session != 0 {
			nomad.WriteAllocFile(req.Copy, req.Command[4], "caravana-session "+strconv.Itoa(try)+" "+strconv.Itoa(session)+"\n")
		}
		if early {
			return deploytest.ExecReply{}
		}
		return deploytest.ExecReply{Hold: true}
	})
}

// wrapperExecs counts the times the command was run through the wrapper.
func wrapperExecs(nomad *deploytest.Nomad) int {
	n := 0
	for _, req := range nomad.Execs() {
		if _, _, ok := deploytest.UnwrapCommand(req); ok {
			n++
		}
	}
	return n
}

func textOf(p []TextPart) string {
	var b strings.Builder
	for _, part := range p {
		b.WriteString(part.Text)
	}
	return b.String()
}

// R78: the stored reason, its predicate, and the words the pages say again.
func TestNeverRanWords(t *testing.T) {
	if NeverRanWords != "never ran: " {
		t.Errorf("NeverRanWords = %q", NeverRanWords)
	}
	for _, tc := range []struct {
		waited time.Duration
		reason string
		sent   string
	}{
		{15 * time.Second, "never ran: Nomad didn't deliver the command to its copy within 15 s", "Nomad didn't deliver it to its copy within 15 s"},
		{200 * time.Millisecond, "never ran: Nomad didn't deliver the command to its copy within 1 s", "Nomad didn't deliver it to its copy within 1 s"},
		{time.Minute, "never ran: Nomad didn't deliver the command to its copy within 1 min", "Nomad didn't deliver it to its copy within 1 min"},
		{65 * time.Second, "never ran: Nomad didn't deliver the command to its copy within 1 min 5 s", "Nomad didn't deliver it to its copy within 1 min 5 s"},
	} {
		if got := neverRanReason(tc.waited); got != tc.reason {
			t.Errorf("neverRanReason(%v) = %q, want %q", tc.waited, got, tc.reason)
		}
		if got := NeverRanDelivery(tc.waited); got != tc.sent {
			t.Errorf("NeverRanDelivery(%v) = %q, want %q", tc.waited, got, tc.sent)
		}
	}
	if got, want := neverRanRunWords(15*time.Second, ""), "Nomad didn't deliver the command to its copy within 15 s"; got != want {
		t.Errorf("neverRanRunWords = %q, want %q", got, want)
	}
	if got, want := neverRanRunWords(15*time.Second, "1a2b3c4d"), "Nomad didn't deliver the command to copy 1a2b3c4d within 15 s"; got != want {
		t.Errorf("neverRanRunWords of a copy = %q, want %q", got, want)
	}

	run := func(reason string) store.ActionRecord {
		return store.ActionRecord{Action: store.ActionRun, Status: store.ActionFailed, Error: reason}
	}
	if a := run(neverRanReason(15 * time.Second)); !ActionNeverRan(a) || ActionResultUnknown(a) || ActionMayStillRun(a) || ActionStoppedEarly(a) {
		t.Errorf("a never ran action is told as %+v", a)
	}
	for name, a := range map[string]store.ActionRecord{
		"unconfirmed":    run(notStartedReason(15 * time.Second)),
		"timed out":      run(timedOutReason(time.Minute, true)),
		"may still run":  run(timedOutReason(time.Minute, false)),
		"stopped early":  run(ReasonRunStopped),
		"another action": {Action: store.ActionRestart, Status: store.ActionFailed, Error: neverRanReason(time.Second)},
		"succeeded":      {Action: store.ActionRun, Status: store.ActionSucceeded, Error: neverRanReason(time.Second)},
	} {
		if ActionNeverRan(a) {
			t.Errorf("%s is told as one that never ran", name)
		}
	}
}

// R74 to R78, R85: Run a command whose wrapper was held at its input, at the end of the wait for a start (A), at the limit
// while the file is followed (B) and at the limit in the wrapper's own exec (C). A proven stop is "never ran"; one that
// isn't keeps the words of before (R77).
func TestRunCommandNeverRan(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		limit   time.Duration // 0: the default
		early   bool
		session int
		left    int
		never   bool
		timed   bool
	}{
		{"A: answered early, the window ended", 0, true, 4321, 0, true, false},
		{"B: answered early, the limit passed while following", 150 * time.Millisecond, true, 4321, 0, true, true},
		{"C: the wrapper's own exec held to the limit", 150 * time.Millisecond, false, 4321, 0, true, true},
		{"A: not proven, something of it left", 0, true, 4321, 1, false, false},
		{"A: no session to stop", 0, true, 0, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newActionLab(t)
			l.svc.deployer.Timing.UnansweredWaits = []time.Duration{time.Second}
			l.svc.deployer.Timing.StopGrace = time.Millisecond
			if tc.limit != 0 {
				l.svc.commandTimeout = tc.limit
			}
			heldAtInput(l.nomad, tc.session, tc.early, tc.left, 0)
			res, err := l.svc.RunCommand(ctx, "whoami", "c1", []string{"echo", neverRanSentinel}, app.TriggerConsole)
			if err != nil {
				t.Fatal(err)
			}
			if n := wrapperExecs(l.nomad); n != 1 {
				t.Errorf("the command was tried %d times, want once", n)
			}
			acts, _ := l.svc.ListActions(ctx, "whoami", 1)
			if len(acts) != 1 {
				t.Fatalf("actions = %+v", acts)
			}
			a := acts[0]
			if strings.Contains(a.Error, neverRanSentinel) || strings.Contains(a.Program, neverRanSentinel) {
				t.Errorf("the action holds what the command was asked: %+v", a)
			}
			if !tc.never {
				// R77: today's words.
				if res.NeverRan || res.Unconfirmed != deploy.UnconfirmedNotStarted || res.ExitCode != nil || ActionNeverRan(a) ||
					!ActionResultUnknown(a) || a.Status != store.ActionFailed {
					t.Errorf("result = %+v, action = %+v; want the words of an unconfirmed result", res, a)
				}
				return
			}
			// R85: never ran, stopped, no exit code, no unconfirmed; timed out when the limit passed first.
			if !res.NeverRan || !res.Stopped || res.TimedOut != tc.timed || res.ExitCode != nil || res.Unconfirmed != "" || res.OutputLost ||
				res.FailedToStart || res.Stdout != "" || res.Stderr != "" || res.Waited <= 0 {
				t.Errorf("result = %+v; want never ran, stopped, timed out %v", res, tc.timed)
			}
			// R78: stored failed, with the reason, before any timed out words.
			if a.Status != store.ActionFailed || a.ExitCode != nil || a.Error != wantNeverRan || !ActionNeverRan(a) ||
				ActionResultUnknown(a) || ActionMayStillRun(a) || ActionStoppedEarly(a) {
				t.Errorf("action = %+v; want failed, no exit code, %q", a, wantNeverRan)
			}
			if strings.Contains(a.Error, "timed out") {
				t.Errorf("the reason names the limit: %q", a.Error)
			}
		})
	}
}

// R84: a never-ran result of a request that was cancelled keeps the cancel words: nobody reads the answer.
func TestRunCommandNeverRanCancelledKeepsTheCancelWords(t *testing.T) {
	l := newActionLab(t)
	heldAtInput(l.nomad, 4321, false, 0, 0)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	res, err := l.svc.RunCommand(ctx, "whoami", "c1", []string{"sleep", "99"}, app.TriggerConsole)
	if !errors.Is(err, context.Canceled) || res.NeverRan {
		t.Fatalf("result = %+v, err = %v; want the cancel's error and no answer", res, err)
	}
	acts, _ := l.svc.ListActions(context.Background(), "whoami", 1)
	if len(acts) != 1 || acts[0].Error != ReasonRequestClosed || !ActionStoppedEarly(acts[0]) || ActionNeverRan(acts[0]) {
		t.Errorf("actions = %+v; want failed with %q, stopped early", acts, ReasonRequestClosed)
	}
}

// R80 to R82: a schedule run in a copy whose command was never delivered could not start, with no exit code and its words,
// never stopped at the limit; the copy's own row says it never ran; it opens "schedule_failed" and says "Couldn't start.".
func TestCopyRunNeverRan(t *testing.T) {
	t.Run("one copy, the window ended", func(t *testing.T) {
		l := newCopyLab(t)
		l.svc.deployer.Timing.UnansweredWaits = []time.Duration{time.Second}
		heldAtInput(l.nomad, 4321, true, 0, 0)
		row := l.waitSettled(l.runNow(l.createCopy("purge", false, "sleep", "99").ID).ID)
		if row.Status != store.RunCouldNotStart || row.ExitCode != nil || row.Error != wantNeverRanRun1 {
			t.Errorf("row = %s exit %v %q; want could_not_start, no exit code, %q", row.Status, row.ExitCode, row.Error, wantNeverRanRun1)
		}
		if n := wrapperExecs(l.nomad); n != 1 {
			t.Errorf("the command was tried %d times, want once", n)
		}
		var rows int
		for _, a := range l.actions() {
			if ActionNeverRan(a) {
				rows++
				if a.Error != wantNeverRan || a.ExitCode != nil {
					t.Errorf("copy's row = %+v", a)
				}
			}
		}
		if rows != 1 {
			t.Errorf("%d rows say the command never ran, want 1: %+v", rows, l.actions())
		}
		// R81: needs-you and the notification, with today's could_not_start words.
		items := attentionKinds(t, l.svc, AttentionScheduleFailed)
		if len(items) != 1 || items[0].ExitCode != nil || items[0].Detail != "Couldn't start." {
			t.Fatalf("attention = %+v", items)
		}
		ev := problemEvent(items[0], "https://caravana.example.com", time.Now())
		if strings.Contains(ev.Title, "(exit") || strings.Contains(ev.Title, "never ran") || strings.Contains(ev.Text, "never ran") ||
			ev.Title != "whoami: purge failed" || ev.Detail != "Couldn't start." {
			t.Errorf("notification = %q / %q / %q", ev.Title, ev.Text, ev.Detail)
		}
	})

	t.Run("several copies name the copy", func(t *testing.T) {
		l := newCopyLab(t)
		l.svc.deployer.Timing.UnansweredWaits = []time.Duration{time.Second}
		heldAtInput(l.nomad, 4321, true, 0, 0)
		row := l.waitSettled(l.runNow(l.createCopy("purge", true, "sleep", "99").ID).ID)
		if row.Status != store.RunCouldNotStart || row.ExitCode != nil || row.Error != wantNeverRanRunC1 {
			t.Errorf("row = %s exit %v %q; want could_not_start, no exit code, %q", row.Status, row.ExitCode, row.Error, wantNeverRanRunC1)
		}
	})

	// R82, R76: the limit passed while the command waited, and what waited for it was stopped and found nothing left: the
	// run couldn't start; it is never "stopped at the limit".
	for _, tc := range []struct {
		name  string
		all   bool
		early bool
		want  string
	}{
		{"the limit passed in the window, one copy", false, true, wantNeverRanRun1},
		{"the limit passed in the wrapper's own exec", false, false, wantNeverRanRun1},
		{"the limit passed in the first of two copies", true, true, wantNeverRanRunC1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newCopyLab(t)
			l.svc.SetScheduleLimitForTests(200 * time.Millisecond)
			l.svc.deployer.Timing.UnansweredWaits = []time.Duration{time.Second}
			heldAtInput(l.nomad, 4321, tc.early, 0, 0)
			row := l.waitSettled(l.runNow(l.createCopy("purge", tc.all, "sleep", "99").ID).ID)
			if row.Status != store.RunCouldNotStart || row.ExitCode != nil || row.Error != tc.want {
				t.Errorf("row = %s exit %v %q; want could_not_start, no exit code, %q", row.Status, row.ExitCode, row.Error, tc.want)
			}
			if strings.Contains(row.Error, "stopped after") || row.Status == store.RunStoppedAtLimit {
				t.Errorf("the run is called stopped at the limit: %+v", row)
			}
			var never int
			for _, a := range l.actions() {
				if ActionNeverRan(a) {
					never++
				}
				if strings.HasPrefix(a.Error, timedOutWords) {
					t.Errorf("a row says timed out: %+v", a)
				}
			}
			if never != 1 {
				t.Errorf("%d rows say the command never ran, want 1: %+v", never, l.actions())
			}
		})
	}

	// The limit passes while the stop of the first copy's waiting wrapper runs: the result is NeverRan and TimedOut, and the
	// run still couldn't start, with the first copy's words, without running the second copy.
	t.Run("the limit passed during the stop of the first copy", func(t *testing.T) {
		l := newCopyLab(t)
		l.svc.SetScheduleLimitForTests(250 * time.Millisecond)
		l.svc.deployer.Timing.UnansweredWaits = []time.Duration{100 * time.Millisecond}
		heldAtInput(l.nomad, 4321, true, 0, 400*time.Millisecond)
		row := l.waitSettled(l.runNow(l.createCopy("purge", true, "sleep", "99").ID).ID)
		if row.Status != store.RunCouldNotStart || row.ExitCode != nil || row.Error != wantNeverRanRunC1 {
			t.Errorf("row = %s exit %v %q; want could_not_start with the first copy's words", row.Status, row.ExitCode, row.Error)
		}
		if n := wrapperExecs(l.nomad); n != 1 {
			t.Errorf("%d commands were tried, want 1: the limit passed before the second copy", n)
		}
	})

	// A proof that fails keeps today's words: a run in a copy that couldn't be proven stopped is "failed", saying so.
	t.Run("not proven keeps the words of an unconfirmed result", func(t *testing.T) {
		l := newCopyLab(t)
		l.svc.deployer.Timing.UnansweredWaits = []time.Duration{time.Second}
		l.svc.deployer.Timing.StopGrace = time.Millisecond // the stop rounds find something left every time
		heldAtInput(l.nomad, 4321, true, 1, 0)
		row := l.waitSettled(l.runNow(l.createCopy("purge", false, "sleep", "99").ID).ID)
		if row.Status != store.RunFailed || row.ExitCode != nil || row.Error != "its result couldn't be confirmed: "+NotStartedWords(time.Second) {
			t.Errorf("row = %s exit %v %q; want failed with the unconfirmed words", row.Status, row.ExitCode, row.Error)
		}
		for _, a := range l.actions() {
			if ActionNeverRan(a) {
				t.Errorf("a row says the command never ran: %+v", a)
			}
		}
	})
}

// R83: Live activity says it as it was, failed.
func TestActivityOfACommandThatNeverRan(t *testing.T) {
	row := store.ActivityRow{Label: store.ActionRun, Status: store.ActionFailed, Program: "php", Trigger: "console",
		Error: neverRanReason(15 * time.Second)}
	kind, status, p := actionWords(row, []TextPart{{Text: "whoami"}})
	if kind != ActivityCommand || status != ActivityFailed || textOf(p) != "php never ran in whoami from the console." {
		t.Errorf("activity = %s %s %q", kind, status, textOf(p))
	}
	if !p[0].Mono {
		t.Errorf("the program is not in mono: %+v", p)
	}
	for trigger, how := range map[string]string{"manual": "through the API", "schedule": "on a schedule"} {
		row.Trigger = trigger
		if _, status, p := actionWords(row, []TextPart{{Text: "whoami"}}); status != ActivityFailed || !strings.HasSuffix(textOf(p), " "+how+".") ||
			!strings.HasPrefix(textOf(p), "php never ran in whoami ") {
			t.Errorf("%s: %s %q", trigger, status, textOf(p))
		}
	}
	// Not another action, not another reason.
	row.Trigger, row.Label = "console", store.ActionRestart
	if _, _, p := actionWords(row, []TextPart{{Text: "whoami"}}); strings.Contains(textOf(p), "never ran") {
		t.Errorf("a restart says %q", textOf(p))
	}
}
