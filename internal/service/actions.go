package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// App actions (feature 020.5): run a command in a copy, stop and start an app,
// restart its copies. Stop, start and restart are owner decisions about an
// app that already exists, so each is refused unless the app has been
// deployed; none is a deploy and none records a deployment. Every action
// leaves a record (store.ActionRecord) and tells open pages "actions changed".
//
// A command's output is shown to whoever asked and nowhere else. It is never
// logged, never put in a record, an error or a notice: RunCommand returns it
// in its result and forgets it (research R2). The tests search every row, log
// line and answer for a sentinel the command prints.

// Errors the API maps to their own codes.
var (
	// ErrAppStopped is the refusal of every deploy of a stopped app, and of its
	// backups and restores: start it first.
	ErrAppStopped = errors.New("the app is stopped: start it first")
	// ErrAppNotStopped is Start on an app that isn't stopped.
	ErrAppNotStopped = errors.New("the app is not stopped")
	// ErrAppBusy is stop, start or restart while a deploy, a volume backup or
	// another action of the app holds its lock, and a delete that waited for it in vain.
	ErrAppBusy = errors.New("the app is busy: a deploy, a volume backup or another action is running; wait for it to finish")
	// ErrStopping is a command asked for while Caravana is stopping: Wait has begun, and a command
	// started now couldn't be stopped before the process exits. A command that was running when
	// Caravana began to stop wraps it too, with context.Canceled (StoppingWords tells them apart).
	ErrStopping = errors.New("the service is stopping")
	// ErrCopyNotRunning is a command for a copy that isn't running. It is
	// deploy's error, re-exported so the API and the console never import
	// deploy.
	ErrCopyNotRunning = deploy.ErrCopyNotRunning
	// ErrNothingRan is a command Caravana never sent, because it couldn't read the app's copies. It comes
	// with Nomad's error. A Nomad error without it is the exec's own, and proves nothing about the command.
	ErrNothingRan = errors.New("nothing was run")
)

// The limits of a command and its answer (research R1).
const (
	maxCommandArgs     = 64
	maxCommandArgBytes = 4096
	// commandOutputLimit is how much of each of stdout and stderr is kept.
	commandOutputLimit = 64 << 10
	// defaultCommandTimeout is how long a command may run.
	defaultCommandTimeout = 60 * time.Second
	// commandAnswerMargin is what the answer is given beyond the limit and the stop.
	commandAnswerMargin = 15 * time.Second
	// defaultRestartWait is how long a restart waits for one copy to come back.
	defaultRestartWait = 2 * time.Minute
	// startWaitMargin is what a wait for a copy to pass its checks allows beyond
	// the service's start period (startWait).
	startWaitMargin = 2 * time.Minute
	// maxProgramBytes shortens the first word kept in the record.
	maxProgramBytes = 128
)

// CommandResult is what one command did, for the one answer that shows it.
// Nothing in it is kept.
type CommandResult struct {
	// ExitCode is nil when the command timed out or didn't start.
	ExitCode *int
	// Stdout and Stderr are the first 64 KiB of each stream. For a command that
	// didn't start (FailedToStart) Stderr holds Nomad's own reason.
	Stdout, Stderr                   string
	StdoutTruncated, StderrTruncated bool
	TimedOut                         bool
	// Stopped, with TimedOut or NeverRan, says Caravana stopped the command at its limit, or
	// what waited for it, and found no process of it left in the copy. A timed out command
	// that isn't Stopped may still be running (deploy.ExecResult.Stopped).
	Stopped       bool
	FailedToStart bool
	// NeverRan says Nomad never delivered the command to its copy: Caravana stopped what
	// was waiting for it, found nothing of it left, and so the command never ran and won't
	// start later (deploy.ExecResult.NeverRan). It has no exit code and no Unconfirmed,
	// Stopped is true, TimedOut says the limit passed first, and Waited says how long
	// Caravana waited (NeverRanWords). Its action is failed, with a reason that begins
	// NeverRanWords (ActionNeverRan).
	NeverRan bool
	// OutputLost says Nomad answered before the command started: the command ran and
	// ExitCode is its real one, read afterwards, but what it printed is gone.
	OutputLost bool
	// Unconfirmed says Nomad's answer couldn't be checked (deploy.RunCommand).
	// UnconfirmedNoShell comes with ExitCode 0: the image has no shell, and a command
	// that exits 0 with no output is taken for a success, with a note. UnconfirmedNotStarted
	// has no exit code: the command may not have run yet, or may still start.
	Unconfirmed deploy.Unconfirmed
	// Waited is how long Caravana waited for a start that never came, with
	// UnconfirmedNotStarted or NeverRan: NotStartedWords and NeverRanDelivery say it.
	Waited time.Duration
}

// The words of a command whose result couldn't be confirmed (an answer of Nomad's
// that came before the command started and proves nothing, deploy.RunCommand). They
// are stored in the action's record and in a schedule's run, so they are ours, in
// lower case like every stored reason; the pages capitalize them.
const (
	// resultUnconfirmed starts the reason of an action (and of a run in one copy) whose
	// start was never marked. ActionResultUnknown tells such an action by it.
	resultUnconfirmed = "its result couldn't be confirmed: "
	noShellWords      = "the image has no shell to check with"
	// NoShellNote is the note of a command that exited 0 without printing in an image with
	// no shell: a success, stored in the action's Note (ActionUnconfirmedNoShell).
	NoShellNote = resultUnconfirmed + noShellWords
)

// NeverRanWords starts the stored reason of a command Nomad never delivered to its copy,
// which Caravana stopped what was waiting for and proved never ran (deploy.ExecResult.NeverRan).
// ActionNeverRan tells such an action by it; pages never match the reason's text.
const NeverRanWords = "never ran: "

// neverRanReason is the reason an action is stored with when its command never ran: waited is
// how long Caravana waited for it, "never ran: Nomad didn't deliver the command to its copy
// within 15 s".
func neverRanReason(waited time.Duration) string {
	return NeverRanWords + "Nomad didn't deliver the command to its copy within " + waitedWords(waited)
}

// NeverRanDelivery is what Nomad didn't do for a command that never ran, for the pages that say it
// in their own sentence (the Run a command result): "Nomad didn't deliver it to its copy within
// 15 s". waited is how long Caravana waited.
func NeverRanDelivery(waited time.Duration) string {
	return "Nomad didn't deliver it to its copy within " + waitedWords(waited)
}

// ActionNeverRan says whether the action is a command that never ran: Nomad never delivered it,
// and Caravana stopped what was waiting for it and found nothing of it left. It is stored failed
// (the API's status); the console says "not started", with the cause, and the command can be run
// again.
func ActionNeverRan(a store.ActionRecord) bool {
	return neverRan(a.Action, a.Status, a.Error)
}

// neverRan is ActionNeverRan for the parts a row of the activity feed has.
func neverRan(action, status, reason string) bool {
	return action == store.ActionRun && status == store.ActionFailed && strings.HasPrefix(reason, NeverRanWords)
}

// The stored reason of a command that was still running at its limit, in words of ours:
// "timed out after 1 minute" when Caravana stopped it and found no process of it left, and
// "timed out after 1 minute and may still be running" when that couldn't be proven.
const (
	timedOutWords    = "timed out after "
	mayStillRunWords = " and may still be running"
)

// timedOutReason is the reason an action is stored with when its command timed out at limit.
func timedOutReason(limit time.Duration, stopped bool) string {
	if stopped {
		return timedOutWords + durationWords(limit)
	}
	return timedOutWords + durationWords(limit) + mayStillRunWords
}

// The stored reasons of a command that Caravana ended before its limit: a Stop, the app's
// stop, a schedule's removal, Caravana stopping, a request that closed. A command that
// Caravana stopped and found no process of left has the reason alone (ActionStoppedEarly
// tells it); one it couldn't confirm stopped has it followed by commandMayRunWords
// (ActionMayStillRun tells it). Lower case like every stored reason: the pages capitalize them.
const (
	ReasonRunStopped      = "its run was stopped"
	ReasonScheduleRemoved = "its schedule was removed"
	ReasonAppStopped      = "the app was stopped"
	ReasonCaravanaStopped = "Caravana stopped"
	ReasonRequestClosed   = "the request was closed before it finished"
	commandMayRunWords    = ", and the command may still be running"
	// What a restart of Caravana leaves on an action it found running: a command it can't know
	// stopped says so, the others (a restart, a stop) don't.
	restartedDuring        = "Caravana restarted during it"
	restartedDuringCommand = restartedDuring + commandMayRunWords
)

// cancelReason is the reason an action is stored with when its command was ended before its
// limit for cause (one of the Reason constants): the cause alone when Caravana found no
// process of it left, else with the words that say it may still be running.
func cancelReason(cause string, stopped bool) string {
	if stopped {
		return cause
	}
	return cause + commandMayRunWords
}

// ActionMayStillRun says whether the action is a command that Caravana couldn't prove stopped
// when it ended it: at its limit, or before it (a Stop, the app's stop, a schedule's removal,
// Caravana stopping, a closed request, or a restart of Caravana that left it running). The
// console draws its reason in words and the Live activity says it "may still be running".
// Pages never match the reason's text.
func ActionMayStillRun(a store.ActionRecord) bool {
	return mayStillRun(a.Action, a.Status, a.Error)
}

// mayStillRun is ActionMayStillRun for the parts a row of the activity feed has.
func mayStillRun(action, status, reason string) bool {
	if action != store.ActionRun || status != store.ActionFailed {
		return false
	}
	return strings.HasPrefix(reason, timedOutWords) && strings.HasSuffix(reason, mayStillRunWords) ||
		strings.HasSuffix(reason, commandMayRunWords)
}

// ActionStoppedEarly says whether the action is a command that Caravana ended before its limit
// and proved stopped (its reason is a Reason constant alone): it is stored failed (the API's
// status), and the console draws it as stopped, with the cause.
func ActionStoppedEarly(a store.ActionRecord) bool {
	return stoppedEarly(a.Action, a.Status, a.Error)
}

// stoppedEarly is ActionStoppedEarly for the parts a row of the activity feed has.
func stoppedEarly(action, status, reason string) bool {
	if action != store.ActionRun || status != store.ActionFailed {
		return false
	}
	switch reason {
	case ReasonRunStopped, ReasonScheduleRemoved, ReasonAppStopped, ReasonCaravanaStopped, ReasonRequestClosed:
		return true
	}
	return false
}

// CommandAnswerWithin is how long RunCommand can take to answer: the command's limit, the stop
// of a command that ran past it (deploy bounds it by Timing.StopWait, DefaultStopWait unless
// set), and a margin. The handlers that run a command set their
// write deadline to it, since the server's own (30 s) would drop a later answer.
func (s *Service) CommandAnswerWithin() time.Duration {
	return s.commandTimeout + deploy.DefaultStopWait + commandAnswerMargin
}

// SetCommandTimeoutForTests sets how long a command may run (60 s), so a test needs no minute to see one time out.
func (s *Service) SetCommandTimeoutForTests(d time.Duration) {
	s.commandTimeout = d
}

// RefuseCommandsForTests makes Run a command refuse every call with ErrStopping, as it does once Wait has begun,
// without ending the service's watchers, so a test of a page or an endpoint can see the refusal.
func (s *Service) RefuseCommandsForTests() {
	s.commandMu.Lock()
	defer s.commandMu.Unlock()
	s.commandsClosed = true
}

// NotStartedWords is the part of an unknown command's reason after "its result couldn't be
// confirmed: ", for the pages that say it again in their own sentence (the Run a command
// result): waited is how long Caravana waited for the start.
func NotStartedWords(waited time.Duration) string {
	return "Nomad answered before the command started, and it hadn't started " + waitedWords(waited) +
		" later, so it may not have run yet or may still start"
}

// waitedWords is a wait in whole seconds, at least 1 s, as the console says durations: "15 s", "1 min 5 s".
func waitedWords(d time.Duration) string {
	secs := max(int(d.Round(time.Second)/time.Second), 1)
	if secs < 60 {
		return fmt.Sprintf("%d s", secs)
	}
	if secs%60 == 0 {
		return fmt.Sprintf("%d min", secs/60)
	}
	return fmt.Sprintf("%d min %d s", secs/60, secs%60)
}

// notStartedReason is the reason an action is stored with when its start was never marked.
func notStartedReason(waited time.Duration) string {
	return resultUnconfirmed + NotStartedWords(waited)
}

// unconfirmedRunWords is the reason of a schedule's run whose command's result couldn't be
// confirmed in a copy: words is what comes after the colon. shortCopy is the copy's short ID
// when the run went in several copies, else "".
func unconfirmedRunWords(words, shortCopy string) string {
	if shortCopy == "" {
		return resultUnconfirmed + words
	}
	return "its result in copy " + shortCopy + " couldn't be confirmed: " + words
}

// ActionResultUnknown says whether the action is a command whose result couldn't be
// confirmed: it is recorded failed (the API's status), and the console says "unknown".
func ActionResultUnknown(a store.ActionRecord) bool {
	return a.Action == store.ActionRun && a.Status == store.ActionFailed && strings.HasPrefix(a.Error, resultUnconfirmed)
}

// ActionUnconfirmedNoShell says whether the action is a command that exited 0 without
// printing in an image with no shell: a success, with the note in its Note that its
// result couldn't be confirmed.
func ActionUnconfirmedNoShell(a store.ActionRecord) bool {
	return a.Action == store.ActionRun && a.Status == store.ActionSucceeded && a.Note == NoShellNote
}

// checkCommand applies the limits of a command: one to 64 items, each at most
// 4 KiB, none with a NUL byte, the program (the first) not empty. The error is
// a *app.FieldError on "command".
func checkCommand(command []string) error {
	if len(command) == 0 || len(command) > maxCommandArgs {
		return app.NewFieldError("command", "must have 1 to %d items: the program, then its arguments", maxCommandArgs)
	}
	for i, arg := range command {
		switch {
		case len(arg) > maxCommandArgBytes:
			return app.NewFieldError("command", "item %d is longer than %d bytes", i, maxCommandArgBytes)
		case strings.IndexByte(arg, 0) >= 0:
			return app.NewFieldError("command", "item %d has a NUL byte", i)
		}
	}
	if strings.TrimSpace(command[0]) == "" {
		return app.NewFieldError("command", "the first item, the program, must not be empty")
	}
	return nil
}

// programOf is the word the record keeps of a command: the first word of its
// first item, so that even a whole line put in one item leaves its arguments
// out, shortened to maxProgramBytes.
func programOf(command []string) string {
	words := strings.Fields(command[0])
	if len(words) == 0 {
		return ""
	}
	return strings.ToValidUTF8(truncateBytes(words[0], maxProgramBytes), "")
}

// truncateBytes cuts s to at most n bytes.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// RunCommand runs one command in a copy of the app and returns what it
// printed, its exit code, or that it timed out (60 s, and Stopped says whether Caravana stopped
// it) or couldn't start. The
// command is the program and its arguments, run with no shell reading them, no
// terminal and no input, in the copy's service task. Each stream is cut at 64 KiB
// and says so.
//
// Nomad can answer a command before it has started, with exit 0 and no output (CLAUDE.md,
// "Exec"). That answer is never taken for a result: deploy.RunCommand follows the command
// to its real exit code (OutputLost: it ran, what it printed is gone), or says its result
// couldn't be confirmed: a command that never marked its start is recorded failed with
// its reason (ActionResultUnknown) and is never run again; a command that exited 0 without
// printing in an image with no shell is a success with a note (ActionUnconfirmedNoShell). When
// Caravana stops what waits for a command Nomad never delivered and finds nothing of it left, the
// command never ran: it is recorded failed with NeverRanWords (ActionNeverRan), and the answer
// has NeverRan, whether or not the limit passed first.
//
// What is recorded is that a command ran, in which copy and service, how it
// was asked for (trigger), its first word and its exit code, or "timed out" or
// "failed to start": never the arguments or the output. The record is made
// when the command starts and settled when it ends, whatever the answer.
//
// Errors: an unknown app, or a copy that isn't the app's, is store.ErrNotFound;
// a bad command is a *app.FieldError on "command"; a copy that has ended or
// isn't running is ErrCopyNotRunning; Nomad's own failures are deploy's, with ErrNothingRan when
// they came before the command was sent.
// A command that doesn't exist in an image with no shell, where Nomad can't start even the
// bare command, is a result with FailedToStart; an exec Nomad drops while the wrapper may have
// started is not (deploy.RunCommand follows it in the result file).
// A request that ends before the command does (the browser closed, Caravana stopping) has the
// command stopped, as at its limit, and is an error wrapping context.Canceled; the record says
// why (the Reason constants, ActionStoppedEarly and ActionMayStillRun). While Wait runs a call
// is refused with ErrStopping, and Wait waits for the calls in flight.
// No lock is taken: a command doesn't change the app.
func (s *Service) RunCommand(ctx context.Context, appID, copyID string, command []string, trigger app.Trigger) (CommandResult, error) {
	if !s.beginCommand() {
		return CommandResult{}, ErrStopping
	}
	defer s.commands.Done()
	if _, err := s.store.GetApp(ctx, appID); err != nil {
		return CommandResult{}, err
	}
	if err := checkCommand(command); err != nil {
		return CommandResult{}, err
	}
	copies, err := s.deployer.Copies(ctx, appID)
	if err != nil {
		return CommandResult{}, fmt.Errorf("%w: list copies of %q: %w", ErrNothingRan, appID, err)
	}
	i := slices.IndexFunc(copies, func(c Copy) bool { return c.ID == copyID })
	if i < 0 {
		return CommandResult{}, fmt.Errorf("app %q has no copy %q: %w", appID, copyID, store.ErrNotFound)
	}
	c := copies[i]
	if !c.Reachable() {
		return CommandResult{}, fmt.Errorf("copy %q is %s: %w", copyID, c.Status, ErrCopyNotRunning)
	}

	id, err := newID("act_")
	if err != nil {
		return CommandResult{}, err
	}
	rec := store.ActionRecord{ID: id, AppID: appID, Action: store.ActionRun, Trigger: string(trigger),
		Status: store.ActionRunning, CopyID: copyID, Service: c.Service, Program: programOf(command),
		StartedAt: time.Now().UTC(), Actor: callerEmail(ctx)}
	if err := s.store.InsertAction(ctx, rec); err != nil {
		return CommandResult{}, err
	}
	s.actionsChanged(appID)
	// The program only: never the arguments (which may hold a secret) or the output.
	s.noteApp(ctx, audit.ActionRanCommand, appID, actionRecord(rec.ID),
		audit.Change{Path: "program", Op: audit.OpAdded, To: rec.Program})

	runCtx, cancel := context.WithTimeout(deploy.WithoutReadLimit(ctx), s.commandTimeout) // its own limit (75bk)
	defer cancel()
	res, err := s.deployer.RunCommand(runCtx, copyID, c.Service, command, commandOutputLimit, rec.ID)

	// The record says how it ended in words of ours, never the output and
	// never Nomad's text (which could repeat an argument).
	var out CommandResult
	switch {
	case err == nil && res.Cancelled:
		// The request ended before the command did, and nobody is left to read the answer:
		// the record says it. RunCommand stopped the command, or couldn't confirm that it did.
		cause := ReasonRequestClosed
		if s.caravanaStopping(ctx) {
			cause = ReasonCaravanaStopped
		}
		s.finishAction(rec.ID, appID, store.ActionFailed, nil, cancelReason(cause, res.Stopped))
		if cause == ReasonCaravanaStopped {
			return CommandResult{}, fmt.Errorf("run a command in copy %q: %w: %w", copyID, ErrStopping, context.Canceled)
		}
		return CommandResult{}, fmt.Errorf("run a command in copy %q: %w", copyID, context.Canceled)
	case err == nil && res.NeverRan:
		// Caravana proved the command never ran, at the limit or before it: that, and not the
		// limit, is what the record says.
		s.finishAction(rec.ID, appID, store.ActionFailed, nil, neverRanReason(res.Waited))
	case err == nil && res.TimedOut:
		s.finishAction(rec.ID, appID, store.ActionFailed, nil, timedOutReason(s.commandTimeout, res.Stopped))
	case err == nil && res.Unconfirmed == deploy.UnconfirmedNotStarted:
		s.finishAction(rec.ID, appID, store.ActionFailed, nil, notStartedReason(res.Waited))
	case err == nil && res.Unconfirmed == deploy.UnconfirmedNoShell:
		s.finishActionNoted(rec.ID, appID, store.ActionSucceeded, res.ExitCode, "", NoShellNote)
	case err == nil:
		s.finishAction(rec.ID, appID, store.ActionSucceeded, res.ExitCode, "")
	case errors.Is(err, deploy.ErrExecFailed):
		s.finishAction(rec.ID, appID, store.ActionFailed, nil, "failed to start")
		return CommandResult{FailedToStart: true,
			Stderr: strings.TrimPrefix(err.Error(), deploy.ErrExecFailed.Error()+": ")}, nil
	default:
		s.finishAction(rec.ID, appID, store.ActionFailed, nil, execFailure(err))
		return CommandResult{}, err
	}
	out = CommandResult{
		ExitCode:        res.ExitCode,
		Stdout:          strings.ToValidUTF8(string(res.Stdout), "�"),
		Stderr:          strings.ToValidUTF8(string(res.Stderr), "�"),
		StdoutTruncated: res.StdoutTruncated,
		StderrTruncated: res.StderrTruncated,
		TimedOut:        res.TimedOut,
		Stopped:         res.Stopped,
		NeverRan:        res.NeverRan,
		OutputLost:      res.OutputLost,
		Unconfirmed:     res.Unconfirmed,
		Waited:          res.Waited,
	}
	return out, nil
}

// StoppingWords is what the API and the console tell a person whose Run a command met Caravana
// stopping (err wraps ErrStopping): the command was refused and not run, or it was running and was
// cut short, in which case the app's recent actions say how it ended. Fixed words, never err's text.
func StoppingWords(err error) string {
	if errors.Is(err, context.Canceled) {
		return "Caravana stopped while the command ran. Recent actions say how it ended."
	}
	return "Caravana is stopping, so nothing was run. Try again once it's back."
}

// StoppingRetryAfter is the Retry-After of a Run a command that met Caravana stopping (err wraps
// ErrStopping): about the time a restart takes for a command that was refused, and none for one that
// was running. That one ran, and may still be running when its stop wasn't proven, so asking again
// could run the owner's command twice: the client reads the app's actions first.
func StoppingRetryAfter(err error) time.Duration {
	if errors.Is(err, context.Canceled) {
		return 0
	}
	return 30 * time.Second
}

// beginCommand counts a Run a command call, and says false when Wait has begun: the call is
// refused, since nothing would wait for its stop. The check and the Add are one step under the
// mutex Wait takes to close, so a call is either counted before Wait looks, or refused.
func (s *Service) beginCommand() bool {
	s.commandMu.Lock()
	defer s.commandMu.Unlock()
	if s.commandsClosed {
		return false
	}
	s.commands.Add(1)
	return true
}

// caravanaStopping says whether a request that ended did so because Caravana is stopping, not
// because its client went away: its context was cancelled with ErrStopping (the server cancels
// every request that way when it shuts down), or the service's own background context ended.
func (s *Service) caravanaStopping(ctx context.Context) bool {
	if errors.Is(context.Cause(ctx), ErrStopping) {
		return true
	}
	bg := s.background()
	return bg != nil && bg.Err() != nil
}

// execFailure names why a command couldn't be run, in words of ours.
func execFailure(err error) string {
	switch {
	case errors.Is(err, deploy.ErrCopyNotRunning):
		return "the copy was not running"
	case errors.Is(err, deploy.ErrCopyNotFound):
		return "the copy is gone"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, deploy.ErrNomadUnavailable):
		return "Nomad refused or could not be reached"
	}
	return "Nomad could not run it"
}

// finishAction settles an action's record and tells open pages. It uses a
// context of its own, so an outcome already known is written even when the
// request has gone away; a failed write is logged without the outcome's text.
func (s *Service) finishAction(id, appID, status string, exit *int, msg string) {
	s.finishActionNoted(id, appID, status, exit, msg, "")
}

// finishActionNoted is finishAction with a note in the record's Note (empty: none).
func (s *Service) finishActionNoted(id, appID, status string, exit *int, msg, note string) {
	ctx, cancel := context.WithTimeout(context.Background(), settleTimeout)
	defer cancel()
	if err := s.store.FinishAction(ctx, id, status, exit, msg, note, time.Now().UTC()); err != nil {
		s.log.Error("record the end of an app action", "action", id, "app", appID, "error", err)
	}
	s.actionsChanged(appID)
}

// actionsChanged tells open pages the app's actions changed. Like every
// notice it carries no content.
func (s *Service) actionsChanged(appID string) {
	s.publish(Change{AppID: appID, What: ChangeActions})
}

// ListActions returns the newest limit actions of the app, newest first. An
// unknown app is store.ErrNotFound.
func (s *Service) ListActions(ctx context.Context, appID string, limit int) ([]store.ActionRecord, error) {
	if _, err := s.store.GetApp(ctx, appID); err != nil {
		return nil, err
	}
	return s.store.ListActions(ctx, appID, limit)
}

// refuseIfStopped is ErrAppStopped when the stored app is stopped. An app that
// doesn't exist is no refusal: the caller creates it or reports it missing.
func (s *Service) refuseIfStopped(ctx context.Context, appID string) error {
	rec, err := s.store.GetApp(ctx, appID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if rec.StoppedAt != nil {
		return fmt.Errorf("app %q: %w", appID, ErrAppStopped)
	}
	return nil
}

// tryLockApp takes the app's deploy lock without waiting, which is what stop,
// start and restart do: a deploy or a volume run that holds it is a reason to
// say "busy", not to hang. The caller unlocks state.mu (any goroutine may). An
// app deleted in the meantime is store.ErrNotFound.
func (s *Service) tryLockApp(appID string) (*appState, error) {
	state := s.stateOf(appID)
	if !state.mu.TryLock() {
		return nil, fmt.Errorf("app %q: %w", appID, ErrAppBusy)
	}
	if state.deleted {
		state.mu.Unlock()
		return nil, fmt.Errorf("app %q was deleted: %w", appID, store.ErrNotFound)
	}
	return state, nil
}

// lockAppWithin takes the app's deploy lock, waiting up to wait for whoever holds it: a deploy or a volume run
// that still has it then is ErrAppBusy. ctx ending stops the wait with its cause: ErrStopping when Caravana is
// stopping (the servers' base context is cancelled with it), context.Canceled when the client left. The caller unlocks
// state.mu. An app deleted in the meantime is store.ErrNotFound.
//
// It queues for the lock like any other caller, so a deploy that was already waiting still goes first. A wait
// that gives up leaves its place in the queue to a goroutine that takes the lock when its turn comes and lets it
// go at once, which ends when the holder lets go.
func (s *Service) lockAppWithin(ctx context.Context, appID string, wait time.Duration) (*appState, error) {
	state := s.stateOf(appID)
	held := make(chan struct{})
	go func() {
		state.mu.Lock()
		close(held)
	}()
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	var err error
	select {
	case <-held:
		if !state.deleted {
			return state, nil
		}
		state.mu.Unlock()
		return nil, fmt.Errorf("app %q was deleted: %w", appID, store.ErrNotFound)
	case <-ctx.Done():
		err = context.Cause(ctx)
	case <-timeout.C:
		err = fmt.Errorf("app %q: %w", appID, ErrAppBusy)
	}
	go func() {
		<-held
		state.mu.Unlock()
	}()
	return nil, err
}

// requireDeployed is the check the actions share: the app has a definition and
// at least one deployment, so Nomad has a job for it. Otherwise
// ErrAppNotDefined or ErrNoLiveDeployment.
func (s *Service) requireDeployed(ctx context.Context, rec store.AppRecord) error {
	if !rec.App.Defined() {
		return fmt.Errorf("app %q: %w", rec.App.ID, ErrAppNotDefined)
	}
	deps, err := s.store.ListDeployments(ctx, rec.App.ID, 1)
	if err != nil {
		return err
	}
	if len(deps) == 0 {
		return fmt.Errorf("app %q: %w", rec.App.ID, ErrNoLiveDeployment)
	}
	return nil
}

// StopApp stops every copy of the app and its scheduled backup jobs, keeping
// everything else: its definition, secrets, volumes, backups, webhook token and
// history. Nomad keeps the job (stopped), so StartApp can run exactly what ran.
// Until then every deploy of the app is refused (ErrAppStopped) and its
// scheduled backups are skipped. The action is recorded; it is no deployment.
//
// Refusals: an unknown app (store.ErrNotFound), one with no definition or no
// deployment (ErrAppNotDefined, ErrNoLiveDeployment), one already stopped
// (ErrAppStopped), and one whose lock is held by a deploy, a volume run or
// another action (ErrAppBusy).
func (s *Service) StopApp(ctx context.Context, appID string, trigger app.Trigger) (store.ActionRecord, error) {
	return s.setStopped(ctx, appID, trigger, true)
}

// StartApp starts a stopped app again with exactly what was running: the same
// job, the same pinned images, no tag looked up. It is StopApp's counterpart,
// with ErrAppNotStopped for an app that isn't stopped.
func (s *Service) StartApp(ctx context.Context, appID string, trigger app.Trigger) (store.ActionRecord, error) {
	return s.setStopped(ctx, appID, trigger, false)
}

// setStopped is StopApp (stop true) and StartApp.
func (s *Service) setStopped(ctx context.Context, appID string, trigger app.Trigger, stop bool) (store.ActionRecord, error) {
	// Checked before the lock, so asking about an ID that doesn't exist creates
	// no state.
	if _, err := s.store.GetApp(ctx, appID); err != nil {
		return store.ActionRecord{}, err
	}
	state, err := s.tryLockApp(appID)
	if err != nil {
		return store.ActionRecord{}, err
	}
	// The lock is let go once, by the first of the deferred call and the fallback below, which deploys.
	var unlockOnce sync.Once
	unlock := func() { unlockOnce.Do(state.mu.Unlock) }
	defer unlock()

	// What was read before the lock may have changed while a deploy held it.
	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return store.ActionRecord{}, err
	}
	if err := s.requireDeployed(ctx, rec); err != nil {
		return store.ActionRecord{}, err
	}
	switch {
	case stop && rec.StoppedAt != nil:
		return store.ActionRecord{}, fmt.Errorf("app %q: %w", appID, ErrAppStopped)
	case !stop && rec.StoppedAt == nil:
		return store.ActionRecord{}, fmt.Errorf("app %q: %w", appID, ErrAppNotStopped)
	}

	kind := store.ActionStart
	if stop {
		kind = store.ActionStop
	}
	action, err := s.beginAction(ctx, appID, kind, trigger)
	if err != nil {
		return store.ActionRecord{}, err
	}

	// The change is Nomad's and the store's together: past this point it
	// finishes even if the client goes away, on a budget of its own.
	req, budget := ctx, s.budgetAfter(ctx)
	ctx, cancel := context.WithTimeout(ownTime(ctx), budget)
	defer cancel()
	defer func() { spendIfStalled(req, ctx, err) }()
	backups := deploy.BackupJobIDs(rec.App)
	redeployed := false // Start deployed the live version, which also took the stop marker off
	if stop {
		// A build going for the app ends with it (feature 050): its deployment would be refused anyway.
		s.cancelBuild(appID, errBuildStopped)
		// The schedules' runs going stop with the app, once the app is stopped:
		// each is told why before its job is stopped, so the watcher records it
		// stopped and not failed, and an app Nomad refused to stop keeps its runs.
		if err = s.deployer.StopApp(ctx, appID, backups, nil); err == nil {
			err = s.stopAppRuns(ctx, appID)
		}
	} else {
		err = s.deployer.StartApp(ctx, appID, backups)
		if errors.Is(err, deploy.ErrJobNotFound) {
			// Nomad has no job for the app: it was purged by hand, or this is a new cluster after a restore of
			// Caravana's own backup. Start then deploys the live version again, pinned (feature 063, D11).
			err = s.startFromLiveVersion(ctx, rec, trigger, unlock)
			redeployed = true
		}
	}
	if errors.Is(err, deploy.ErrJobNotFound) {
		err = fmt.Errorf("app %q: %w", appID, ErrNoLiveDeployment)
	}
	if err == nil && !redeployed {
		var at *time.Time
		if stop {
			at = new(time.Now().UTC())
		}
		err = s.store.SetAppStopped(ctx, appID, at)
	}
	if err != nil {
		s.finishAction(action.ID, appID, store.ActionFailed, nil, truncateBytes(err.Error(), 300))
		action.Status, action.Error = store.ActionFailed, err.Error()
		return action, err
	}
	s.finishAction(action.ID, appID, store.ActionSucceeded, nil, "")
	s.appChanged(appID)
	s.publish(Change{AppID: appID, What: ChangeCopies})
	s.publish(Change{What: ChangeAttention})
	if stop {
		s.noteApp(ctx, audit.ActionStopped, appID, actionRecord(action.ID))
	} else {
		s.noteApp(ctx, audit.ActionStarted, appID, actionRecord(action.ID))
	}
	done, err := s.store.ListActions(ctx, appID, 1)
	if err == nil && len(done) == 1 && done[0].ID == action.ID {
		action = done[0]
	}
	return action, nil
}

// startFromLiveVersion is StartApp when Nomad has no job for the app: the app's newest healthy deployment is
// deployed again with its digests pinned (RedeployVersion), as a start with no job to start. The stop marker is
// taken off first, since a deploy of a stopped app is refused, and put back if the deploy is refused before it
// starts. unlock lets the app's lock go, which the deploy takes itself. An app that never had a healthy
// deployment is ErrNoLiveDeployment, as before.
func (s *Service) startFromLiveVersion(ctx context.Context, rec store.AppRecord, trigger app.Trigger, unlock func()) error {
	live, err := s.store.LatestHealthyDeployment(ctx, rec.App.ID)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("app %q: %w", rec.App.ID, ErrNoLiveDeployment)
	}
	if err != nil {
		return err
	}
	if live.Definition == nil {
		return fmt.Errorf("app %q: %w", rec.App.ID, ErrDefinitionNotRecorded)
	}
	unlock()
	if err := s.store.SetAppStopped(ctx, rec.App.ID, nil); err != nil {
		return err
	}
	if _, err := s.RedeployVersion(ctx, rec.App.ID, live.Deployment.ID, trigger); err != nil {
		if perr := s.store.SetAppStopped(ctx, rec.App.ID, rec.StoppedAt); perr != nil {
			s.log.Warn("start: the stop marker couldn't be put back after a refused deploy", "app", rec.App.ID, "error", perr)
		}
		return err
	}
	return nil
}

// beginAction records an action as running and tells open pages.
func (s *Service) beginAction(ctx context.Context, appID, kind string, trigger app.Trigger) (store.ActionRecord, error) {
	id, err := newID("act_")
	if err != nil {
		return store.ActionRecord{}, err
	}
	rec := store.ActionRecord{ID: id, AppID: appID, Action: kind, Trigger: string(trigger),
		Status: store.ActionRunning, StartedAt: time.Now().UTC(), Actor: callerEmail(ctx)}
	if err := s.store.InsertAction(ctx, rec); err != nil {
		return store.ActionRecord{}, err
	}
	s.actionsChanged(appID)
	return rec, nil
}

// RestartApp restarts the running copies of the app's live version one at a
// time, waiting for each to be running again (and passing its checks, when the
// service has a health check) before the next, so an app with two copies never
// goes dark. It returns as soon as the action is recorded, running; a
// goroutine does the restarts holding the app's lock, so a deploy that comes
// meanwhile waits. The record ends succeeded, or failed naming the copy that
// didn't come back within two minutes, and the restarts that stopped there stay
// done. The restarts count as asked for, never as a crash loop.
//
// Refusals: the same as StopApp's, ErrAppStopped for a stopped app, and
// ErrNoRunningCopy when no copy of the live version is running.
func (s *Service) RestartApp(ctx context.Context, appID string, trigger app.Trigger) (store.ActionRecord, error) {
	if _, err := s.store.GetApp(ctx, appID); err != nil {
		return store.ActionRecord{}, err
	}
	state, err := s.tryLockApp(appID)
	if err != nil {
		return store.ActionRecord{}, err
	}
	handedOver := false
	defer func() {
		if !handedOver {
			state.mu.Unlock()
		}
	}()

	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return store.ActionRecord{}, err
	}
	if err := s.requireDeployed(ctx, rec); err != nil {
		return store.ActionRecord{}, err
	}
	if rec.StoppedAt != nil {
		return store.ActionRecord{}, fmt.Errorf("app %q: %w", appID, ErrAppStopped)
	}
	copies, err := s.deployer.Copies(ctx, appID)
	if err != nil {
		return store.ActionRecord{}, fmt.Errorf("list copies of %q: %w", appID, err)
	}
	targets := restartTargets(copies)
	if len(targets) == 0 {
		return store.ActionRecord{}, fmt.Errorf("app %q: %w", appID, ErrNoRunningCopy)
	}
	action, err := s.beginAction(ctx, appID, store.ActionRestart, trigger)
	if err != nil {
		return store.ActionRecord{}, err
	}

	handedOver = true
	s.noteApp(ctx, audit.ActionRestarted, appID, actionRecord(action.ID))
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		defer state.mu.Unlock()
		s.runRestart(s.background(), rec.App, action.ID, targets)
	}()
	return action, nil
}

// startWait is how long Caravana waits for one copy to run and pass its checks:
// base, or the service's start period plus a margin when that is longer, so a
// slow-starting service isn't called failed while its copy still has time.
func startWait(base time.Duration, h *app.HealthCheck) time.Duration {
	if h == nil || h.StartPeriod <= 0 {
		return base
	}
	return max(base, h.StartPeriod+startWaitMargin)
}

// restartTargets are the copies a restart goes through: those of the live
// version (the newest version with a healthy copy) that are reachable (they
// haven't ended, Nomad hasn't told them to stop and their server answers), in
// the order they are listed. None when no copy
// is healthy: there is nothing live to restart. (Right after a Start, Nomad
// still lists copies it is replacing as running; it refuses to restart them.)
func restartTargets(copies []Copy) []Copy {
	var live *uint64
	for _, c := range copies {
		if c.Status == deploy.CopyHealthy && !c.Stopping && (live == nil || c.Version > *live) {
			live = new(c.Version)
		}
	}
	if live == nil {
		return nil
	}
	var out []Copy
	for _, c := range copies {
		if c.Version == *live && c.Reachable() {
			out = append(out, c)
		}
	}
	return out
}

// runRestart restarts each target in turn and records how it ended. ctx is the
// process's: when it ends (shutdown) the record stays running, and the next
// start settles it as interrupted (FailRunningActions).
func (s *Service) runRestart(ctx context.Context, a app.App, actionID string, targets []Copy) {
	for _, c := range targets {
		checked, wait := false, s.restartWait
		for _, svc := range a.Services {
			if svc.Name == c.Service {
				checked = svc.Health != nil
				wait = startWait(wait, svc.Health)
			}
		}
		// A second before: the events of Nomad's node and our clock needn't agree.
		since := time.Now().Add(-time.Second)
		err := s.deployer.RestartCopy(ctx, c.ID)
		if err == nil {
			waitCtx, cancel := context.WithTimeout(ctx, wait)
			err = s.deployer.WaitCopyRestarted(waitCtx, c.ID, c.Service, since, checked)
			cancel()
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				err = fmt.Errorf("it was not running again after %s", wait)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.finishAction(actionID, a.ID, store.ActionFailed, nil,
				truncateBytes(fmt.Sprintf("copy %s of service %s didn't come back: %v", c.ID, c.Service, err), 300))
			return
		}
	}
	s.finishAction(actionID, a.ID, store.ActionSucceeded, nil, "")
	s.publish(Change{AppID: a.ID, What: ChangeCopies})
}

// failInterruptedActions settles the actions a previous run left running: a
// restart or a command needs the process that started it. A command it left may still be
// running in its copy (Nomad never stops a command when its exec ends), and says so.
// Called from Start.
func (s *Service) failInterruptedActions(ctx context.Context) error {
	n, err := s.store.FailRunningActions(ctx, restartedDuring, restartedDuringCommand, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("settle interrupted actions: %w", err)
	}
	if n > 0 {
		s.log.Info("settled app actions a previous run left running", "count", n)
	}
	return nil
}
