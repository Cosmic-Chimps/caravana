package deploy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// Steps Nomad answered before they ran. The sqlite engine (feature 029, sqliterun.go)
// and the opensearch engine (feature 061, opensearchrun.go) run their scripts with
// Nomad's alloc exec, and Nomad can answer an exec "exit 0" with no output before
// the command has started. runStepAgain, followStep and what they use are the
// two engines' one way to tell such an answer from a script that ran.

// execNoAnswer is why a step that exited 0 with nothing to show for it is
// refused; noAnswerError words the errors with it.
const execNoAnswer = "Nomad reported the command ended before it gave any output or result"

// noAnswerError is the error of a step that Nomad answered, tries times, with
// no sign that its script ran or got its input.
func noAnswerError(step string, tries int) error {
	if tries == 1 {
		return &SQLiteError{Message: step + ": no answer from the container after 1 try (" + execNoAnswer + ")"}
	}
	return &SQLiteError{Message: fmt.Sprintf("%s: no answer from the container after %d tries (%s)", step, tries, execNoAnswer)}
}

// runStepAgain runs one step in task of the copy and returns the output that
// proves the script ran: has says whether an output holds what the step reports.
// Nomad's Docker driver inspects an exec right after attaching to it, and before
// the process has started Docker says it isn't running with exit code 0, so
// Nomad answers "exit 0", with no output, and closes the streams. The command is
// not stopped: it goes on running in the container with its output lost (lab,
// 2026-12-05: a snapshot answered early had run, and a second run failed because
// the snapshot was already there), and sometimes without its standard input (lab,
// 2026-12-06: a download answered early ran without the destination's credentials
// and failed for the lack of them). An exit 0 alone proves nothing, so an answer
// without the proof is handled by what the step leaves behind:
//   - the opensearch prepare and clean (file is "") are quick and idempotent: they
//     are run again after the next of Timing.UnansweredWaits;
//   - the sqlite copy, upload, download and stage and the opensearch snapshot,
//     restore, upload and download (file is their result file) mark their start
//     there, so followStep watches the file and never runs them twice at once.
//     Each try gets its number as the command's last argument
//     (nomadjob.StepTryArg, 1, 2, ...) and its script tags its marks with
//     it, so a mark of an earlier try, left in the file, is never read as the
//     current try's. A script that never marked its start, or that marked that
//     its input never arrived (nomadjob.StepInputEnd was missing; it
//     changed nothing), did nothing and is run again, up to one more than the
//     number of UnansweredWaits tries, and then the step fails with
//     noAnswerError. A script that exits with that reason as its error is the
//     same case, answered normally.
//
// Any other outcome is as it is: an answer with markers that aren't the proof is
// returned for the caller to word, a script that started is followed until it
// ends, and a step that failed (a *SQLiteError from its exit status or time, a
// copy that is gone, Nomad refusing) is returned at once and never run again.
// A context that ends during a wait ends the step with its error. stdin is a
// string so that each try can send it again; cmd is the command without its try
// number, which runStepAgain adds when file is set.
func (d *Deployer) runStepAgain(ctx context.Context, copyID, task, step string, cmd []string, stdin string, secrets []string,
	file string, has func(nomadjob.SQLiteOutput) bool) (nomadjob.SQLiteOutput, error) {
	waits := d.Timing.withDefaults().UnansweredWaits
	for tries := 1; ; tries++ {
		run := cmd
		if file != "" {
			run = append(slices.Clone(cmd), nomadjob.StepTryArg(tries))
		}
		out, err := d.runStep(ctx, copyID, task, step, run, strings.NewReader(stdin), secrets)
		waited := false // followStep waits for its window itself
		switch {
		case isNoInput(step, err):
			// The script said so itself.
		case err != nil:
			return out, err
		default:
			if file != "" {
				if out, err = d.sqliteResult(ctx, copyID, file, out, has); err != nil {
					return out, err
				}
			}
			if has(out) {
				return out, nil
			}
			if out.HasMarker() {
				return out, nil
			}
			if file != "" {
				var started bool
				out, started, err = d.followStep(ctx, copyID, step, file, tries, has, secrets)
				if started || err != nil {
					return out, err
				}
				waited = out.NoInputTry != tries
			}
		}
		if tries > len(waits) {
			return nomadjob.SQLiteOutput{}, noAnswerError(step, tries)
		}
		if !waited && !sleep(ctx, waits[tries-1]) {
			return nomadjob.SQLiteOutput{}, ctx.Err()
		}
	}
}

// isNoInput says whether err is a script's own "<step>: the command's input did
// not arrive", the exit of one that never got its standard input
// (nomadjob.StepNoInputReason).
func isNoInput(step string, err error) bool {
	var failed *SQLiteError
	return errors.As(err, &failed) && failed.Message == step+": "+nomadjob.StepNoInputReason
}

// followStep watches the result file of a step (of either engine) Nomad answered early, whose
// script may still be running, every Timing.PollGap. It returns the file's
// output once has says the script finished, an error worded as runStep words it
// when the file says the script failed or the context ends (a deadline is
// "timed out"), and started false, without waiting any longer, when the file
// says the script never got its input (the output then has NoInputTry set), or
// when the script marked no start within the sum of Timing.UnansweredWaits: it
// never ran. A script that marked its start is watched until the context ends.
// Only the marks of the try numbered try count as started or without input: the
// file may hold those of earlier tries. A file that can't be read is an error.
func (d *Deployer) followStep(ctx context.Context, copyID, step, file string, try int, has func(nomadjob.SQLiteOutput) bool,
	secrets []string) (out nomadjob.SQLiteOutput, started bool, err error) {
	timing := d.Timing.withDefaults()
	var window time.Duration
	for _, wait := range timing.UnansweredWaits {
		window += wait
	}
	giveUp := time.Now().Add(window)
	for {
		text, found, err := d.readCopyFile(ctx, copyID, file)
		if ctx.Err() != nil {
			return nomadjob.SQLiteOutput{}, started, contextEnded(step, ctx.Err())
		}
		if err != nil {
			return nomadjob.SQLiteOutput{}, started, err
		}
		if found {
			out := nomadjob.ParseSQLiteOutput(text)
			switch {
			case has(out):
				return out, true, nil
			case out.Failed != "":
				return out, true, &SQLiteError{Message: stepReason(step, out.Failed, 1, secrets)}
			case out.NoInputTry == try:
				return out, false, nil
			case out.StartedTry == try:
				started = true
			}
		}
		if !started && !time.Now().Before(giveUp) {
			return nomadjob.SQLiteOutput{}, false, nil
		}
		if !sleep(ctx, timing.PollGap) {
			return nomadjob.SQLiteOutput{}, started, contextEnded(step, ctx.Err())
		}
	}
}

// contextEnded is the error of a step whose context ended: its deadline is
// "timed out", as runStep says of a script that ran out of time.
func contextEnded(step string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &SQLiteError{Message: step + ": timed out"}
	}
	return err
}
