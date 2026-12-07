package deploy

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// A command of the owner's (Run a command, feature 020.5, and a schedule that runs in
// a copy, feature 040) can't be a script that marks its start as the backup steps are
// (steprun.go), so RunCommand runs it through nomadjob's wrapper, which does. The
// problem is the same: Nomad's Docker driver can answer an exec "exit 0" with no
// output before the command has started, and the command then runs on with its
// output lost (lab, 2026-12-06: 8 of 320 execs of busybox, one at a time; 2 of them
// `sh -c 'exit 3'`). Any output, or an exit code other than 0, proves an answer is
// real; only exit 0 with nothing at all is ambiguous.

// RunCommand runs command in the task of the copy as Exec does, and never takes an
// early answer for the command's end. id is the action's ID, which names the
// wrapper's result file. The owner's command is never run twice: a try is made
// again only when the wrapper proved it ran nothing (its input never arrived), up
// to one more than the number of Timing.UnansweredWaits. What the answer holds
// decides:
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
//   - exit 0 with no output and no marker: Nomad answered early. The wrapper's
//     result file is followed (followCommand): its exit mark is the command's exit
//     code (OutputLost is set, the output is gone), and a start with no end is
//     followed until the context ends (TimedOut, OutputLost). A wrapper that marked
//     no start within the sum of UnansweredWaits, or before the caller's deadline,
//     may still start: it is never run again, and the result has ExitCode nil and
//     Unconfirmed UnconfirmedNotStarted.
//
// A followed command past the deadline is not stopped: its exec has already
// returned, so it runs on in the copy. Errors and TimedOut are Exec's. A result
// file that can't be read is the error. The caller's context ends the wait.
func (d *Deployer) RunCommand(ctx context.Context, copyID, task string, command []string, limit int, id string) (ExecResult, error) {
	waits := d.Timing.withDefaults().UnansweredWaits
	now := time.Now()
	began := now
	path := nomadjob.CommandResultPath(id, now)
	cutoff := nomadjob.CommandResultCutoff(now)
	for try := 1; ; try++ {
		args := nomadjob.CommandRunArgs(path, try, cutoff, command)
		// stderr gets room for the wrapper's marker line, so the command keeps its whole
		// limit once the line is taken off.
		res, err := d.Exec(ctx, copyID, task, args, strings.NewReader(nomadjob.StepInput("")), limit+nomadjob.CommandMarkLen(try))
		if err != nil {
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
			return res, nil
		}
		noInput := false
		switch {
		case mark == nomadjob.MarkStarted:
			return res, nil
		case mark == nomadjob.MarkNoInput:
			noInput = true
		case mark == nomadjob.MarkNoResultFile:
			return d.runBare(ctx, copyID, task, command, limit)
		case !isEarlyAnswer(res):
			// An answer that ran, without the marker: the image has no shell, or the
			// wrapper ran and Nomad closed the streams before its output was copied (it
			// returns as soon as Docker says the exec ended, lab 2026-11-13). The file
			// tells which, and a command that ran is never run again.
			text, _, err := d.readCopyFile(ctx, copyID, nomadjob.CommandResultFile(path))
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
			noInput = true
		default:
			answered := time.Now() // the wait for a start is counted from Nomad's early answer
			marks, err := d.followCommand(ctx, copyID, nomadjob.CommandResultFile(path), try)
			switch {
			case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && !marks.Started:
				return notStarted(time.Since(answered)), nil
			case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
				return ExecResult{TimedOut: true, OutputLost: true}, nil
			case err != nil:
				return ExecResult{}, err
			case marks.Exit != nil:
				return ExecResult{ExitCode: marks.Exit, OutputLost: true}, nil
			case !marks.NoInput:
				// No start within the window: it may still start, so it is never run again.
				return notStarted(time.Since(answered)), nil
			}
			noInput = true
		}
		// Only a wrapper that said its input never arrived gets here: it ran nothing.
		if !noInput || try > len(waits) {
			return notStarted(time.Since(began)), nil
		}
		if !sleep(ctx, waits[try-1]) {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return notStarted(time.Since(began)), nil
			}
			return ExecResult{}, ctx.Err()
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
// for a success with the note UnconfirmedNoShell.
func (d *Deployer) runBare(ctx context.Context, copyID, task string, command []string, limit int) (ExecResult, error) {
	res, err := d.Exec(ctx, copyID, task, command, nil, limit)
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
// of Timing.UnansweredWaits (the zero marks: it never ran). A command that marked its
// start is watched until the context ends, whose error is returned with the marks.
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
			return nomadjob.CommandMarks{}, nil
		}
		if !sleep(ctx, timing.PollGap) {
			return marks, ctx.Err()
		}
	}
}

// notStarted is the result of a command whose wrapper marked no start in waited:
// Nomad answered early, and the command may not have run yet, or may still start.
func notStarted(waited time.Duration) ExecResult {
	return ExecResult{Unconfirmed: UnconfirmedNotStarted, Waited: waited}
}
