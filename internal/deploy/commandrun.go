package deploy

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/hashicorp/nomad/api"
)

// A command of the owner's (Run a command, feature 020.5, and a schedule that runs in
// a copy, feature 040) can't be a script that marks its start as the backup steps are
// (steprun.go), so RunCommand runs it through nomadjob's wrapper, which does. The
// problem is the same: Nomad's Docker driver can answer an exec "exit 0" with no
// output before the command has started, and the command then runs on with its
// output lost (lab, 2026-12-06: 8 of 320 execs of busybox, one at a time; 2 of them
// `sh -c 'exit 3'`). Any output, or an exit code other than 0, proves an answer is
// real; only exit 0 with nothing at all is ambiguous.
//
// Nomad never stops a command whose exec reached its deadline: it runs on in the
// copy. So the wrapper also marks its session in the result file, before it reads
// its input, and when a command runs out of time RunCommand stops it with a second
// exec (stopCommand), which signals every process of that session. That exec can be
// answered early too, so it is proven as the others are: it marks what it found in
// the file and on stdout, and what it did is read from there, never taken from an
// exit 0. A wrapper that Nomad started with its input open and never delivered
// (lab, 2026-12-11, task pgrh) sits at its read: it marks a session and no start, and
// it has not run the command. Its stop signals and counts the wrapper itself too, the
// only process that could ever start the command, so a count that finds none proves
// the command never ran and never will. The same stop ends a followed early answer whose
// file shows that session and no start by the end of the wait for one, or by the caller's
// deadline: with a read of the file after the stop that still shows no start, the result
// says the command never ran (NeverRan), where it used to say only that it may still start.
//
// An exec Nomad ends with an error of its own (ErrExecFailed) may have started the
// wrapper too: on the lab (2026-12-07, task gzcc) Nomad ended a session with "io:
// read/write on closed pipe" 5 ms after it began, and Docker then failed to copy the
// wrapper's stderr, which the wrapper only writes once it runs. So RunCommand follows
// such an exec in the result file like an early answer, never takes it for "couldn't
// start", and runs again only a wrapper whose file says no input.

// RunCommand runs command in the task of the copy as Exec does, and never takes an
// early answer, or an exec it ended with an error, for the command's end. id is the
// action's ID, which names the wrapper's result file. The owner's command is never
// run twice: a try is made again only when the wrapper proved it ran nothing (its
// input never arrived), up to one more than the number of Timing.UnansweredWaits.
// What the answer holds decides:
//
//   - the wrapper's marker as the first line of stderr: the answer is the
//     command's own; the marker is taken off stderr and the result returned.
//   - the wrapper's "no input" marker, in the answer or in its result file: it ran
//     nothing, and the wrapper is run again.
//   - an answer that has output, or an exit code other than 0, with no marker:
//     when the result file shows this try started, the wrapper ran and its marker
//     was lost with the output; the answer is real (the file's exit code, OutputLost
//     when nothing came). Otherwise the image has no shell to run the wrapper
//     (Docker answers exit 127 with its own text), or the wrapper couldn't write its
//     file (its own marker says so), and nothing ran: the command is run bare, as
//     Exec does. A bare answer of exit 0 with no output proves nothing either, but
//     the maintainer takes it for the success it nearly always is: its ExitCode is
//     0 and Unconfirmed is UnconfirmedNoShell, the note the pages show beside it.
//   - exit 0 with no output and no marker, or an exec Nomad ended with an error
//     (ErrExecFailed, see above): Nomad answered early. The wrapper's result file is
//     followed (followCommand): its exit mark is the command's exit code (OutputLost
//     is set, the output is gone), and a start with no end is followed until the
//     context ends (TimedOut, OutputLost). A wrapper that marked a session and no
//     start within the sum of UnansweredWaits, or before the caller's deadline, is
//     held at its read, or about to start: it is stopped with the wrapper counted
//     (stopSession), and when that proves none of it left and a read of the file
//     after the stop still shows no start, the result has NeverRan and Stopped (and
//     TimedOut at the deadline), ExitCode nil. Otherwise it may still start: it is
//     never run again, and the result has ExitCode nil and Unconfirmed
//     UnconfirmedNotStarted. A wrapper that marked no session is not stopped, and
//     gets the same result.
//   - a wrapper whose input never arrived on any try, the file's word on every one:
//     nothing ran and nothing can start, so the result has NeverRan and Stopped.
//
// A command that runs past the deadline, in its exec or followed in its result
// file, is stopped (stopCommand) once the caller's context has ended: the result
// has TimedOut, and Stopped when a check found no process of the run left, and
// NeverRan when the wrapper was held at its read and so ran nothing. A
// command with no session mark (no /proc in the image, or the bare command of an
// image with no shell) is not stopped: nothing is known to signal. A caller's context
// that is cancelled instead (the browser closed, Caravana shutting down, a schedule
// stopped) ends the wait the same way: the result has Cancelled and no error, and the
// command is stopped as at a deadline (stopCancelled). Errors and TimedOut are Exec's,
// except that an ErrExecFailed of the wrapper's exec is followed as above; the bare
// command's is returned. A result file that can't be read is the error.
func (d *Deployer) RunCommand(ctx context.Context, copyID, task string, command []string, limit int, id string) (ExecResult, error) {
	waits := d.Timing.withDefaults().UnansweredWaits
	now := time.Now()
	began := now
	path := nomadjob.CommandResultPath(id, now)
	cutoff := nomadjob.CommandResultCutoff(now)
	for try := 1; ; try++ {
		args := nomadjob.CommandRunArgs(path, try, cutoff, command)
		tried := time.Now()
		// stderr gets room for the wrapper's marker line, so the command keeps its whole
		// limit once the line is taken off.
		res, err := d.Exec(ctx, copyID, task, args, strings.NewReader(nomadjob.StepInput("")), limit+nomadjob.CommandMarkLen(try))
		// An exec Nomad ended with an error of its own may have started the wrapper, so it
		// isn't taken for "couldn't start": its result file is followed below, as for an
		// early answer. Any other error is returned.
		dropped := errors.Is(err, ErrExecFailed)
		if err != nil && cancelled(ctx) {
			// Exec returns the context's error whatever the wrapper did, and Nomad never
			// stops its command, so it may be running.
			return d.stopCancelled(ctx, copyID, task, path, try), nil
		}
		if err != nil && !dropped {
			return res, err
		}
		mark, rest := nomadjob.SplitCommandMark(string(res.Stderr), try)
		if mark == nomadjob.MarkStarted {
			res.Stderr = []byte(rest)
		}
		// The room is for the marker only: both streams are cut back to the limit.
		if len(res.Stderr) > limit {
			res.Stderr, res.StderrTruncated = res.Stderr[:limit], true
		}
		if len(res.Stdout) > limit {
			res.Stdout, res.StdoutTruncated = res.Stdout[:limit], true
		}
		if res.TimedOut {
			// The command ran past the limit: what it printed until then is its own.
			// A wrapper held at its read the whole limit ran nothing: stopCommand says so. The
			// wait it is said with is the limit's, not the stop's.
			waited := time.Since(tried)
			out := d.stopCommand(ctx, copyID, task, path, try)
			res.Stopped, res.NeverRan = out.stopped, out.neverRan
			if res.NeverRan {
				res.Waited = waited
			}
			return res, nil
		}
		switch {
		case mark == nomadjob.MarkStarted:
			return res, nil
		case mark == nomadjob.MarkNoInput:
			// It ran nothing: the wrapper is run again below.
		case mark == nomadjob.MarkNoResultFile:
			return d.runBare(ctx, copyID, task, command, limit)
		case !dropped && !isEarlyAnswer(res):
			// An answer that ran, without the marker: the image has no shell, or the
			// wrapper ran and Nomad closed the streams before its output was copied (it
			// returns as soon as Docker says the exec ended, lab 2026-11-13). The file
			// tells which, and a command that ran is never run again.
			text, _, err := d.readCopyFile(ctx, copyID, nomadjob.CommandResultFile(path))
			if err != nil && cancelled(ctx) {
				return d.stopCancelled(ctx, copyID, task, path, try), nil
			}
			if err != nil {
				return ExecResult{}, err
			}
			marks := nomadjob.ParseCommandResult(text, try)
			if marks.Started {
				if marks.Exit != nil {
					res.ExitCode = marks.Exit
				}
				res.OutputLost = len(res.Stdout) == 0 && len(res.Stderr) == 0
				return res, nil
			}
			if !marks.NoInput {
				return d.runBare(ctx, copyID, task, command, limit)
			}
			// The wrapper ran and said its input never arrived, but Nomad lost what it
			// printed: it ran nothing, so it is tried again as for MarkNoInput.
		default:
			// Nomad's early answer, or an exec it dropped: the file says what the wrapper did.
			answered := time.Now() // the wait for a start is counted from Nomad's answer
			marks, err := d.followCommand(ctx, copyID, nomadjob.CommandResultFile(path), try)
			switch {
			case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && !marks.Started:
				// The limit passed with no start seen. The wrapper may be held at its read, or
				// have started late: stopCommand waits for a late start, as at the limit. The wait
				// the result is said with ends at the limit, before the stop.
				waited := time.Since(answered)
				out := d.stopCommand(ctx, copyID, task, path, try)
				switch {
				case out.neverRan:
					return ExecResult{TimedOut: true, Stopped: true, NeverRan: true, Waited: waited}, nil
				case out.started:
					// It started after Caravana stopped looking, so the command ran, and the
					// stop ended it at the limit, like one followed from its start below.
					return ExecResult{TimedOut: true, OutputLost: true, Stopped: out.stopped}, nil
				}
				return notStarted(waited), nil
			case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
				return ExecResult{TimedOut: true, OutputLost: true, Stopped: d.stopCommand(ctx, copyID, task, path, try).stopped}, nil
			case err != nil && cancelled(ctx):
				return d.stopCancelled(ctx, copyID, task, path, try), nil
			case err != nil:
				return ExecResult{}, err
			case marks.Exit != nil:
				return ExecResult{ExitCode: marks.Exit, OutputLost: true}, nil
			case !marks.NoInput:
				// No start within the window, the caller's context alive: the wrapper may still
				// start, so it is never run again.
				return d.stopUnstarted(ctx, copyID, task, path, try, marks.Session, time.Since(answered)), nil
			}
		}
		// Only a wrapper that said its input never arrived gets here: it ran nothing, and
		// with no input left to wait for it never will, so nothing is stopped either.
		if try > len(waits) {
			return ExecResult{Stopped: true, NeverRan: true, Waited: time.Since(began)}, nil
		}
		if !sleep(ctx, waits[try-1]) {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return ExecResult{TimedOut: true, Stopped: true, NeverRan: true, Waited: time.Since(began)}, nil
			}
			// The try before said its input never arrived, so nothing of the command ran, and
			// the next try is never made: there is nothing to stop.
			return ExecResult{Cancelled: true, Stopped: true, NeverRan: true}, nil
		}
	}
}

// isEarlyAnswer says whether an answer without the wrapper's marker has the one shape
// Nomad's early answer has: exit 0 and nothing on either stream.
func isEarlyAnswer(res ExecResult) bool {
	return res.ExitCode != nil && *res.ExitCode == 0 && len(res.Stdout) == 0 && len(res.Stderr) == 0
}

// runBare runs the command as it is, for an image the wrapper can't run in. Its answer
// is real; exit 0 with no output, which says nothing about whether it ran, is taken
// for a success with the note UnconfirmedNoShell. A bare command has no session mark,
// so one cancelled with its context can't be stopped: the result is Cancelled, not Stopped.
func (d *Deployer) runBare(ctx context.Context, copyID, task string, command []string, limit int) (ExecResult, error) {
	res, err := d.Exec(ctx, copyID, task, command, nil, limit)
	if err != nil && cancelled(ctx) {
		return ExecResult{Cancelled: true}, nil
	}
	if err != nil {
		return res, err
	}
	if !res.TimedOut && isEarlyAnswer(res) {
		res.Unconfirmed = UnconfirmedNoShell
	}
	return res, nil
}

// followCommand watches the result file of a command Nomad answered early, whose
// wrapper may still be running, every Timing.PollGap, and returns the marks of the try
// numbered try (the file may hold those of earlier tries) as soon as they say it ended
// (Exit) or never got its input (NoInput), or the wrapper marked no start within the sum
// of Timing.UnansweredWaits (the marks last read: a session, if it marked one, and no
// start). A command that marked its start is watched until the context ends, whose error
// is returned with the marks.
func (d *Deployer) followCommand(ctx context.Context, copyID, file string, try int) (nomadjob.CommandMarks, error) {
	timing := d.Timing.withDefaults()
	var window time.Duration
	for _, wait := range timing.UnansweredWaits {
		window += wait
	}
	giveUp := time.Now().Add(window)
	var marks nomadjob.CommandMarks
	for {
		text, found, err := d.readCopyFile(ctx, copyID, file)
		if ctx.Err() != nil {
			return marks, ctx.Err()
		}
		if err != nil {
			return marks, err
		}
		if found {
			marks = nomadjob.ParseCommandResult(text, try)
			if marks.Exit != nil || marks.NoInput {
				return marks, nil
			}
		}
		if !marks.Started && !time.Now().Before(giveUp) {
			return marks, nil
		}
		if !sleep(ctx, timing.PollGap) {
			return marks, ctx.Err()
		}
	}
}

// cancelled says whether the caller's context ended by being cancelled, not by its
// deadline: nobody waits for the command any more, and Nomad doesn't stop it.
func cancelled(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.Canceled)
}

// stopCancelled is the result of a command whose caller's context was cancelled before
// it was known to have ended: it is stopped as one that ran past its deadline, so
// Cancelled, and Stopped when a check found no process of its run left. The try may
// never have started the wrapper, so unlike at a deadline the stop can find it marked
// no input, which stopCommand takes for stopped: it ran nothing (NeverRan).
func (d *Deployer) stopCancelled(ctx context.Context, copyID, task, path string, try int) ExecResult {
	out := d.stopCommand(ctx, copyID, task, path, try)
	return ExecResult{Cancelled: true, Stopped: out.stopped, NeverRan: out.neverRan}
}

// copyEnded says whether the copy is gone (Nomad has no allocation of that ID) or its
// allocation has completed or failed: its container ended, and every process of the run
// with it. It is the one proof a stop takes from the copy instead of from a count: for a
// stop that never got as far as a round, because the result file of an ended copy can't be
// read, and for a round Nomad refused because the copy is not running (stopRound). A lost
// allocation is not proof: its container may still run on a node Nomad can't reach, and
// so may the command; the same goes for any status that is not final (unknown, pending).
func (d *Deployer) copyEnded(ctx context.Context, copyID string) bool {
	alloc, _, err := d.nomad.Allocations().Info(copyID, (&api.QueryOptions{}).WithContext(ctx))
	if err != nil {
		return statusOf(err) == http.StatusNotFound
	}
	switch alloc.ClientStatus {
	case api.AllocClientStatusComplete, api.AllocClientStatusFailed:
		return true
	}
	return false
}

// stopOutcome is what a stop found out about a try of the wrapper.
type stopOutcome struct {
	// stopped says a check found no process of the run left.
	stopped bool
	// started says the result file showed the try's start mark, when the stop looked for it
	// or in the read that follows a stop of the wrapper itself (stopSession).
	started bool
	// neverRan says the stop proved the owner's command never ran: the file says the
	// wrapper got no input, or a stop that counted the wrapper found none of it left and a
	// read of the file after the stop still shows no start (stopSession).
	neverRan bool
}

// stopContext is the context of a stop: the caller's context is done by now, or about to
// be, and Nomad never stops the command by itself, so the stop has its own, bounded by
// Timing.StopWait.
func (d *Deployer) stopContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), d.Timing.withDefaults().StopWait)
}

// stopCommand stops a command whose caller's context has ended, by deadline or by
// cancel, and says what the stop found (stopOutcome). The wrapper's session mark in the
// result file names the run (nomadjob's stopScript says why that is exact). An exec can
// start late, after its deadline (lab, 2026-12-07: a hardened copy's wrapper started
// after its 4 s limit had passed), so the start mark is waited for (sessionOf); a try
// with no session mark is not stopped, unless its copy ended (copyEnded). A try the file
// says got no input ran nothing, so it is stopped, and never ran, with no stop exec. The
// rest is stopSession's.
func (d *Deployer) stopCommand(ctx context.Context, copyID, task, path string, try int) stopOutcome {
	ctx, cancel := d.stopContext(ctx)
	defer cancel()
	session, started, noInput := d.sessionOf(ctx, copyID, nomadjob.CommandResultFile(path), try)
	if noInput {
		return stopOutcome{stopped: true, neverRan: true}
	}
	if session == 0 {
		// No session to signal: unless the copy itself ended (its file can't be read then, so
		// the mark is never found), nothing is known to stop.
		return stopOutcome{stopped: d.copyEnded(ctx, copyID), started: started}
	}
	return d.stopSession(ctx, copyID, task, path, try, session, !started)
}

// stopUnstarted is the result of a followed early answer whose wrapper marked no start
// in the wait for one (followCommand), the caller's context still alive: waited is how
// long that was. The wrapper may be held at its read, or about to start, so it is stopped
// now, in leader mode, with the session followCommand read: it does not wait for a start
// mark as stopCommand does, because a command that started in that wait is running
// within its limit and must not be stopped. A wrapper that marked no session is not
// stopped: there is nothing known to signal. When the stop proves the command never ran
// (stopSession), so does the result. A wrapper that marks its start in the instant
// between the last read and the stop's first round is the one case this stop ends a
// command that started: the read after the stop shows its start, the stop could not
// prove the command never ran, and the result is still the one of a wrapper that may
// still start (not_started, "check whether it ran"), as before 4n6f. Its own words are a
// decision left to the maintainer (4n6f's review).
func (d *Deployer) stopUnstarted(ctx context.Context, copyID, task, path string, try, session int, waited time.Duration) ExecResult {
	if session == 0 {
		return notStarted(waited)
	}
	sctx, cancel := d.stopContext(ctx)
	defer cancel()
	out := d.stopSession(sctx, copyID, task, path, try, session, true)
	switch {
	case cancelled(ctx):
		return ExecResult{Cancelled: true, Stopped: out.stopped, NeverRan: out.neverRan}
	case out.neverRan:
		return ExecResult{TimedOut: errors.Is(ctx.Err(), context.DeadlineExceeded), Stopped: true, NeverRan: true, Waited: waited}
	}
	return notStarted(waited)
}

// stopSession stops the processes of the session of the try numbered try, with
// stopRounds, and says what it found (stopOutcome). A try that marked a session but no
// start has the wrapper stuck at its read, or about to start the command: leader says
// its rounds signal and count the wrapper too. The wrapper is the only process that
// could start the command, so a count of none means the command never ran and never
// will, and a wrapper that marks its start after the caller stopped looking is still
// covered, because every round signals and counts the whole session, the wrapper and
// whatever it started included. The wrapper marks its start before it runs the command,
// so one that was killed after marking it may have run it: after a proven stop in leader
// mode the file is read once more, and only a try that still has no start mark never ran
// (a read that fails proves nothing). ctx is the stop's own (stopContext).
func (d *Deployer) stopSession(ctx context.Context, copyID, task, path string, try, session int, leader bool) stopOutcome {
	out := stopOutcome{started: !leader}
	if !d.stopRounds(ctx, copyID, task, path, try, session, leader) {
		return out
	}
	out.stopped = true
	if !leader {
		return out
	}
	text, found, err := d.readCopyFile(ctx, copyID, nomadjob.CommandResultFile(path))
	if err != nil || !found {
		return out
	}
	if nomadjob.ParseCommandResult(text, try).Started {
		out.started = true
		return out
	}
	out.neverRan = true
	return out
}

// stopRounds is TERM, a wait of Timing.StopGrace, KILL, a wait of one Timing.PollGap, and
// a last round that only counts; each round says how many processes it found before it
// signalled, and the stop is done at the first that found none. It says whether a check
// found none of the run left: a round that can't be proven (stopRound) ends it, unsure.
func (d *Deployer) stopRounds(ctx context.Context, copyID, task, path string, try, session int, leader bool) bool {
	timing := d.Timing.withDefaults()
	round := 0
	left, ok := d.stopRound(ctx, copyID, task, path, try, session, leader, &round, "TERM")
	if !ok || left == 0 {
		return ok
	}
	if !sleep(ctx, timing.StopGrace) {
		return false
	}
	if left, ok = d.stopRound(ctx, copyID, task, path, try, session, leader, &round, "KILL"); !ok || left == 0 {
		return ok
	}
	if !sleep(ctx, timing.PollGap) {
		return false
	}
	left, ok = d.stopRound(ctx, copyID, task, path, try, session, leader, &round, "0")
	return ok && left == 0
}

// sessionOf waits for the start mark of the try numbered try in the command's result
// file, reading it every Timing.PollGap. With the start mark it returns the session the
// wrapper marked before it (started is true), or 0 when it marked its start without one
// (it couldn't read /proc, or didn't lead its session: there is nothing to signal). When
// the sum of Timing.UnansweredWaits passes with no start mark it returns the session the
// file marked for the try, with started false, or 0 when it marked none or the file
// can't be read. A session with no start is the wrapper's, held before the command: a
// stop round that left the wrapper out would find nothing and call a command stopped
// that starts next, so such a session is stopped with the wrapper counted (stopSession's
// leader mode). noInput is true instead when the file says the wrapper never got its
// input: it ran nothing, so there is nothing to stop.
func (d *Deployer) sessionOf(ctx context.Context, copyID, file string, try int) (session int, started, noInput bool) {
	timing := d.Timing.withDefaults()
	var window time.Duration
	for _, wait := range timing.UnansweredWaits {
		window += wait
	}
	giveUp := time.Now().Add(window)
	for {
		text, found, err := d.readCopyFile(ctx, copyID, file)
		if err != nil {
			return 0, false, false
		}
		var marks nomadjob.CommandMarks
		if found {
			marks = nomadjob.ParseCommandResult(text, try)
			if marks.Started {
				return marks.Session, true, false
			}
			if marks.NoInput {
				return 0, false, true
			}
		}
		if !time.Now().Before(giveUp) || !sleep(ctx, timing.PollGap) {
			return marks.Session, false, false
		}
	}
}

// stopRound runs the stop script with signal and returns how many processes of the run
// it found (before signalling), and false when it can't tell. The script marks what it
// found on stdout and in the result file, and Nomad can answer an exec early, with
// nothing: then the file is followed for the round's mark (followStop), as it is after
// an exec Nomad refused or dropped. A copy that is gone has no process of the run left,
// and neither has one whose allocation ended (copyEnded); one that is only not running
// (lost, pending) may still have them, so the round can't tell. A script that never got
// its input, or that marked nothing within the window, did nothing, so the round is run
// again with a new number (*round counts them for the whole stop, so a late mark of an
// earlier exec is never read as this one's), as many times as RunCommand runs the
// wrapper. Running it again is safe: it only signals the processes of the one session.
// leader says the wrapper itself is counted and signalled with them, for a try that
// marked no start (stopSession).
func (d *Deployer) stopRound(ctx context.Context, copyID, task, path string, try, session int, leader bool, round *int, signal string) (int, bool) {
	waits := d.Timing.withDefaults().UnansweredWaits
	for attempt := 0; ; attempt++ {
		*round++
		res, err := d.Exec(ctx, copyID, task, nomadjob.StopCommandArgs(path, try, session, *round, signal, leader),
			strings.NewReader(nomadjob.StepInput("")), stopOutputLimit)
		switch {
		case errors.Is(err, ErrCopyNotFound):
			// The copy is gone, and every process of the run with it.
			return 0, true
		case errors.Is(err, ErrCopyNotRunning):
			// Exec refuses any allocation that is not running, which includes ones whose container
			// may still run (lost, pending): only an ended copy is proof.
			return 0, d.copyEnded(ctx, copyID)
		case res.TimedOut:
			return 0, false
		}
		// An exec Nomad refused or dropped (err) may still have run: like an answer with no
		// mark, its round is looked for in the file, and run again when it isn't there.
		marks := nomadjob.ParseStopMarks(string(res.Stdout), try, *round)
		if !marks.Found && !marks.NoInput {
			var ok bool
			if marks, ok = d.followStop(ctx, copyID, nomadjob.CommandResultFile(path), try, *round); !ok {
				return 0, false
			}
		}
		if marks.Found {
			return marks.Left, true
		}
		if attempt >= len(waits) || !sleep(ctx, waits[attempt]) {
			return 0, false
		}
	}
}

// stopOutputLimit is the most of the stop script's stdout Caravana keeps: its one line.
const stopOutputLimit = 4096

// followStop watches the result file every Timing.PollGap for the marks of the round
// numbered round of the try numbered try, and returns them as soon as they say what the
// script found or that it never got its input, or the zero marks when there is none
// within the sum of Timing.UnansweredWaits: it never ran. ok is false when the context
// ends or the file can't be read.
func (d *Deployer) followStop(ctx context.Context, copyID, file string, try, round int) (marks nomadjob.StopMarks, ok bool) {
	timing := d.Timing.withDefaults()
	var window time.Duration
	for _, wait := range timing.UnansweredWaits {
		window += wait
	}
	giveUp := time.Now().Add(window)
	for {
		text, found, err := d.readCopyFile(ctx, copyID, file)
		if err != nil || ctx.Err() != nil {
			return nomadjob.StopMarks{}, false
		}
		if found {
			if marks = nomadjob.ParseStopMarks(text, try, round); marks.Found || marks.NoInput {
				return marks, true
			}
		}
		if !time.Now().Before(giveUp) {
			return nomadjob.StopMarks{}, true
		}
		if !sleep(ctx, timing.PollGap) {
			return nomadjob.StopMarks{}, false
		}
	}
}

// notStarted is the result of a command whose wrapper marked no start in waited:
// Nomad answered early, and the command may not have run yet, or may still start.
func notStarted(waited time.Duration) ExecResult {
	return ExecResult{Unconfirmed: UnconfirmedNotStarted, Waited: waited}
}
