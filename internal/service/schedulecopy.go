package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Schedules that run in the running copy (feature 040, spec D3 and D4). A
// schedule with target "copy" runs its command with Nomad's alloc exec in the
// service's task, in the oldest healthy copy (or in every healthy copy, one
// after the other, with allCopies), the way Run a command does (020.5). It
// registers no job, so a service with volumes is no problem: nothing else
// writes to them.
//
// The row of a run is the schedule's usual one, written ahead as starting and
// settled at the end, with the copies it ran in. What the command printed is
// read and dropped at once (research R2 of 020.5: it may hold anything): it is
// never stored, logged, put in an error, a notice, a page or an answer, so
// output_kept stays 0 and GetScheduleRunOutput says ErrOutputNotKept. Each copy
// also gets an app_actions row "run" with the trigger "schedule".
//
// A goroutine does the execs, so the clock's pass doesn't wait for them. The
// run stays in s.starting until it is settled, which keeps the watcher away
// (there is no job to look at), and has a cancel function in s.copyRuns that
// Stop, an app stop and a schedule's removal call after writing why. A process
// that ends takes the execs with it: the watcher of the next one settles the
// run it finds open (settleOrphanCopyRun).

// copyRunLost is the words of a copy run a process left open when it ended. Its command
// went on in the copy unless Caravana stopped it, and no process is left to say whether it
// did. A run with a job has its own words for the same thing (jobRunLost): its job is asked
// about, and Nomad's answer decides.
const copyRunLost = "lost while Caravana was restarting, and its command may still be running: Caravana couldn't confirm that it stopped"

// What a copy run whose exec was cancelled says. runEndedWithCaravana is the proven outcome
// of Caravana stopping; unprovenRunWords makes the others.
const runEndedWithCaravana = "the run ended when Caravana stopped"

// cancelledCopy is the copy a run's cancel found a command going in, and what stopped it.
type cancelledCopy struct {
	copy Copy
	// stopped says Caravana found no process of the command left (deploy.ExecResult.Stopped).
	stopped bool
	// cause is why the exec was cancelled: a stop reason of the run (stopOwner, stopAppStopped,
	// stopScheduleRemoved) or stopCaravana.
	cause string
}

// unprovenRunWords is the error of a run whose command Caravana ended and couldn't confirm
// stopped, for the cause of the cancel (a stop reason, or stopCaravana). shortCopy is the copy
// the command was going in when the run has several, else "".
func unprovenRunWords(cause, shortCopy string) string {
	subject := "the run was stopped"
	switch cause {
	case stopAppStopped:
		subject = "the app was stopped"
	case stopScheduleRemoved:
		subject = "the schedule was removed"
	case stopCaravana:
		subject = runEndedWithCaravana
	}
	command := "its command"
	if shortCopy != "" {
		command += " in copy " + shortCopy
	}
	return subject + ", but " + command + " may still be running: Caravana couldn't confirm that it stopped"
}

// cancelReasonOf is the reason an action's row gives for a cancel's cause.
func cancelReasonOf(cause string) string {
	switch cause {
	case stopOwner:
		return ReasonRunStopped
	case stopScheduleRemoved:
		return ReasonScheduleRemoved
	case stopAppStopped:
		return ReasonAppStopped
	}
	return ReasonCaravanaStopped
}

// cancelCause says why the exec of a copy run was cancelled. The causes are written before
// the cancel (a stop reason on the run), so it is read after the command's stop, from the
// store, with a context of its own: the run's has ended. A run row that is gone went with its
// schedule; one with no stop reason has no one to blame but Caravana ending.
func (s *Service) cancelCause(runID string) string {
	ctx, cancel := context.WithTimeout(context.Background(), s.budget)
	defer cancel()
	r, err := s.store.GetRun(ctx, runID)
	switch {
	case err == nil && r.StopReason != "":
		return r.StopReason
	case errors.Is(err, store.ErrNotFound):
		return stopScheduleRemoved
	}
	return stopCaravana
}

// pickCopies are the copies a run of service goes in: the healthy ones that
// Nomad hasn't told to stop, oldest first (Nomad's create time, then the ID,
// so the order never changes between calls), the first alone unless all is
// true. None is ErrNoRunningCopy.
func pickCopies(copies []Copy, service string, all bool) ([]Copy, error) {
	var live []Copy
	for _, c := range copies {
		if c.Service == service && c.Status == deploy.CopyHealthy && !c.Terminal && !c.Stopping {
			live = append(live, c)
		}
	}
	if len(live) == 0 {
		return nil, fmt.Errorf("service %q has no healthy copy: %w", service, ErrNoRunningCopy)
	}
	slices.SortStableFunc(live, func(a, b Copy) int {
		switch {
		case a.CreatedAt != nil && b.CreatedAt != nil:
			if c := a.CreatedAt.Compare(*b.CreatedAt); c != 0 {
				return c
			}
		case a.CreatedAt != nil: // a copy with a known time comes before one without
			return -1
		case b.CreatedAt != nil:
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	if !all {
		live = live[:1]
	}
	return live, nil
}

// startCopyRun is startRun for a schedule that runs in the running copy: the
// copies are picked, the row is written starting and then running, and a
// goroutine runs the command. It returns the run as it is when the goroutine
// has been started. Without a healthy copy it is ErrNoRunningCopy and nothing
// is written (the clock lets the slot wait, an owner's Run now is refused);
// Nomad being unreachable when the copies are listed is that error, also with
// nothing written. Callers check runBlocker first.
func (s *Service) startCopyRun(ctx context.Context, sched store.ScheduleRecord, trigger string, slot *time.Time) (ScheduleRun, error) {
	listed, err := s.deployer.Copies(ctx, sched.AppID)
	if err != nil {
		return ScheduleRun{}, fmt.Errorf("list copies of %q: %w", sched.AppID, err)
	}
	copies, err := pickCopies(listed, sched.Service, sched.AllCopies)
	if err != nil {
		return ScheduleRun{}, err
	}
	id, err := newID("")
	if err != nil {
		return ScheduleRun{}, err
	}
	run := store.ScheduleRunRecord{ID: id, ScheduleID: sched.ID, AppID: sched.AppID, Service: sched.Service,
		Trigger: trigger, SlotAt: slot, Command: sched.Command, Target: store.TargetCopy,
		Status: store.RunStarting, StartedAt: s.clock.Now().UTC()}
	for _, c := range copies {
		run.Copies = append(run.Copies, c.ID)
	}
	skipped, err := s.claimRun(ctx, sched, &run)
	if err != nil || skipped {
		return runOf(run), err
	}

	// The row says starting: from here the run ends recorded, whatever the
	// caller does, so the goroutine's context is not the caller's.
	bg := s.background()
	if bg == nil {
		bg = context.Background()
	}
	runCtx, cancel := context.WithCancel(bg)
	s.runMu.Lock()
	s.copyRuns[id] = cancel
	s.runMu.Unlock()
	s.schedulesChanged(sched.AppID)

	if err := s.store.SetRunRunning(ctx, id); errors.Is(err, store.ErrNotFound) {
		// The schedule was deleted while the run was being started: no row is
		// left to settle, so nothing runs.
		s.forgetCopyRun(id)
		cancel()
		return ScheduleRun{}, fmt.Errorf("schedule %q: %w", sched.ID, ErrScheduleNotFound)
	} else if err != nil {
		// The command runs; the row says starting until it is settled.
		s.log.Warn("record a schedule's run as running", "run", id, "error", err)
	} else {
		run.Status = store.RunRunning
	}
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		s.execInCopies(runCtx, cancel, run, sched, copies)
	}()
	return runOf(run), nil
}

// copyFailure is the first copy of a run that didn't do well: what the row will
// say if nothing worse (the limit, a stop) happens.
type copyFailure struct {
	status string
	exit   *int
	words  string
}

// execInCopies runs the command in each of copies, one after the other, and
// settles the run. A copy that fails doesn't keep the others from running; the
// first failure is the run's. The run's limit is one deadline for all of them.
// The output is dropped as it arrives.
func (s *Service) execInCopies(ctx context.Context, cancel context.CancelFunc, run store.ScheduleRunRecord, sched store.ScheduleRecord, copies []Copy) {
	defer func() {
		s.forgetCopyRun(run.ID)
		cancel()
	}()

	limit := s.runLimit(sched)
	execCtx, stopTimer := context.WithTimeout(ctx, limit)
	defer stopTimer()

	var first *copyFailure
	// cancelled is the copy whose command the cancel ended: the run is settled by it.
	var cancelled *cancelledCopy
	limitReached := false
	// unconfirmed says the copy before ended with a result Caravana couldn't confirm (an early
	// answer that was followed, or a start never marked), or with a command that never ran: when
	// the limit passed during it, its reason settles the run, not "stopped", since Caravana
	// stopped no command that ran.
	unconfirmed := false
	// noShell is the first copy whose command exited 0 without printing in an image with no
	// shell: a success with a note, which the run keeps when no copy fails.
	var noShell *Copy
	for _, c := range copies {
		if ctx.Err() != nil {
			break // stopped before this copy's command began: settled below
		}
		if execCtx.Err() != nil && ctx.Err() == nil {
			// The limit passed while an earlier copy ran.
			limitReached = !(unconfirmed && first != nil)
			break
		}
		res, cause, err := s.execOnSchedule(execCtx, run, c, limit)
		unconfirmed = err == nil && (res.Unconfirmed == deploy.UnconfirmedNotStarted || res.OutputLost || res.NeverRan)
		if res.Cancelled {
			cancelled = &cancelledCopy{copy: c, stopped: res.Stopped, cause: cause}
		}
		if ctx.Err() != nil {
			break // stopped, or the process is ending: settled below
		}
		var failure *copyFailure
		switch {
		case err == nil && res.NeverRan:
			// Nomad never delivered the command and Caravana stopped what waited for it and found
			// nothing of it left: it never ran, so the run couldn't start, with no exit code, never
			// "stopped at the limit", also when the limit passed first.
			short := ""
			if len(copies) > 1 {
				short = shortCopyID(c.ID)
			}
			failure = &copyFailure{status: store.RunCouldNotStart, words: neverRanRunWords(res.Waited, short)}
			if res.TimedOut {
				// The limit ended the run in this copy, as for a command still running at it.
				first, failure = failure, nil
			}
		case err == nil && res.TimedOut && res.Stopped:
			// Still running at the limit, early answer or not, and Caravana stopped it and found
			// nothing of it left: the run is stopped at its limit.
			limitReached = true
		case err == nil && res.TimedOut:
			// Still running at the limit and Caravana couldn't prove it stopped (an image with no
			// shell, or a check that found a process left): the run fails saying it may still be
			// running, never "stopped at the limit", with no exit code. It ends in this copy.
			short := ""
			if len(copies) > 1 {
				short = shortCopyID(c.ID)
			}
			first = &copyFailure{status: store.RunFailed, words: stillRunningWords(limit, short)}
		case err == nil && res.Unconfirmed == deploy.UnconfirmedNotStarted:
			// Nomad answered before the command started and it marked no start in time: it may
			// still start, so the run fails, with no exit code, never ok.
			short := ""
			if len(copies) > 1 {
				short = shortCopyID(c.ID)
			}
			failure = &copyFailure{status: store.RunFailed, words: unconfirmedRunWords(NotStartedWords(res.Waited), short)}
		case err == nil && res.ExitCode != nil && *res.ExitCode == 0:
			// ok; with the note of an image that has no shell, the first copy's is kept
			if res.Unconfirmed == deploy.UnconfirmedNoShell && noShell == nil {
				noShell = &c
			}
		case err == nil && res.ExitCode != nil:
			words := fmt.Sprintf("exit %d", *res.ExitCode)
			if len(copies) > 1 {
				words += " in copy " + shortCopyID(c.ID)
			}
			failure = &copyFailure{status: store.RunFailed, exit: res.ExitCode, words: words}
		case errors.Is(err, deploy.ErrExecFailed):
			failure = &copyFailure{status: store.RunCouldNotStart, words: "the command couldn't start in its copy"}
		default:
			words := execFailure(err)
			if len(copies) > 1 {
				words += " (copy " + shortCopyID(c.ID) + ")"
			}
			failure = &copyFailure{status: store.RunFailed, words: words}
		}
		if limitReached || res.TimedOut {
			break
		}
		if failure != nil && first == nil {
			first = failure
		}
	}

	// What the run is settled with, from what happened: the stop Caravana asked
	// for first (as for a run with a job), then the limit, then the first
	// failure, else ok.
	settleCtx, cancelSettle := context.WithTimeout(context.WithoutCancel(ctx), s.budget)
	defer cancelSettle()
	st := store.RunSettlement{FinishedAt: s.clock.Now().UTC()}
	switch {
	case ctx.Err() != nil:
		// Stopped, the app stopped, the schedule removed, or Caravana ending, and RunCommand
		// stopped the command before it returned. The run is settled here, also when the process
		// is ending: Wait waits for this goroutine, so the next process has nothing to guess.
		if cancelled == nil {
			// The cancel came between the commands, or before the first: nothing of one is going.
			cancelled = &cancelledCopy{stopped: true, cause: s.cancelCause(run.ID)}
		}
		short := ""
		if len(copies) > 1 {
			short = shortCopyID(cancelled.copy.ID)
		}
		switch {
		case !cancelled.stopped:
			st.Status, st.Error = store.RunFailed, unprovenRunWords(cancelled.cause, short)
		case cancelled.cause == stopCaravana:
			st.Status, st.Error = store.RunFailed, runEndedWithCaravana
		default:
			st.Status, st.Error = runOutcome(store.ScheduleRunRecord{StopReason: cancelled.cause}, deploy.RunState{}, limit)
		}
	case limitReached:
		st.Status, st.Error = runOutcome(store.ScheduleRunRecord{StopReason: stopLimit}, deploy.RunState{}, limit)
	case first != nil:
		st.Status, st.ExitCode, st.Error = first.status, first.exit, first.words
	default:
		st.Status, st.ExitCode = store.RunOK, new(0)
		if noShell != nil {
			// An ok run that carries a note, not a problem: its status is what the feed, the
			// needs-you list and the notifications read, and its Error stays empty.
			short := ""
			if len(copies) > 1 {
				short = shortCopyID(noShell.ID)
			}
			st.Note = unconfirmedRunWords(noShellWords, short)
		}
	}
	s.settleRun(settleCtx, run, st)
}

// execOnSchedule runs the schedule's command in one copy, with an
// app_actions row of its own (action "run", trigger "schedule"), and returns
// what the exec did. The output in the result stays with the caller, which
// drops it: only its exit code and whether it timed out are used. The row
// says what ended the command in words of ours, never the output and never
// Nomad's text. cause is why the exec was cancelled when the result says
// Cancelled (cancelCause), else "".
func (s *Service) execOnSchedule(ctx context.Context, run store.ScheduleRunRecord, c Copy, limit time.Duration) (res deploy.ExecResult, cause string, err error) {
	id, err := newID("act_")
	if err != nil {
		return deploy.ExecResult{}, "", err
	}
	rec := store.ActionRecord{ID: id, AppID: run.AppID, Action: store.ActionRun, Trigger: string(app.TriggerSchedule),
		Status: store.ActionRunning, CopyID: c.ID, Service: run.Service, Program: programOf(run.Command),
		StartedAt: time.Now().UTC()}
	// The row is written even when the run is being cancelled this very moment: the command is
	// about to be run and stopped, and the row says what became of it.
	insertCtx, cancelInsert := context.WithTimeout(context.WithoutCancel(ctx), s.budget)
	defer cancelInsert()
	if err := s.store.InsertAction(insertCtx, rec); err != nil {
		s.log.Warn("record a schedule's command in a copy", "run", run.ID, "copy", c.ID, "error", err)
	} else {
		s.actionsChanged(run.AppID)
	}

	res, err = s.deployer.RunCommand(ctx, c.ID, run.Service, run.Command, commandOutputLimit, id)
	// Whatever came back, only what is below is used: the streams end here.
	res.Stdout, res.Stderr = nil, nil

	switch {
	case err == nil && res.Cancelled:
		cause = s.cancelCause(run.ID)
		s.finishAction(rec.ID, run.AppID, store.ActionFailed, nil, cancelReason(cancelReasonOf(cause), res.Stopped))
	case err == nil && res.NeverRan:
		s.finishAction(rec.ID, run.AppID, store.ActionFailed, nil, neverRanReason(res.Waited))
	case err == nil && res.TimedOut:
		s.finishAction(rec.ID, run.AppID, store.ActionFailed, nil, timedOutReason(limit, res.Stopped))
	case err == nil && res.Unconfirmed == deploy.UnconfirmedNotStarted:
		s.finishAction(rec.ID, run.AppID, store.ActionFailed, nil, notStartedReason(res.Waited))
	case err == nil && res.Unconfirmed == deploy.UnconfirmedNoShell:
		s.finishActionNoted(rec.ID, run.AppID, store.ActionSucceeded, res.ExitCode, "", NoShellNote)
	case err == nil:
		s.finishAction(rec.ID, run.AppID, store.ActionSucceeded, res.ExitCode, "")
	case errors.Is(err, deploy.ErrExecFailed):
		s.finishAction(rec.ID, run.AppID, store.ActionFailed, nil, "failed to start")
	default:
		s.finishAction(rec.ID, run.AppID, store.ActionFailed, nil, execFailure(err))
	}
	if err != nil {
		// Nomad's text can quote an argument, so only our words are logged.
		s.log.Warn("a schedule's command didn't run in its copy", "run", run.ID, "copy", c.ID, "reason", execFailure(err))
	}
	return res, cause, err
}

// neverRanRunWords is the reason of a schedule's run whose command Nomad never delivered to a
// copy, which Caravana proved never ran: waited is how long it waited for it. shortCopy is the
// copy's short ID when the run went in several copies, else "". The run is could_not_start, and the
// pages say "Couldn't start: " before it.
func neverRanRunWords(waited time.Duration, shortCopy string) string {
	copyWords := "its copy"
	if shortCopy != "" {
		copyWords = "copy " + shortCopy
	}
	return "Nomad didn't deliver the command to " + copyWords + " within " + waitedWords(waited)
}

// stillRunningWords is the reason of a run whose command was still running at the run's limit
// and that Caravana couldn't prove stopped. shortCopy is the copy's short ID when the run went in
// several copies, else "".
func stillRunningWords(limit time.Duration, shortCopy string) string {
	subject := "its command"
	if shortCopy != "" {
		subject += " in copy " + shortCopy
	}
	return subject + " didn't finish in " + durationWords(limit) + mayStillRunWords + ": Caravana couldn't confirm that it stopped"
}

// forgetCopyRun takes a run of this process out of the books that keep the
// watcher away from it and let it be cancelled.
func (s *Service) forgetCopyRun(runID string) {
	s.runMu.Lock()
	delete(s.starting, runID)
	delete(s.copyRuns, runID)
	s.runMu.Unlock()
}

// cancelCopyRun ends the exec of a run going in a running copy, when this
// process has it. The run's stop reason is written first by the caller, so
// the goroutine settles it by that reason. A run that isn't here (it ended, or
// belongs to a process that ended) is no error.
func (s *Service) cancelCopyRun(runID string) {
	s.runMu.Lock()
	cancel := s.copyRuns[runID]
	s.runMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// settleOrphanCopyRun settles a run in a running copy that the watcher finds
// open and that no goroutine of this process has: a process that ended left
// it, and the exec went with the process. There is no job to ask Nomad about
// or to purge, and nobody left to say whether the command was stopped: a stop that was asked
// for (a stop reason) was not proven, so it says the command may still be running in the
// words of that stop (unprovenRunWords), and otherwise the run was lost (copyRunLost).
func (s *Service) settleOrphanCopyRun(ctx context.Context, r store.ScheduleRunRecord) {
	st := store.RunSettlement{Status: store.RunFailed, Error: copyRunLost, FinishedAt: s.clock.Now().UTC()}
	if r.StopReason != "" {
		st.Error = unprovenRunWords(r.StopReason, "")
	}
	s.settleRun(ctx, r, st)
}

// shortCopyID is the first 8 characters of a copy's ID, as the console and
// Nomad's own tools shorten it.
func shortCopyID(id string) string {
	return id[:min(8, len(id))]
}
