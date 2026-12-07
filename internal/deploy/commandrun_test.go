package deploy

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// wrapped says whether the request is the wrapper's, and gives its result file and try.
func wrapped(req deploytest.ExecRequest) (file string, try int, ok bool) {
	// sh -c <script> caravana <file> <try> <cutoff> <command...>
	if len(req.Command) < 8 || req.Command[0] != "sh" || req.Command[1] != "-c" || req.Command[3] != "caravana" {
		return "", 0, false
	}
	try, _ = strconv.Atoi(req.Command[5])
	return req.Command[4], try, true
}

// markerReply is the wrapper's own answer: its marker first on stderr, then what the command did.
func markerReply(try int, stdout, stderr string, code int) deploytest.ExecReply {
	return deploytest.ExecReply{Stdout: stdout, Stderr: "caravana-started " + strconv.Itoa(try) + "\n" + stderr, ExitCode: code}
}

func TestRunCommand(t *testing.T) {
	ctx := context.Background()
	run := func(d *Deployer, id string) (ExecResult, error) {
		return d.RunCommand(ctx, id, "web", []string{"prog", "arg"}, 1024, "act_1")
	}

	t.Run("a real answer: the marker is taken off stderr", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			_, try, _ := wrapped(req)
			return markerReply(try, "out\n", "err\n", 3)
		})
		res, err := run(d, id)
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode == nil || *res.ExitCode != 3 || string(res.Stdout) != "out\n" || string(res.Stderr) != "err\n" ||
			res.OutputLost || res.Unconfirmed != "" || res.TimedOut {
			t.Errorf("result = %+v", res)
		}
		execs := nomad.Execs()
		if len(execs) != 1 {
			t.Fatalf("%d execs, want 1", len(execs))
		}
		file, try, ok := wrapped(execs[0])
		if !ok || try != 1 || !strings.HasPrefix(file, "/alloc/data/caravana-run-") || !strings.HasSuffix(file, "-act_1.result") {
			t.Errorf("request = %q", execs[0].Command)
		}
		if got := strings.Join(execs[0].Command[7:], "|"); got != "prog|arg" {
			t.Errorf("the command went as %q", got)
		}
		if execs[0].Stdin != nomadjob.StepInput("") {
			t.Errorf("stdin = %q, want the input end line", execs[0].Stdin)
		}
	})

	t.Run("a real exit 0 with no output is real when the marker is there", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			_, try, _ := wrapped(req)
			return markerReply(try, "", "", 0)
		})
		res, err := run(d, id)
		if err != nil || res.ExitCode == nil || *res.ExitCode != 0 || res.Unconfirmed != "" || res.OutputLost {
			t.Errorf("result = %+v, err = %v", res, err)
		}
	})

	t.Run("an early answer is followed to the command's real exit code", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.UnansweredWaits = []time.Duration{500 * time.Millisecond} // the window must outlast the wrapper's start
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, _, _ := wrapped(req)
			// The wrapper starts a moment later, and the command exits 3.
			time.AfterFunc(5*time.Millisecond, func() {
				nomad.WriteAllocFile(id, file, "caravana-started 1\n")
				time.AfterFunc(5*time.Millisecond, func() {
					nomad.WriteAllocFile(id, file, "caravana-started 1\ncaravana-exit 1 3\n")
				})
			})
			return deploytest.ExecReply{} // exit 0, no output: Nomad answered early
		})
		res, err := run(d, id)
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode == nil || *res.ExitCode != 3 || !res.OutputLost || res.Unconfirmed != "" || res.TimedOut ||
			len(res.Stdout) != 0 || len(res.Stderr) != 0 || len(nomad.Execs()) != 1 {
			t.Errorf("result = %+v after %d execs", res, len(nomad.Execs()))
		}
	})

	t.Run("an early answer that never started is not run again: not started", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		res, err := run(d, id) // the fake answers exit 0 with nothing, and no file is written
		if err != nil || res.ExitCode != nil || res.Unconfirmed != UnconfirmedNotStarted || res.OutputLost || len(nomad.Execs()) != 1 {
			t.Errorf("result = %+v, err = %v after %d execs; want not started after one", res, err, len(nomad.Execs()))
		}
	})

	t.Run("the marks of another try are not the current try's", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, try, _ := wrapped(req)
			if try == 1 {
				// The wrapper's input never arrived; the file also holds another try's exit.
				nomad.WriteAllocFile(id, file, "caravana-started 7\ncaravana-exit 7 9\ncaravana-no-input 1\n")
				return deploytest.ExecReply{}
			}
			return markerReply(try, "second\n", "", 0)
		})
		res, err := run(d, id)
		if err != nil || res.ExitCode == nil || *res.ExitCode != 0 || string(res.Stdout) != "second\n" || len(nomad.Execs()) != 2 {
			t.Errorf("result = %+v, err = %v after %d execs", res, err, len(nomad.Execs()))
		}
	})

	t.Run("a try that ran without its input is run again", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			_, try, _ := wrapped(req)
			if try == 1 {
				return deploytest.ExecReply{Stderr: "caravana-no-input 1\n", ExitCode: 1}
			}
			return markerReply(try, "ok\n", "", 0)
		})
		res, err := run(d, id)
		if err != nil || res.ExitCode == nil || *res.ExitCode != 0 || string(res.Stdout) != "ok\n" || len(nomad.Execs()) != 2 {
			t.Errorf("result = %+v, err = %v after %d execs", res, err, len(nomad.Execs()))
		}
	})

	t.Run("an early answer whose file says no input is run again", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, try, _ := wrapped(req)
			if try == 1 {
				nomad.WriteAllocFile(id, file, "caravana-no-input 1\n")
				return deploytest.ExecReply{}
			}
			return markerReply(try, "ok\n", "", 0)
		})
		res, err := run(d, id)
		if err != nil || string(res.Stdout) != "ok\n" || len(nomad.Execs()) != 2 {
			t.Errorf("result = %+v, err = %v after %d execs", res, err, len(nomad.Execs()))
		}
	})

	t.Run("an answer that lost the no-input mark but whose file has it is run again, never bare", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, try, ok := wrapped(req)
			if !ok {
				t.Errorf("the command ran bare: %q", req.Command)
				return deploytest.ExecReply{}
			}
			if try == 1 {
				// The wrapper exited 1 for a missing input, and Nomad lost its stderr.
				nomad.WriteAllocFile(id, file, "caravana-no-input 1\n")
				return deploytest.ExecReply{ExitCode: 1}
			}
			return markerReply(try, "ok\n", "", 0)
		})
		res, err := run(d, id)
		if err != nil || res.ExitCode == nil || *res.ExitCode != 0 || string(res.Stdout) != "ok\n" || res.Unconfirmed != "" || len(nomad.Execs()) != 2 {
			t.Errorf("result = %+v, err = %v after %d execs", res, err, len(nomad.Execs()))
		}
	})

	t.Run("a wrapper whose input never arrives on every try: not started", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			_, try, _ := wrapped(req)
			return deploytest.ExecReply{Stderr: "caravana-no-input " + strconv.Itoa(try) + "\n", ExitCode: 1}
		})
		res, err := run(d, id)
		tries := len(d.Timing.UnansweredWaits) + 1
		if err != nil || res.ExitCode != nil || res.Unconfirmed != UnconfirmedNotStarted || len(nomad.Execs()) != tries {
			t.Errorf("result = %+v, err = %v after %d execs; want not started after %d", res, err, len(nomad.Execs()), tries)
		}
	})

	t.Run("no shell: an answer with output and no marker runs the command bare", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := wrapped(req); ok {
				return deploytest.ExecReply{Stdout: "OCI runtime exec failed: \"sh\": executable file not found\n", ExitCode: 127}
			}
			return deploytest.ExecReply{Stdout: "hello\n", ExitCode: 0}
		})
		res, err := run(d, id)
		if err != nil || res.ExitCode == nil || *res.ExitCode != 0 || string(res.Stdout) != "hello\n" || res.Unconfirmed != "" {
			t.Fatalf("result = %+v, err = %v", res, err)
		}
		execs := nomad.Execs()
		if len(execs) != 2 || strings.Join(execs[1].Command, "|") != "prog|arg" {
			t.Errorf("execs = %+v; want the wrapper, then the bare command", execs)
		}
	})

	t.Run("no shell: a bare command that answers exit 0 with nothing is exit 0 with the note", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := wrapped(req); ok {
				return deploytest.ExecReply{Stdout: "OCI runtime exec failed\n", ExitCode: 127}
			}
			return deploytest.ExecReply{}
		})
		res, err := run(d, id)
		if err != nil || res.ExitCode == nil || *res.ExitCode != 0 || res.Unconfirmed != UnconfirmedNoShell || len(nomad.Execs()) != 2 {
			t.Errorf("result = %+v, err = %v after %d execs", res, err, len(nomad.Execs()))
		}
	})

	t.Run("no shell: a bare command with a real exit code is real", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := wrapped(req); ok {
				return deploytest.ExecReply{Stdout: "OCI runtime exec failed\n", ExitCode: 127}
			}
			return deploytest.ExecReply{ExitCode: 4}
		})
		res, err := run(d, id)
		if err != nil || res.ExitCode == nil || *res.ExitCode != 4 || res.Unconfirmed != "" {
			t.Errorf("result = %+v, err = %v", res, err)
		}
	})

	t.Run("a wrapper that can't write its file runs the command bare", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := wrapped(req); ok {
				return deploytest.ExecReply{Stderr: "caravana-no-result-file\n", ExitCode: 1}
			}
			return deploytest.ExecReply{Stdout: "hello\n"}
		})
		res, err := run(d, id)
		if err != nil || string(res.Stdout) != "hello\n" || res.Unconfirmed != "" || len(nomad.Execs()) != 2 {
			t.Errorf("result = %+v, err = %v after %d execs", res, err, len(nomad.Execs()))
		}
	})

	t.Run("a real answer that lost its output and its marker is not run again", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			// The wrapper ran and the command exited 3, but Nomad closed the streams first.
			file, _, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, "caravana-started 1\ncaravana-exit 1 3\n")
			return deploytest.ExecReply{ExitCode: 3}
		})
		res, err := run(d, id)
		if err != nil || res.ExitCode == nil || *res.ExitCode != 3 || !res.OutputLost || res.Unconfirmed != "" {
			t.Errorf("result = %+v, err = %v", res, err)
		}
		if n := len(nomad.Execs()); n != 1 {
			t.Errorf("%d execs, want 1: a command that ran is never run again", n)
		}
	})

	t.Run("a deadline before any start is not started, not timed out", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.UnansweredWaits = []time.Duration{time.Second, time.Second}
		id := execCopy(nomad, "running")
		tctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer cancel()
		res, err := d.RunCommand(tctx, id, "web", []string{"prog"}, 1024, "act_1")
		if err != nil || res.TimedOut || res.ExitCode != nil || res.Unconfirmed != UnconfirmedNotStarted || len(nomad.Execs()) != 1 {
			t.Errorf("result = %+v, err = %v", res, err)
		}
	})

	t.Run("a followed command past the deadline is timed out, its output lost", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, _, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, "caravana-started 1\n")
			return deploytest.ExecReply{}
		})
		tctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer cancel()
		res, err := d.RunCommand(tctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
		if err != nil || !res.TimedOut || !res.OutputLost || res.ExitCode != nil {
			t.Errorf("result = %+v, err = %v", res, err)
		}
	})

	t.Run("the marker takes nothing of the command's own stderr limit", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		full := strings.Repeat("e", 1024) // exactly the limit
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			_, try, _ := wrapped(req)
			return markerReply(try, strings.Repeat("o", 1030), full, 0)
		})
		res, err := run(d, id)
		if err != nil || string(res.Stderr) != full || res.StderrTruncated || len(res.Stdout) != 1024 || !res.StdoutTruncated {
			t.Errorf("stderr %d bytes (cut %v), stdout %d bytes (cut %v), err %v; want stderr whole, stdout cut at 1024",
				len(res.Stderr), res.StderrTruncated, len(res.Stdout), res.StdoutTruncated, err)
		}
	})

	t.Run("a command that times out in the exec keeps its output without the marker", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stderr: "caravana-started 1\npartial", Hold: true}
		})
		tctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		res, err := d.RunCommand(tctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
		if err != nil || !res.TimedOut || string(res.Stderr) != "partial" {
			t.Errorf("result = %+v (stderr %q), err = %v; want timed out with stderr %q", res, res.Stderr, err, "partial")
		}
	})

	t.Run("a command that times out in the exec is timed out", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{Hold: true} })
		tctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		res, err := d.RunCommand(tctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
		if err != nil || !res.TimedOut || res.OutputLost {
			t.Errorf("result = %+v, err = %v", res, err)
		}
	})

	t.Run("a copy that isn't running is the error Exec gives", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "complete")
		if _, err := run(d, id); err == nil {
			t.Error("no error for a copy that isn't running")
		}
	})
}
