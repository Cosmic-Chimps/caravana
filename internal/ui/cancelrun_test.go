package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// R54, R55, R56, R65, R67: the run page and the row say a command Caravana ended in the words the service stored, as a
// sentence, with the copy's short ID in mono; none of them is "Stopped by you".
func TestRunSentenceOfAnEndedCommand(t *testing.T) {
	now := time.Now()
	sc := service.Schedule{Name: "slow", Target: service.TargetCopy}
	unproven := "Caravana couldn't confirm that it stopped"
	for _, tc := range []struct {
		name, stored, want string
		short              string // the copy ID drawn in mono, "" for none
	}{
		{"R54", "the run was stopped, but its command may still be running: " + unproven,
			"The run was stopped, but its command may still be running: Caravana couldn't confirm that it stopped.", ""},
		{"R55", "the app was stopped, but its command may still be running: " + unproven,
			"The app was stopped, but its command may still be running: Caravana couldn't confirm that it stopped.", ""},
		{"R56", "the run was stopped, but its command in copy abcd1234 may still be running: " + unproven,
			"The run was stopped, but its command in copy abcd1234 may still be running: Caravana couldn't confirm that it stopped.", "abcd1234"},
		{"R65 proven", "the run ended when Caravana stopped", "The run ended when Caravana stopped.", ""},
		{"R65 not proven", "the run ended when Caravana stopped, but its command may still be running: " + unproven,
			"The run ended when Caravana stopped, but its command may still be running: Caravana couldn't confirm that it stopped.", ""},
		{"R65 not proven, several copies", "the run ended when Caravana stopped, but its command in copy abcd1234 may still be running: " + unproven,
			"The run ended when Caravana stopped, but its command in copy abcd1234 may still be running: Caravana couldn't confirm that it stopped.", "abcd1234"},
		{"R67", "lost while Caravana was restarting, and its command may still be running: " + unproven,
			"Lost while Caravana was restarting, and its command may still be running: Caravana couldn't confirm that it stopped.", ""},
		{"a run with a job keeps its words", "lost while Caravana was restarting", "Lost while Caravana was restarting.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := runSentence(now, sc, service.ScheduleRun{Status: store.RunFailed, Error: tc.stored})
			if s.String() != tc.want {
				t.Errorf("sentence = %q, want %q", s.String(), tc.want)
			}
			if strings.Contains(s.String(), "Stopped by you") {
				t.Errorf("a failed run says it was stopped by you: %q", s.String())
			}
			var mono string
			for _, p := range s {
				if p.Mono {
					mono = p.Text
				}
			}
			if mono != tc.short {
				t.Errorf("mono = %q, want %q", mono, tc.short)
			}
		})
	}
	// R52, R53 are unchanged.
	if got := runSentence(now, sc, service.ScheduleRun{Status: store.RunStopped, Error: "stopped by the owner"}).String(); got != "Stopped by you." {
		t.Errorf("R52 = %q", got)
	}
	if got := runSentence(now, sc, service.ScheduleRun{Status: store.RunStopped, Error: "the app was stopped"}).String(); got != "Stopped: the app was stopped." {
		t.Errorf("R53 = %q", got)
	}
}

// R58, R59: a run whose command is being stopped reads "Stopping." and offers no Stop; Stop this run's confirmation says
// what happens to a command in a running copy, and keeps its old words for a new copy's run.
func TestStoppingRunAndTheStopConfirmation(t *testing.T) {
	ctx := context.Background()
	e := schedEnv(t)
	copySched, err := e.Svc.CreateSchedule(ctx, service.NewSchedule{App: "whoami", Name: "slow", Command: []string{"sleep", "100"},
		Cron: "0 3 * * *", Target: service.TargetCopy})
	if err != nil {
		t.Fatal(err)
	}
	freshSched := e.schedule(t, "blog", "nightly", "0 4 * * *", "echo", "hi")
	open := func(id string, sc service.Schedule, target string) {
		t.Helper()
		rec := store.ScheduleRunRecord{ID: id, ScheduleID: sc.ID, AppID: sc.App, Service: sc.Service, Trigger: service.RunTriggerOwner,
			Command: sc.Command, Target: target, Status: store.RunRunning, StartedAt: time.Now().UTC().Add(-time.Minute)}
		if target == store.TargetCopy {
			rec.Copies = []string{"c1"}
		}
		if err := e.Store.InsertRun(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	open("rcopy", copySched, store.TargetCopy)
	open("rfresh", freshSched, store.TargetFresh)

	const wantCopy = "Caravana stops its command in the copy, with every process it started. The run counts as stopped by you, or as failed if Caravana can't confirm that the command stopped."
	const wantFresh = "The run is stopped and counted as stopped by you."
	page := e.pageOf(t, "/schedules")
	for _, tc := range []struct {
		id, want, notWant string
	}{{copySched.ID, wantCopy, wantFresh}, {freshSched.ID, wantFresh, wantCopy}} {
		row := text(rowOf(page, tc.id))
		if !strings.Contains(row, "Stop this run") || !strings.Contains(row, tc.want) || strings.Contains(row, tc.notWant) || strings.Contains(row, "Stopping.") {
			t.Errorf("the row of %s:\n%s", tc.id, row)
		}
	}

	// Caravana is stopping the command: the stop reason is written, the run isn't settled.
	if err := e.Store.SetRunStopIntent(ctx, "rcopy", "owner", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	row := rowOf(e.pageOf(t, "/schedules"), copySched.ID)
	if got := text(row); !strings.Contains(got, "Stopping.") || strings.Contains(got, "Stop this run") || strings.Contains(got, "Running for") {
		t.Errorf("the row of a run being stopped:\n%s", got)
	}
	if !strings.Contains(row, "cv-mark-rolling") {
		t.Errorf("the row lost its rolling mark:\n%s", row)
	}
	run := e.pageOf(t, "/schedules/"+copySched.ID+"/runs/rcopy")
	if got := text(run); !strings.Contains(got, "Stopping.") || strings.Contains(got, "Stop this run") {
		t.Errorf("the run page of a run being stopped:\n%s", got)
	}
}

// R60, R61, R62, R63, R66: the app's recent actions draw a command Caravana proved stopped as an idle "stopped", with the
// cause in sans and no failed chip; one it couldn't confirm is failed, saying the command may still be running.
func TestActionRowOfACommandEndedEarly(t *testing.T) {
	now := time.Now()
	run := func(reason string) store.ActionRecord {
		return store.ActionRecord{Action: store.ActionRun, Status: store.ActionFailed, Program: "sleep", Error: reason}
	}
	for _, tc := range []struct{ stored, want string }{
		{service.ReasonRunStopped, "Its run was stopped."},
		{service.ReasonScheduleRemoved, "Its schedule was removed."},
		{service.ReasonAppStopped, "The app was stopped."},
		{service.ReasonCaravanaStopped, "Caravana stopped."},
		{service.ReasonRequestClosed, "The request was closed before it finished."},
	} {
		row := actionRowOf(now, run(tc.stored))
		if row.Status != (statusView{"idle", "stopped"}) || row.Error != tc.want || !row.ErrorProse {
			t.Errorf("%q = %+v; want an idle \"stopped\" with %q in sans", tc.stored, row, tc.want)
		}
		unproven := actionRowOf(now, run(tc.stored+", and the command may still be running"))
		if unproven.Status != (statusView{"failed", "failed"}) || unproven.Error != strings.TrimSuffix(tc.want, ".")+", and the command may still be running." || !unproven.ErrorProse {
			t.Errorf("%q not proven = %+v", tc.stored, unproven)
		}
	}
	// R68: a command a crash left running.
	if row := actionRowOf(now, run("Caravana restarted during it, and the command may still be running")); row.Status != (statusView{"failed", "failed"}) || !row.ErrorProse {
		t.Errorf("a crash = %+v", row)
	}
	// The same words on an action that isn't a command, or a plain failure, make no such row.
	other := run(service.ReasonRunStopped)
	other.Action = store.ActionRestart
	if row := actionRowOf(now, other); row.Status.Word != "failed" || row.ErrorProse {
		t.Errorf("a restart = %+v", row)
	}
}
