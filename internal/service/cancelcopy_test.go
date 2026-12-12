package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// cancelUnproven is what every not proven sentence ends with (R54).
const cancelUnproven = ": Caravana couldn't confirm that it stopped"

// scriptCancel scripts the copies of a test of a cancel (b44w): the wrapped command is held open, as one that
// keeps running after its exec is cancelled, in each copy hold says so (the others end at once, exit 0). session is
// what the wrapper marks (0: none, so nothing proves a stop). A stop exec waits for release when it isn't nil, and
// finds no process of the run left.
func scriptCancel(nomad *deploytest.Nomad, session int, hold func(copyID string) bool, release <-chan struct{}) {
	nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
		if nomadjob.IsStopArgs(req.Command) {
			if release != nil {
				<-release
			}
			return deploytest.ExecReply{Stdout: fmt.Sprintf("caravana-stop %s %s 0\n", req.Command[5], req.Command[7])}
		}
		_, try, ok := deploytest.UnwrapCommand(req)
		if !ok {
			return deploytest.ExecReply{}
		}
		started := "caravana-started " + strconv.Itoa(try) + "\n"
		if !hold(req.Copy) {
			return deploytest.ExecReply{Stderr: started}
		}
		text := started
		if session != 0 {
			text = "caravana-session " + strconv.Itoa(try) + " " + strconv.Itoa(session) + "\n" + text
		}
		nomad.WriteAllocFile(req.Copy, req.Command[4], text)
		return deploytest.ExecReply{Stderr: started, Hold: true}
	})
}

func everyCopy(string) bool { return true }

// failedActions are the action rows of the app that ended failed.
func failedActions(l *copyLab) []store.ActionRecord {
	var out []store.ActionRecord
	for _, a := range l.actions() {
		if a.Status == store.ActionFailed {
			out = append(out, a)
		}
	}
	return out
}

// R52–R57, R60, R61, R65, R66, R73: what a run in a running copy is settled with, and what the copy's row says, for
// each way its command is ended before its limit, whether Caravana could prove it stopped or not.
func TestCancelledCopyRun(t *testing.T) {
	ctx := context.Background()
	const (
		mayRun1 = "the run was stopped, but its command may still be running" + cancelUnproven
		mayRun2 = "the run was stopped, but its command in copy c2 may still be running" + cancelUnproven
	)
	for _, tc := range []struct {
		name string
		// how is owner (Stop), app (the app's stop: Nomad ends its copies, R53), appRuns (only its runs are
		// ended, the copy outlives the stop, R55), removed or process.
		how        string
		all        bool
		session    int
		wantStatus string // "" when the run's row went with its schedule
		wantError  string
		wantAction string
		proven     bool
	}{
		{"R52 Stop, proven", "owner", false, 4321, store.RunStopped, "stopped by the owner", "its run was stopped", true},
		{"R54 Stop, not proven", "owner", false, 0, store.RunFailed, mayRun1, "its run was stopped, and the command may still be running", false},
		{"R56 Stop, not proven, several copies", "owner", true, 0, store.RunFailed, mayRun2, "its run was stopped, and the command may still be running", false},
		{"R52 Stop, proven, several copies", "owner", true, 4321, store.RunStopped, "stopped by the owner", "its run was stopped", true},
		{"R53 app stopped, proven", "app", false, 4321, store.RunStopped, "the app was stopped", "the app was stopped", true},
		{"R53 app stopped, the copy ended with it", "app", false, 0, store.RunStopped, "the app was stopped", "the app was stopped", true},
		{"R55 app stopped, the copy outlived the stop", "appRuns", false, 0, store.RunFailed, "the app was stopped, but its command may still be running" + cancelUnproven,
			"the app was stopped, and the command may still be running", false},
		{"R60 schedule removed, proven", "removed", false, 4321, "", "", "its schedule was removed", true},
		{"R61 schedule removed, not proven", "removed", false, 0, "", "", "its schedule was removed, and the command may still be running", false},
		{"R65, R66 Caravana stopped, proven", "process", false, 4321, store.RunFailed, "the run ended when Caravana stopped", "Caravana stopped", true},
		{"R65, R66 Caravana stopped, not proven", "process", false, 0, store.RunFailed, "the run ended when Caravana stopped, but its command may still be running" + cancelUnproven,
			"Caravana stopped, and the command may still be running", false},
		{"R65, R56 Caravana stopped, not proven, several copies", "process", true, 0, store.RunFailed,
			"the run ended when Caravana stopped, but its command in copy c2 may still be running" + cancelUnproven,
			"Caravana stopped, and the command may still be running", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newCopyLab(t)
			// With every copy, c1's command ends at once and c2's is the one going.
			scriptCancel(l.nomad, tc.session, func(id string) bool { return !tc.all || id == "c2" }, nil)
			sc := l.createCopy("slow", tc.all, "sleep", "100")
			r := l.runNow(sc.ID)
			l.waitExecs(1 + btoi(tc.all))
			l.waitActions(1 + btoi(tc.all))

			switch tc.how {
			case "owner":
				if _, err := l.svc.StopScheduleRun(ctx, sc.ID, r.ID); err != nil {
					t.Fatal(err)
				}
			case "app":
				if _, err := l.svc.StopApp(ctx, "whoami", app.TriggerManual); err != nil {
					t.Fatal(err)
				}
			case "appRuns":
				if err := l.svc.stopAppRuns(ctx, "whoami"); err != nil {
					t.Fatal(err)
				}
			case "removed":
				if err := l.svc.DeleteSchedule(ctx, sc.ID); err != nil {
					t.Fatal(err)
				}
			case "process":
				endProcess(l.svc)
				l.svc.Wait() // settles the run itself, before it returns (R65)
			}
			waitFor(t, "the run's goroutine to end", func() bool { return l.goingCopyRuns() == 0 })

			if tc.wantStatus == "" {
				if _, err := l.store.GetRun(ctx, r.ID); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("the run's row went with its schedule: GetRun = %v", err)
				}
			} else {
				row := l.stored(r.ID)
				if row.Status != tc.wantStatus || row.Error != tc.wantError || row.ExitCode != nil || row.FinishedAt == nil {
					t.Errorf("row = %s %q exit %v; want %s %q", row.Status, row.Error, row.ExitCode, tc.wantStatus, tc.wantError)
				}
				if !tc.proven && (row.Status == store.RunStopped || strings.Contains(row.Error, "by the owner")) {
					t.Errorf("a stop Caravana couldn't confirm is %s %q: never \"stopped by you\"", row.Status, row.Error)
				}
				if tc.how == "process" && row.StopReason != "" {
					t.Errorf("Caravana ending wrote the stop reason %q", row.StopReason)
				}
			}

			failed := failedActions(l)
			if len(failed) != 1 {
				t.Fatalf("%d failed action rows, want the one of the cancelled copy: %+v", len(failed), l.actions())
			}
			if a := failed[0]; a.Error != tc.wantAction || ActionStoppedEarly(a) != tc.proven || ActionMayStillRun(a) == tc.proven ||
				a.ExitCode != nil {
				t.Errorf("action = %q (stopped early %v, may still run %v); want %q, proven %v",
					a.Error, ActionStoppedEarly(a), ActionMayStillRun(a), tc.wantAction, tc.proven)
			}

			// A run that is stopped, or whose schedule is gone, raises nothing; a failed one is a failed run like any (R54, R65).
			items := attentionKinds(t, l.svc, AttentionScheduleFailed)
			switch {
			case tc.wantStatus == store.RunFailed:
				if len(items) != 1 || items[0].ExitCode != nil || items[0].Detail != strings.ToUpper(tc.wantError[:1])+tc.wantError[1:]+"." {
					t.Fatalf("needs-you = %+v; want one with %q", items, tc.wantError)
				}
				if ev := problemEvent(items[0], "https://caravana.example.com", time.Now()); strings.Contains(ev.Title, "(exit") {
					t.Errorf("notification title = %q", ev.Title)
				}
			case len(items) != 0:
				t.Errorf("a run that was stopped raised %+v", items)
			}
		})
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// waitActions waits for n action rows to be written.
func (l *copyLab) waitActions(n int) {
	l.t.Helper()
	waitFor(l.t, "the action rows", func() bool { return len(l.actions()) >= n })
}

// R58: while Caravana stops the command (the stop reason is written, the run isn't settled), the run is Stopping, and
// it is only stopped once the stop is proven.
func TestStoppingCopyRun(t *testing.T) {
	ctx := context.Background()
	l := newCopyLab(t)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	scriptCancel(l.nomad, 4321, everyCopy, release)
	sc := l.createCopy("slow", false, "sleep", "100")
	r := l.runNow(sc.ID)
	if r.Stopping {
		t.Error("a run that goes is Stopping")
	}
	l.waitExecs(1)
	got, err := l.svc.StopScheduleRun(ctx, sc.ID, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.RunRunning || !got.Stopping {
		t.Errorf("after Stop = %s, stopping %v; want running and stopping", got.Status, got.Stopping)
	}
	waitFor(t, "the stop exec to reach Nomad", func() bool { return len(stops(l.nomad)) > 0 })
	if now, err := l.svc.GetScheduleRun(ctx, sc.ID, r.ID); err != nil || now.Status != store.RunRunning || !now.Stopping {
		t.Errorf("while its command is stopped: %+v, %v", now, err)
	}
	close(release)
	row := l.waitSettled(r.ID)
	if row.Status != store.RunStopped {
		t.Fatalf("row = %s %q", row.Status, row.Error)
	}
	if done, err := l.svc.GetScheduleRun(ctx, sc.ID, r.ID); err != nil || done.Stopping {
		t.Errorf("a settled run is Stopping: %+v, %v", done, err)
	}
}

// stops lists the stop execs the fake got.
func stops(nomad *deploytest.Nomad) []string {
	var out []string
	for _, req := range nomad.Execs() {
		if nomadjob.IsStopArgs(req.Command) {
			out = append(out, req.Command[8])
		}
	}
	return out
}

// R65: a run that ends the process while its command is held is settled by the goroutine before Wait returns, and
// the next process has nothing left to settle (R67 is for a crash).
func TestWaitSettlesACopyRun(t *testing.T) {
	l := newCopyLab(t)
	scriptCancel(l.nomad, 4321, everyCopy, nil)
	r := l.runNow(l.createCopy("slow", false, "sleep", "100").ID)
	l.waitExecs(1)
	l.waitActions(1)
	endProcess(l.svc)
	l.svc.Wait()
	if row := l.stored(r.ID); row.Open() || row.Error != "the run ended when Caravana stopped" {
		t.Errorf("after Wait the run is %s %q", row.Status, row.Error)
	}
	if n := len(stops(l.nomad)); n == 0 {
		t.Error("Caravana ended without stopping the command")
	}
}

// R68: an action a crash left running says its command may still be running when it is a command, and keeps its words
// when it is anything else. A restart's words are unchanged.
func TestInterruptedCommandsAreSettledAtStart(t *testing.T) {
	ctx := context.Background()
	l := newActionLab(t)
	for _, a := range []store.ActionRecord{
		{ID: "act_run", AppID: "whoami", Action: store.ActionRun, Trigger: "console", Status: store.ActionRunning, StartedAt: time.Now().Add(-time.Minute)},
		{ID: "act_restart", AppID: "whoami", Action: store.ActionRestart, Trigger: "console", Status: store.ActionRunning, StartedAt: time.Now().Add(-time.Minute)},
	} {
		if err := l.store.InsertAction(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	startService(t, l.store, l.registry, l.nomad, l.secrets)
	acts, err := l.store.ListActions(ctx, "whoami", 5)
	if err != nil || len(acts) != 2 {
		t.Fatalf("actions = %+v, %v", acts, err)
	}
	for _, a := range acts {
		switch a.ID {
		case "act_run":
			if a.Status != store.ActionFailed || a.Error != "Caravana restarted during it, and the command may still be running" || !ActionMayStillRun(a) {
				t.Errorf("command = %+v", a)
			}
		case "act_restart":
			if a.Status != store.ActionFailed || a.Error != "Caravana restarted during it" || ActionMayStillRun(a) {
				t.Errorf("restart = %+v", a)
			}
		}
	}
}

// R62, R63, R64: Run a command whose request ends before the command does.
func TestRunCommandRequestEnds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		session int
		// stopping cancels the request as the server does when Caravana shuts down.
		stopping bool
		want     string
		proven   bool
	}{
		{"R62 closed, proven", 4321, false, "the request was closed before it finished", true},
		{"R63 closed, not proven", 0, false, "the request was closed before it finished, and the command may still be running", false},
		{"R64, R66 Caravana stopping, proven", 4321, true, "Caravana stopped", true},
		{"R64, R66 Caravana stopping, not proven", 0, true, "Caravana stopped, and the command may still be running", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newActionLab(t)
			scriptCancel(l.nomad, tc.session, everyCopy, nil)
			rctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			done := make(chan error, 1)
			var res CommandResult
			go func() {
				var err error
				res, err = l.svc.RunCommand(rctx, "whoami", "c1", []string{"sleep", "99"}, app.TriggerConsole)
				done <- err
			}()
			waitFor(t, "the command to reach Nomad", func() bool { return len(l.nomad.Execs()) >= 1 })
			if tc.stopping {
				cancel(ErrStopping)
			} else {
				cancel(nil)
			}
			err := <-done
			if !errors.Is(err, context.Canceled) || res.ExitCode != nil || res.Stdout != "" || res.TimedOut {
				t.Fatalf("RunCommand = %+v, %v; want an error wrapping context.Canceled", res, err)
			}
			// Caravana stopping also says ErrStopping, which the API and the console answer 503; a client that
			// went away does not.
			if got := errors.Is(err, ErrStopping); got != tc.stopping {
				t.Errorf("errors.Is(err, ErrStopping) = %v, want %v", got, tc.stopping)
			}
			acts, _ := l.svc.ListActions(context.Background(), "whoami", 1)
			if len(acts) != 1 || acts[0].Status != store.ActionFailed || acts[0].Error != tc.want ||
				ActionStoppedEarly(acts[0]) != tc.proven || ActionMayStillRun(acts[0]) == tc.proven {
				t.Errorf("action = %+v; want failed with %q", acts, tc.want)
			}
			if n := len(l.nomad.Commands()); n != 1+len(stops(l.nomad)) {
				t.Errorf("%d execs: the command ran more than once", len(l.nomad.Execs()))
			}
		})
	}
}

// R64: a Run a command in flight when Caravana stops gets its stop done before Wait returns, and one that comes
// after Wait began is refused.
func TestWaitWaitsForARunningCommand(t *testing.T) {
	l := newActionLab(t)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	scriptCancel(l.nomad, 4321, everyCopy, release)
	rctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	runDone := make(chan error, 1)
	go func() {
		_, err := l.svc.RunCommand(rctx, "whoami", "c1", []string{"sleep", "99"}, app.TriggerConsole)
		runDone <- err
	}()
	waitFor(t, "the command to reach Nomad", func() bool { return len(l.nomad.Execs()) >= 1 })

	// What cmd/caravana does: the requests end first, then the service's context.
	cancel(ErrStopping)
	endProcess(l.svc)
	var waited atomic.Bool
	waitReturned := make(chan struct{})
	go func() {
		l.svc.Wait()
		waited.Store(true)
		close(waitReturned)
	}()
	waitFor(t, "the stop exec to reach Nomad", func() bool { return len(stops(l.nomad)) > 0 })
	// Wait has begun (it is held by the command's stop), and refuses a command that arrives now.
	waitFor(t, "Wait to refuse a new command", func() bool {
		_, err := l.svc.RunCommand(context.Background(), "whoami", "c2", []string{"true"}, app.TriggerConsole)
		return errors.Is(err, ErrStopping)
	})
	if waited.Load() {
		t.Fatal("Wait returned before the command's stop finished")
	}
	close(release)
	select {
	case <-waitReturned:
	case <-time.After(10 * time.Second):
		t.Fatal("Wait didn't return after the stop")
	}
	if err := <-runDone; !errors.Is(err, context.Canceled) {
		t.Errorf("RunCommand = %v", err)
	}
	acts, _ := l.svc.ListActions(context.Background(), "whoami", 5)
	var found bool
	for _, a := range acts {
		if a.Error == ReasonCaravanaStopped {
			found = true
		}
	}
	if !found {
		t.Errorf("no action says %q: %+v", ReasonCaravanaStopped, acts)
	}
}

// R60–R63, R66, R68: the predicates and the sentences of the Live activity for each reason.
func TestEndedEarlyPredicatesAndWords(t *testing.T) {
	text := func(p []TextPart) string {
		var b strings.Builder
		for _, part := range p {
			b.WriteString(part.Text)
		}
		return b.String()
	}
	run := func(reason string) store.ActionRecord {
		return store.ActionRecord{Action: store.ActionRun, Status: store.ActionFailed, Error: reason}
	}
	for _, cause := range []string{ReasonRunStopped, ReasonScheduleRemoved, ReasonAppStopped, ReasonCaravanaStopped, ReasonRequestClosed} {
		if !ActionStoppedEarly(run(cause)) || ActionMayStillRun(run(cause)) {
			t.Errorf("%q: stopped early %v, may still run %v", cause, ActionStoppedEarly(run(cause)), ActionMayStillRun(run(cause)))
		}
		unproven := cancelReason(cause, false)
		if ActionStoppedEarly(run(unproven)) || !ActionMayStillRun(run(unproven)) {
			t.Errorf("%q: stopped early %v, may still run %v", unproven, ActionStoppedEarly(run(unproven)), ActionMayStillRun(run(unproven)))
		}
	}
	for name, a := range map[string]store.ActionRecord{
		"a restart's words":       {Action: store.ActionRestart, Status: store.ActionFailed, Error: restartedDuring},
		"a stop's cause":          {Action: store.ActionStop, Status: store.ActionFailed, Error: ReasonAppStopped},
		"a success":               {Action: store.ActionRun, Status: store.ActionSucceeded, Error: ReasonRunStopped},
		"another command failure": run("failed to start"),
		"unconfirmed":             run(notStartedReason(15 * time.Second)),
	} {
		if ActionStoppedEarly(a) || ActionMayStillRun(a) {
			t.Errorf("%s: stopped early %v, may still run %v", name, ActionStoppedEarly(a), ActionMayStillRun(a))
		}
	}
	if !ActionMayStillRun(run(restartedDuringCommand)) {
		t.Error("a command a crash left running isn't told")
	}

	for _, tc := range []struct {
		trigger, reason, status, want string
	}{
		{"schedule", ReasonRunStopped, ActivityIdle, "php was stopped in whoami on a schedule."},
		{"console", ReasonRequestClosed, ActivityIdle, "php was stopped in whoami from the console."},
		{"manual", ReasonRequestClosed, ActivityIdle, "php was stopped in whoami through the API."},
		{"console", ReasonCaravanaStopped, ActivityIdle, "php was stopped in whoami from the console."},
		{"schedule", cancelReason(ReasonRunStopped, false), ActivityFailed, "php didn't finish in whoami on a schedule and may still be running."},
		{"console", cancelReason(ReasonRequestClosed, false), ActivityFailed, "php didn't finish in whoami from the console and may still be running."},
		{"manual", restartedDuringCommand, ActivityFailed, "php didn't finish in whoami through the API and may still be running."},
	} {
		row := store.ActivityRow{Label: store.ActionRun, Status: store.ActionFailed, Program: "php", Trigger: tc.trigger, Error: tc.reason}
		kind, status, p := actionWords(row, []TextPart{{Text: "whoami"}})
		if kind != ActivityCommand || status != tc.status || text(p) != tc.want {
			t.Errorf("%q: %s %s %q; want %s %q", tc.reason, kind, status, text(p), tc.status, tc.want)
		}
	}
}
