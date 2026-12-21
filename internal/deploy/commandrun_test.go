package deploy

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/hashicorp/nomad/api"
)

// wrapped says whether the request is the wrapper's, and gives its result file and try.
func wrapped(req deploytest.ExecRequest) (file string, try int, ok bool) {
	// sh -c <script> caravana <file> <try> <cutoff> <command...>; the stop has the same shape, and is not the wrapper
	if nomadjob.IsStopArgs(req.Command) || len(req.Command) < 8 || req.Command[0] != "sh" || req.Command[1] != "-c" || req.Command[3] != "caravana" {
		return "", 0, false
	}
	try, _ = strconv.Atoi(req.Command[5])
	return req.Command[4], try, true
}

// markerReply is the wrapper's own answer: its marker first on stderr, then what the command did.
func markerReply(try int, stdout, stderr string, code int) deploytest.ExecReply {
	return deploytest.ExecReply{Stdout: stdout, Stderr: "caravana-started " + strconv.Itoa(try) + "\n" + stderr, ExitCode: code}
}

// stopRequest says whether the request is the stop of a command, and gives its try, round and signal.
func stopRequest(req deploytest.ExecRequest) (try, round int, signal string, ok bool) {
	if !nomadjob.IsStopArgs(req.Command) {
		return 0, 0, "", false
	}
	try, _ = strconv.Atoi(req.Command[5])
	round, _ = strconv.Atoi(req.Command[7])
	return try, round, req.Command[8], true
}

// stopLeader is the leader argument of a stop's arguments: "1" when it counts and signals the wrapper too.
func stopLeader(req deploytest.ExecRequest) string { return req.Command[9] }

// stopMark is the stop script's answer: how many processes of the run it found.
func stopMark(try, round, n int) deploytest.ExecReply {
	return deploytest.ExecReply{Stdout: fmt.Sprintf("caravana-stop %d %d %d\n", try, round, n)}
}

// stops lists the stop execs the fake got as "SIGNAL#round", oldest first.
func stops(nomad *deploytest.Nomad) []string {
	var out []string
	for _, req := range nomad.Execs() {
		if _, round, signal, ok := stopRequest(req); ok {
			out = append(out, signal+"#"+strconv.Itoa(round))
		}
	}
	return out
}

// holdingCommand scripts a command that runs past its limit: the wrapper marks its session (when session is
// not 0) and its start in the result file and holds its exec open; each stop exec is answered by stop.
func holdingCommand(nomad *deploytest.Nomad, copyID string, session int, stop func(try, round int, signal string) deploytest.ExecReply) {
	nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
		if try, round, signal, ok := stopRequest(req); ok {
			return stop(try, round, signal)
		}
		if file, try, ok := wrapped(req); ok {
			text := "caravana-started " + strconv.Itoa(try) + "\n"
			if session != 0 {
				text = "caravana-session " + strconv.Itoa(try) + " " + strconv.Itoa(session) + "\n" + text
			}
			nomad.WriteAllocFile(copyID, file, text)
			return deploytest.ExecReply{Stderr: "caravana-started " + strconv.Itoa(try) + "\n", Hold: true}
		}
		return deploytest.ExecReply{}
	})
}

// heldAtRead scripts a wrapper that Nomad started with its input open and never delivered: it marks its session
// and sits at its read, so the result file has no start mark, and its exec holds. Each stop exec is answered by stop.
func heldAtRead(nomad *deploytest.Nomad, copyID string, session int, stop func(try, round int, signal string) deploytest.ExecReply) {
	nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
		if try, round, signal, ok := stopRequest(req); ok {
			return stop(try, round, signal)
		}
		if file, try, ok := wrapped(req); ok {
			nomad.WriteAllocFile(copyID, file, "caravana-session "+strconv.Itoa(try)+" "+strconv.Itoa(session)+"\n")
			return deploytest.ExecReply{Hold: true}
		}
		return deploytest.ExecReply{}
	})
}

// answeredAtRead scripts a wrapper held at its read whose exec Nomad answered early (reply): the result file has its
// session (when session is not 0) and no start. Each stop exec is answered by stop.
func answeredAtRead(nomad *deploytest.Nomad, copyID string, session int, reply deploytest.ExecReply, stop func(try, round int, signal string) deploytest.ExecReply) {
	nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
		if try, round, signal, ok := stopRequest(req); ok {
			return stop(try, round, signal)
		}
		if file, try, ok := wrapped(req); ok {
			if session != 0 {
				nomad.WriteAllocFile(copyID, file, "caravana-session "+strconv.Itoa(try)+" "+strconv.Itoa(session)+"\n")
			}
			return reply
		}
		return deploytest.ExecReply{}
	})
}

// A command that runs past its limit is stopped with TERM, KILL and a check, and says so only when the check
// found nothing of it left.
func TestRunCommandStopsWhatRunsPastItsLimit(t *testing.T) {
	ctx := context.Background()
	run := func(d *Deployer, id string, limit time.Duration) (ExecResult, error) {
		tctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		return d.RunCommand(tctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
	}
	// left says how many processes each signal finds; "0" is the check.
	counts := func(term, kill, check int) func(int, int, string) deploytest.ExecReply {
		return func(try, round int, signal string) deploytest.ExecReply {
			n := map[string]int{"TERM": term, "KILL": kill, "0": check}[signal]
			return stopMark(try, round, n)
		}
	}

	tests := []struct {
		name        string
		stop        func(int, int, string) deploytest.ExecReply
		wantStopped bool
		wantStops   []string
	}{
		{"TERM was not enough, KILL was", counts(2, 0, 9), true, []string{"TERM#1", "KILL#2"}},
		{"TERM was enough", counts(0, 9, 9), true, []string{"TERM#1"}},
		{"TERM and KILL left something, the check found none", counts(2, 1, 0), true, []string{"TERM#1", "KILL#2", "0#3"}},
		{"the check still found a process", counts(2, 1, 1), false, []string{"TERM#1", "KILL#2", "0#3"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			holdingCommand(nomad, id, 4321, tc.stop)
			res, err := run(d, id, 100*time.Millisecond)
			if err != nil || !res.TimedOut || res.Stopped != tc.wantStopped || res.NeverRan || res.ExitCode != nil {
				t.Errorf("result = %+v, err = %v; want timed out, stopped %v, not never-ran: the command started", res, err, tc.wantStopped)
			}
			if got := stops(nomad); !slices.Equal(got, tc.wantStops) {
				t.Errorf("stops = %v, want %v", got, tc.wantStops)
			}
			for _, req := range nomad.Execs() {
				if _, _, _, ok := stopRequest(req); !ok {
					continue
				}
				if req.Stdin != nomadjob.StepInput("") {
					t.Errorf("a stop's stdin = %q, want the input end line", req.Stdin)
				}
				if req.Command[4] != nomad.Execs()[0].Command[4] || req.Command[6] != "4321" || req.Command[5] != "1" {
					t.Errorf("a stop's arguments = %q; want the wrapper's file, try 1 and session 4321", req.Command[3:])
				}
				if stopLeader(req) != "0" {
					t.Errorf("a stop of a started try has leader %q, want 0: the wrapper is left out", stopLeader(req))
				}
			}
		})
	}

	// A wrapper held at its read marked a session and no start: its stop counts and signals the wrapper too,
	// in every round, and says stopped only when that count finds none.
	for _, tc := range tests {
		t.Run("a wrapper held at its read: "+tc.name, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			heldAtRead(nomad, id, 4321, tc.stop)
			res, err := run(d, id, 100*time.Millisecond)
			// A stop that found none of the wrapper left, with no start in the file after it, proves the command never ran.
			if err != nil || !res.TimedOut || res.Stopped != tc.wantStopped || res.NeverRan != tc.wantStopped || res.ExitCode != nil || (tc.wantStopped && res.Waited <= 0) {
				t.Errorf("result = %+v, err = %v; want timed out, stopped and never ran %v, with the time waited", res, err, tc.wantStopped)
			}
			if got := stops(nomad); !slices.Equal(got, tc.wantStops) {
				t.Errorf("stops = %v, want %v", got, tc.wantStops)
			}
			for _, req := range nomad.Execs() {
				if _, _, _, ok := stopRequest(req); ok && stopLeader(req) != "1" {
					t.Errorf("a stop's leader = %q, want 1: the wrapper is counted", stopLeader(req))
				}
			}
			if n := wrapperRuns(nomad); n != 1 {
				t.Errorf("the wrapper ran %d times, want 1", n)
			}
		})
	}

	// Try 1 never got its input, so try 2 ran; try 2's wrapper sits at its read past the limit. It marked a
	// session and no start, so it is stopped with the wrapper counted, and the command ran at most never.
	t.Run("a second try held at its read is stopped, and the command never ran", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if try, round, _, ok := stopRequest(req); ok {
				if try != 2 {
					t.Errorf("a stop for try %d, want try 2", try)
				}
				return stopMark(try, round, 0)
			}
			file, try, _ := wrapped(req)
			if try == 1 {
				nomad.WriteAllocFile(id, file, "caravana-session 1 4000\ncaravana-no-input 1\n")
				return deploytest.ExecReply{Stderr: "caravana-no-input 1\n", ExitCode: 1}
			}
			nomad.WriteAllocFile(id, file, "caravana-session 1 4000\ncaravana-no-input 1\ncaravana-session 2 4321\n")
			return deploytest.ExecReply{Hold: true}
		})
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.TimedOut || !res.Stopped || !res.NeverRan || res.ExitCode != nil || res.Waited <= 0 {
			t.Errorf("result = %+v, err = %v; want timed out, stopped and never ran, with the time waited", res, err)
		}
		if n := wrapperRuns(nomad); n != 2 {
			t.Errorf("the wrapper ran %d times, want 2", n)
		}
		if got := stops(nomad); !slices.Equal(got, []string{"TERM#1"}) {
			t.Errorf("stops = %v, want one TERM round", got)
		}
		for _, req := range nomad.Execs() {
			if _, _, _, ok := stopRequest(req); ok && (stopLeader(req) != "1" || req.Command[6] != "4321") {
				t.Errorf("a stop's arguments = %q; want session 4321 and the leader", req.Command[3:])
			}
		}
	})

	t.Run("a command with no session mark is not stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 0, counts(0, 0, 0))
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.TimedOut || res.Stopped || len(stops(nomad)) != 0 {
			t.Errorf("result = %+v, err = %v, stops %v; want timed out, not stopped, no stop exec", res, err, stops(nomad))
		}
	})

	// The copy's allocation changes while the command runs, so the stop's first exec is refused because the
	// copy is not running. An ended copy (or one that is gone) has no process of the run left; a lost or
	// pending one may still run its container on a node Nomad can't reach, so nothing is proven.
	for _, tc := range []struct {
		name        string
		status      string // "" means the copy is gone
		wantStopped bool
	}{
		{"lost", "lost", false},
		{"pending", "pending", false},
		{"complete", "complete", true},
		{"failed", "failed", true},
		{"gone", "", true},
	} {
		t.Run("a copy that turned "+tc.name+" before the stop's first exec", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			holdingCommand(nomad, id, 4321, counts(0, 0, 0))
			// The copy turns once the wrapper's exec is held, so before the stop and never before the run's own lookup.
			nomad.OnExecPlayed(func(req deploytest.ExecRequest) {
				if _, _, ok := wrapped(req); !ok {
					return
				}
				if tc.status == "" {
					nomad.SetCopies("whoami")
					return
				}
				nomad.SetCopies("whoami", api.AllocationListStub{ID: id, TaskGroup: "web", ClientStatus: tc.status, JobVersion: 1})
			})
			// A limit far above the wrapper exec's round trip: the copy turns while the exec is held, and the stop
			// only starts at the limit.
			res, err := run(d, id, time.Second)
			if err != nil || !res.TimedOut || res.Stopped != tc.wantStopped {
				t.Errorf("result = %+v, err = %v; want timed out, stopped %v", res, err, tc.wantStopped)
			}
		})
	}

	t.Run("a stop round Nomad answered early is followed in the result file", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.UnansweredWaits = []time.Duration{500 * time.Millisecond} // the window must outlast the script
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 4321, func(try, round int, signal string) deploytest.ExecReply {
			file := nomad.Execs()[0].Command[4]
			time.AfterFunc(10*time.Millisecond, func() {
				// The file holds the session and start marks; the script marks its round a moment later.
				nomad.WriteAllocFile(id, file, "caravana-session 1 4321\ncaravana-started 1\n"+fmt.Sprintf("caravana-stop %d %d 0\n", try, round))
			})
			return deploytest.ExecReply{} // exit 0, no output: answered early
		})
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.TimedOut || !res.Stopped || !slices.Equal(stops(nomad), []string{"TERM#1"}) {
			t.Errorf("result = %+v, err = %v, stops %v", res, err, stops(nomad))
		}
	})

	t.Run("a round that never got its input is run again with a new round number", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 4321, func(try, round int, signal string) deploytest.ExecReply {
			if round == 1 {
				return deploytest.ExecReply{Stdout: fmt.Sprintf("caravana-stop-no-input %d %d\n", try, round), ExitCode: 1}
			}
			return stopMark(try, round, 0)
		})
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.TimedOut || !res.Stopped || !slices.Equal(stops(nomad), []string{"TERM#1", "TERM#2"}) {
			t.Errorf("result = %+v, err = %v, stops %v", res, err, stops(nomad))
		}
	})

	t.Run("a round whose no-input mark is only in the file is run again", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 4321, func(try, round int, signal string) deploytest.ExecReply {
			if round == 1 {
				file := nomad.Execs()[0].Command[4]
				nomad.WriteAllocFile(id, file, "caravana-session 1 4321\ncaravana-started 1\ncaravana-stop-no-input 1 1\n")
				return deploytest.ExecReply{}
			}
			return stopMark(try, round, 0)
		})
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.Stopped || !slices.Equal(stops(nomad), []string{"TERM#1", "TERM#2"}) {
			t.Errorf("result = %+v, err = %v, stops %v", res, err, stops(nomad))
		}
	})

	t.Run("a stop that never marks anything gives up after the tries, not stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 4321, func(int, int, string) deploytest.ExecReply { return deploytest.ExecReply{} })
		res, err := run(d, id, 100*time.Millisecond)
		tries := len(d.Timing.UnansweredWaits) + 1
		if err != nil || !res.TimedOut || res.Stopped || len(stops(nomad)) != tries {
			t.Errorf("result = %+v, err = %v, stops %v; want not stopped after %d rounds", res, err, stops(nomad), tries)
		}
	})

	t.Run("a stop Nomad keeps refusing is tried again, then not stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 4321, func(int, int, string) deploytest.ExecReply { return deploytest.ExecReply{Fail: "no such program"} })
		res, err := run(d, id, 100*time.Millisecond)
		want := len(d.Timing.withDefaults().UnansweredWaits) + 1
		if err != nil || !res.TimedOut || res.Stopped || len(stops(nomad)) != want {
			t.Errorf("result = %+v, err = %v, stops %v; want not stopped after %d tries", res, err, stops(nomad), want)
		}
	})

	t.Run("a stop refused once is tried again with a new round", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 4321, func(try, round int, _ string) deploytest.ExecReply {
			if round == 1 {
				return deploytest.ExecReply{Fail: "connection reset"}
			}
			return stopMark(try, round, 0)
		})
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.TimedOut || !res.Stopped || strings.Join(stops(nomad), " ") != "TERM#1 TERM#2" {
			t.Errorf("result = %+v, err = %v, stops %v", res, err, stops(nomad))
		}
	})

	t.Run("a copy that ended during the stop has nothing of the run left", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 4321, func(try, round int, signal string) deploytest.ExecReply {
			// TERM ended the copy's main process, and the copy with it.
			nomad.SetCopies("whoami", api.AllocationListStub{ID: id, TaskGroup: "web", ClientStatus: "complete", JobVersion: 1})
			return stopMark(try, round, 2)
		})
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.TimedOut || !res.Stopped || strings.Join(stops(nomad), " ") != "TERM#1" {
			t.Errorf("result = %+v, err = %v, stops %v", res, err, stops(nomad))
		}
	})

	t.Run("no stop before the wrapper marks its start, after its session", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.UnansweredWaits = []time.Duration{time.Second} // the window the start is waited for
		id := execCopy(nomad, "running")
		var started, stopBeforeStart atomic.Bool
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if try, round, _, ok := stopRequest(req); ok {
				if !started.Load() {
					stopBeforeStart.Store(true)
				}
				return stopMark(try, round, 0)
			}
			// The wrapper marks its session at once and its start 300 ms after the limit.
			file, try, _ := wrapped(req)
			session := fmt.Sprintf("caravana-session %d 4321\n", try)
			nomad.WriteAllocFile(id, file, session)
			go func() {
				time.Sleep(400 * time.Millisecond)
				started.Store(true)
				nomad.WriteAllocFile(id, file, session+fmt.Sprintf("caravana-started %d\n", try))
			}()
			return deploytest.ExecReply{Hold: true}
		})
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.TimedOut || !res.Stopped || stopBeforeStart.Load() {
			t.Errorf("result = %+v, err = %v, a stop before the start: %v", res, err, stopBeforeStart.Load())
		}
	})

	t.Run("a wrapper that marks its session late is waited for and stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.UnansweredWaits = []time.Duration{time.Second} // the window the mark is waited for
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if try, round, _, ok := stopRequest(req); ok {
				return stopMark(try, round, 0)
			}
			// The exec runs out of time before the wrapper has started; it starts 200 ms after the limit.
			file, try, _ := wrapped(req)
			go func() {
				time.Sleep(300 * time.Millisecond)
				nomad.WriteAllocFile(id, file, fmt.Sprintf("caravana-session %d 4321\ncaravana-started %d\n", try, try))
			}()
			return deploytest.ExecReply{Hold: true}
		})
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.TimedOut || !res.Stopped || strings.Join(stops(nomad), " ") != "TERM#1" {
			t.Errorf("result = %+v, err = %v, stops %v", res, err, stops(nomad))
		}
	})

	t.Run("a stop has its own time, StopWait", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.StopWait = 60 * time.Millisecond
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 4321, func(int, int, string) deploytest.ExecReply { return deploytest.ExecReply{Hold: true} })
		began := time.Now()
		res, err := run(d, id, 100*time.Millisecond)
		if err != nil || !res.TimedOut || res.Stopped || time.Since(began) > 2*time.Second {
			t.Errorf("result = %+v, err = %v after %v; want timed out, not stopped, within StopWait", res, err, time.Since(began))
		}
	})

	t.Run("a followed command at the deadline is stopped too", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if try, round, _, ok := stopRequest(req); ok {
				return stopMark(try, round, 0)
			}
			file, try, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, fmt.Sprintf("caravana-session %d 4321\ncaravana-started %d\n", try, try))
			return deploytest.ExecReply{} // answered early; the command goes on
		})
		res, err := run(d, id, 150*time.Millisecond)
		if err != nil || !res.TimedOut || !res.OutputLost || !res.Stopped || res.ExitCode != nil || !slices.Equal(stops(nomad), []string{"TERM#1"}) {
			t.Errorf("result = %+v, err = %v, stops %v", res, err, stops(nomad))
		}
	})

	t.Run("a dropped exec whose command runs on is followed to the deadline and stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if try, round, _, ok := stopRequest(req); ok {
				return stopMark(try, round, 0)
			}
			file, try, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, fmt.Sprintf("caravana-session %d 4321\ncaravana-started %d\n", try, try))
			return deploytest.ExecReply{Fail: "io: read/write on closed pipe"} // Nomad gave up; the command goes on
		})
		res, err := run(d, id, 150*time.Millisecond)
		if err != nil || !res.TimedOut || !res.OutputLost || !res.Stopped || res.ExitCode != nil || !slices.Equal(stops(nomad), []string{"TERM#1"}) {
			t.Errorf("result = %+v, err = %v, stops %v", res, err, stops(nomad))
		}
		if n := len(nomad.Commands()); n != 2 { // the wrapper once, the stop once
			t.Errorf("%d execs, want the wrapper's and one stop", n)
		}
	})

	t.Run("a followed command that never marked a session is not stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.UnansweredWaits = []time.Duration{300 * time.Millisecond, 300 * time.Millisecond}
		id := execCopy(nomad, "running")
		res, err := run(d, id, 150*time.Millisecond)
		if err != nil || res.Stopped || res.Unconfirmed != UnconfirmedNotStarted || len(stops(nomad)) != 0 {
			t.Errorf("result = %+v, err = %v, stops %v", res, err, stops(nomad))
		}
	})

	t.Run("a command with no shell, run bare, is never stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := wrapped(req); ok {
				return deploytest.ExecReply{Stdout: "OCI runtime exec failed: \"sh\": executable file not found\n", ExitCode: 127}
			}
			return deploytest.ExecReply{Hold: true} // the bare command runs past the limit
		})
		res, err := run(d, id, 300*time.Millisecond)
		if err != nil || !res.TimedOut || res.Stopped || len(stops(nomad)) != 0 || len(nomad.Execs()) != 2 {
			t.Errorf("result = %+v, err = %v after %d execs, stops %v; want timed out, never stopped", res, err, len(nomad.Execs()), stops(nomad))
		}
	})

	t.Run("a command that ended in time is not stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			_, try, _ := wrapped(req)
			return markerReply(try, "done\n", "", 0)
		})
		res, err := run(d, id, time.Second)
		if err != nil || res.TimedOut || res.Stopped || len(stops(nomad)) != 0 {
			t.Errorf("result = %+v, err = %v", res, err)
		}
	})
}

// wrapperRuns counts the times the owner's command was run through the wrapper.
func wrapperRuns(nomad *deploytest.Nomad) int {
	n := 0
	for _, req := range nomad.Execs() {
		if _, _, ok := wrapped(req); ok {
			n++
		}
	}
	return n
}

// A command whose caller's context is cancelled (not run out of time) is stopped like one that ran past its
// deadline, never run again, and comes back as Cancelled with no error.
func TestRunCommandStopsWhatIsCancelled(t *testing.T) {
	ctx := context.Background()
	// run runs the command and cancels it once the fake has played its reply to the first exec that at accepts (the
	// wrapper's when at is nil), after then (when not nil): the cancel comes when the command is under way, never on a
	// timer that a loaded machine reaches before the exec.
	run := func(d *Deployer, nomad *deploytest.Nomad, id string, at func(deploytest.ExecRequest) bool, then func()) (ExecResult, error) {
		cctx, cancel := context.WithCancel(ctx)
		defer cancel()
		if at == nil {
			at = func(req deploytest.ExecRequest) bool { _, _, ok := wrapped(req); return ok }
		}
		var once sync.Once
		nomad.OnExecPlayed(func(req deploytest.ExecRequest) {
			if at(req) {
				once.Do(func() {
					if then != nil {
						then()
					}
					cancel()
				})
			}
		})
		return d.RunCommand(cctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
	}
	// check says what every cancelled result has in common, and which stop execs ran.
	check := func(t *testing.T, res ExecResult, err error, wantStopped bool, wantStops []string, nomad *deploytest.Nomad) {
		t.Helper()
		if err != nil || !res.Cancelled || res.TimedOut || res.Stopped != wantStopped || res.ExitCode != nil {
			t.Errorf("result = %+v, err = %v; want cancelled, stopped %v, no exit code, no error", res, err, wantStopped)
		}
		if got := stops(nomad); !slices.Equal(got, wantStops) {
			t.Errorf("stops = %v, want %v", got, wantStops)
		}
	}
	// counts says how many processes each signal finds; "0" is the check.
	counts := func(term, kill, check int) func(int, int, string) deploytest.ExecReply {
		return func(try, round int, signal string) deploytest.ExecReply {
			n := map[string]int{"TERM": term, "KILL": kill, "0": check}[signal]
			return stopMark(try, round, n)
		}
	}

	tests := []struct {
		name        string
		stop        func(int, int, string) deploytest.ExecReply
		wantStopped bool
		wantStops   []string
	}{
		{"TERM was enough", counts(0, 9, 9), true, []string{"TERM#1"}},
		{"TERM was not enough, KILL was", counts(2, 0, 9), true, []string{"TERM#1", "KILL#2"}},
		{"the check found none after TERM and KILL", counts(2, 1, 0), true, []string{"TERM#1", "KILL#2", "0#3"}},
		{"the check still found a process", counts(2, 1, 1), false, []string{"TERM#1", "KILL#2", "0#3"}},
	}
	for _, tc := range tests {
		t.Run("a held command: "+tc.name, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			holdingCommand(nomad, id, 4321, tc.stop)
			res, err := run(d, nomad, id, nil, nil)
			check(t, res, err, tc.wantStopped, tc.wantStops, nomad)
			if n := wrapperRuns(nomad); n != 1 {
				t.Errorf("the wrapper ran %d times, want 1: the command is never run again", n)
			}
		})
	}

	t.Run("a command with no session mark is not stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 0, counts(0, 0, 0))
		res, err := run(d, nomad, id, nil, nil)
		check(t, res, err, false, nil, nomad)
	})

	// A wrapper held at its read has a session and no start: cancelled, it is stopped with the wrapper counted.
	for _, tc := range tests {
		t.Run("a wrapper held at its read: "+tc.name, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			heldAtRead(nomad, id, 4321, tc.stop)
			res, err := run(d, nomad, id, nil, nil)
			check(t, res, err, tc.wantStopped, tc.wantStops, nomad)
			if res.NeverRan != tc.wantStopped {
				t.Errorf("never ran = %v, want %v: the wrapper never marked its start", res.NeverRan, tc.wantStopped)
			}
			for _, req := range nomad.Execs() {
				if _, _, _, ok := stopRequest(req); ok && stopLeader(req) != "1" {
					t.Errorf("a stop's leader = %q, want 1: the wrapper is counted", stopLeader(req))
				}
			}
			if n := wrapperRuns(nomad); n != 1 {
				t.Errorf("the wrapper ran %d times, want 1: the command is never run again", n)
			}
		})
	}

	// A copy that ended (its container and every process of the run with it) or is gone has
	// nothing of the run left, even when the stop never found a session to signal.
	for _, tc := range []struct {
		name string
		then func(nomad *deploytest.Nomad, id string)
	}{
		{"a copy that ended", func(nomad *deploytest.Nomad, id string) {
			nomad.SetCopies("whoami", api.AllocationListStub{ID: id, TaskGroup: "web", ClientStatus: "complete", JobVersion: 1})
		}},
		{"a copy that is gone", func(nomad *deploytest.Nomad, id string) { nomad.SetCopies("whoami") }},
	} {
		t.Run(tc.name+" has nothing of the run left", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			holdingCommand(nomad, id, 0, counts(0, 0, 0))
			res, err := run(d, nomad, id, nil, func() { tc.then(nomad, id) })
			check(t, res, err, true, nil, nomad)
		})
	}

	// A lost allocation is no proof: its container may still run on a node Nomad can't reach,
	// and so may the command.
	t.Run("a copy that is lost is not proven stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		holdingCommand(nomad, id, 0, counts(0, 0, 0))
		res, err := run(d, nomad, id, nil, func() {
			nomad.SetCopies("whoami", api.AllocationListStub{ID: id, TaskGroup: "web", ClientStatus: "lost", JobVersion: 1})
		})
		check(t, res, err, false, nil, nomad)
	})

	t.Run("a wrapper that never marks its start is not stopped: it may still start", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{Hold: true} })
		res, err := run(d, nomad, id, nil, nil)
		check(t, res, err, false, nil, nomad)
		if n := wrapperRuns(nomad); n != 1 {
			t.Errorf("the wrapper ran %d times, want 1", n)
		}
	})

	t.Run("a wrapper whose file says no input ran nothing: stopped with no stop exec", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, try, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, "caravana-no-input "+strconv.Itoa(try)+"\n")
			return deploytest.ExecReply{Hold: true}
		})
		res, err := run(d, nomad, id, nil, nil)
		check(t, res, err, true, nil, nomad)
		if !res.NeverRan {
			t.Errorf("result = %+v; want never ran: the file says no input", res)
		}
		if n := wrapperRuns(nomad); n != 1 {
			t.Errorf("the wrapper ran %d times, want 1", n)
		}
	})

	t.Run("an early answer followed in the result file is stopped when cancelled", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if try, round, _, ok := stopRequest(req); ok {
				return stopMark(try, round, 0)
			}
			file, try, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, fmt.Sprintf("caravana-session %d 4321\ncaravana-started %d\n", try, try))
			return deploytest.ExecReply{} // answered early; the command goes on
		})
		res, err := run(d, nomad, id, nil, nil)
		check(t, res, err, true, []string{"TERM#1"}, nomad)
		if n := wrapperRuns(nomad); n != 1 {
			t.Errorf("the wrapper ran %d times, want 1", n)
		}
	})

	t.Run("a dropped exec followed in the result file is stopped when cancelled", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if try, round, _, ok := stopRequest(req); ok {
				return stopMark(try, round, 0)
			}
			file, try, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, fmt.Sprintf("caravana-session %d 4321\ncaravana-started %d\n", try, try))
			return deploytest.ExecReply{Fail: "io: read/write on closed pipe"}
		})
		res, err := run(d, nomad, id, nil, nil)
		check(t, res, err, true, []string{"TERM#1"}, nomad)
		if n := wrapperRuns(nomad); n != 1 {
			t.Errorf("the wrapper ran %d times, want 1", n)
		}
	})

	t.Run("a cancel in the wait before another try: nothing ran, so nothing is stopped and nothing runs again", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.UnansweredWaits = []time.Duration{5 * time.Second} // the wait the cancel interrupts
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, try, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, "caravana-no-input "+strconv.Itoa(try)+"\n")
			return deploytest.ExecReply{Stderr: "caravana-no-input " + strconv.Itoa(try) + "\n", ExitCode: 1}
		})
		began := time.Now()
		res, err := run(d, nomad, id, nil, nil)
		check(t, res, err, true, nil, nomad)
		if !res.NeverRan {
			t.Errorf("result = %+v; want never ran: the try before said its input never arrived", res)
		}
		if n := wrapperRuns(nomad); n != 1 {
			t.Errorf("the wrapper ran %d times, want 1: the cancel comes before the second try", n)
		}
		if time.Since(began) > 2*time.Second {
			t.Errorf("returned after %v, want at the cancel, not the end of the wait", time.Since(began))
		}
	})

	t.Run("a command with no shell, run bare, can't be stopped", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if _, _, ok := wrapped(req); ok {
				return deploytest.ExecReply{Stdout: "OCI runtime exec failed: \"sh\": executable file not found\n", ExitCode: 127}
			}
			return deploytest.ExecReply{Hold: true} // the bare command runs on
		})
		bare := func(req deploytest.ExecRequest) bool {
			_, _, wrapper := wrapped(req)
			_, _, _, stop := stopRequest(req)
			return !wrapper && !stop
		}
		res, err := run(d, nomad, id, bare, nil)
		check(t, res, err, false, nil, nomad)
		if n := len(nomad.Execs()); n != 2 {
			t.Errorf("%d execs, want the wrapper's and the bare command's", n)
		}
	})

	t.Run("a cancel as the answer arrives is cancelled whichever read it ends", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		cctx, cancel := context.WithCancel(ctx)
		defer cancel()
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			cancel()
			// An answer with output and no marker: the result file is read next, with the context gone.
			return deploytest.ExecReply{Stdout: "x\n", ExitCode: 3}
		})
		res, err := d.RunCommand(cctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
		if err != nil || !res.Cancelled || res.ExitCode != nil || res.Stopped {
			t.Errorf("result = %+v, err = %v; want cancelled, not stopped (the wrapper marked nothing), no error", res, err)
		}
		if n := wrapperRuns(nomad); n != 1 {
			t.Errorf("the wrapper ran %d times, want 1", n)
		}
	})
}

// A wrapper held at its input has marked a session and no start. When Nomad answered its exec early, or dropped it,
// the result file is followed, and such a wrapper is stopped, with the wrapper counted, at the end of the wait for a
// start or at the caller's deadline. A stop that finds none of it left, with no start in the file after it, proves the
// command never ran; anything less keeps the result "not started". The command is never run again.
func TestRunCommandStopsAWrapperHeldAtItsInput(t *testing.T) {
	ctx := context.Background()
	counts := func(n int) func(int, int, string) deploytest.ExecReply {
		return func(try, round int, _ string) deploytest.ExecReply { return stopMark(try, round, n) }
	}
	paths := []struct {
		name  string
		reply deploytest.ExecReply // the wrapper's exec
		waits []time.Duration      // nil: the tests' short ones
		limit time.Duration        // the caller's deadline; 0 is none
	}{
		{"answered early, the window ended", deploytest.ExecReply{}, nil, 0},
		{"dropped, the window ended", deploytest.ExecReply{Fail: "io: read/write on closed pipe"}, nil, 0},
		// The window outlasts the limit, so the deadline comes while the file is followed.
		{"answered early, the deadline came", deploytest.ExecReply{}, []time.Duration{250 * time.Millisecond}, 100 * time.Millisecond},
		{"dropped, the deadline came", deploytest.ExecReply{Fail: "io: read/write on closed pipe"}, []time.Duration{250 * time.Millisecond}, 100 * time.Millisecond},
	}
	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			timedOut := p.limit != 0
			setup := func(t *testing.T, session int, stop func(int, int, string) deploytest.ExecReply) (*Deployer, *deploytest.Nomad, string) {
				t.Helper()
				d, _, nomad := newTestDeployer(t)
				if p.waits != nil {
					d.Timing.UnansweredWaits = p.waits
				}
				id := execCopy(nomad, "running")
				answeredAtRead(nomad, id, session, p.reply, stop)
				return d, nomad, id
			}
			run := func(d *Deployer, id string) (ExecResult, error) {
				rctx := ctx
				if p.limit != 0 {
					var cancel context.CancelFunc
					rctx, cancel = context.WithTimeout(ctx, p.limit)
					defer cancel()
				}
				return d.RunCommand(rctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
			}
			// notStarted says the result is the one of a wrapper that may still start, and that it was never run again.
			notStarted := func(t *testing.T, res ExecResult, err error, nomad *deploytest.Nomad) {
				t.Helper()
				if err != nil || res.NeverRan || res.Stopped || res.TimedOut || res.ExitCode != nil || res.Unconfirmed != UnconfirmedNotStarted {
					t.Errorf("result = %+v, err = %v; want not started", res, err)
				}
				if n := wrapperRuns(nomad); n != 1 {
					t.Errorf("the wrapper ran %d times, want 1: the command is never run again", n)
				}
			}

			t.Run("a stop that finds none proves the command never ran", func(t *testing.T) {
				d, nomad, id := setup(t, 4321, counts(0))
				res, err := run(d, id)
				if err != nil || !res.NeverRan || !res.Stopped || res.TimedOut != timedOut || res.OutputLost || res.Cancelled ||
					res.ExitCode != nil || res.Unconfirmed != "" || res.Waited <= 0 {
					t.Errorf("result = %+v, err = %v; want never ran, stopped, timed out %v, with the time waited", res, err, timedOut)
				}
				// At the deadline the wait is said up to the limit, not with the stop's own wait for a
				// start (the window, 250 ms) added.
				if timedOut && res.Waited >= p.limit+100*time.Millisecond {
					t.Errorf("waited = %s, want about the limit, %s", res.Waited, p.limit)
				}
				if got := stops(nomad); !slices.Equal(got, []string{"TERM#1"}) {
					t.Errorf("stops = %v, want one TERM round", got)
				}
				for _, req := range nomad.Execs() {
					if _, _, _, ok := stopRequest(req); ok && (stopLeader(req) != "1" || req.Command[6] != "4321") {
						t.Errorf("a stop's arguments = %q; want session 4321 and the leader", req.Command[3:])
					}
				}
				if n := wrapperRuns(nomad); n != 1 {
					t.Errorf("the wrapper ran %d times, want 1: the command is never run again", n)
				}
			})

			t.Run("a stop that keeps finding the wrapper proves nothing", func(t *testing.T) {
				d, nomad, id := setup(t, 4321, counts(1))
				res, err := run(d, id)
				notStarted(t, res, err, nomad)
				if got := stops(nomad); !slices.Equal(got, []string{"TERM#1", "KILL#2", "0#3"}) {
					t.Errorf("stops = %v, want TERM, KILL and the check", got)
				}
			})

			t.Run("a stop that marks nothing proves nothing", func(t *testing.T) {
				d, nomad, id := setup(t, 4321, func(int, int, string) deploytest.ExecReply { return deploytest.ExecReply{} })
				res, err := run(d, id)
				notStarted(t, res, err, nomad)
			})

			t.Run("a wrapper that marked no session is not stopped", func(t *testing.T) {
				d, nomad, id := setup(t, 0, counts(0))
				res, err := run(d, id)
				notStarted(t, res, err, nomad)
				if got := stops(nomad); len(got) != 0 {
					t.Errorf("stops = %v, want none: there is no session to signal", got)
				}
			})

			t.Run("a read of the file after the stop that fails proves nothing", func(t *testing.T) {
				var nomadRef *deploytest.Nomad
				d, nomad, id := setup(t, 4321, func(try, round int, _ string) deploytest.ExecReply {
					nomadRef.FailFS(403) // the file can't be read after the stop's round
					return stopMark(try, round, 0)
				})
				nomadRef = nomad
				res, err := run(d, id)
				notStarted(t, res, err, nomad)
			})

			// The wrapper marks its start before it runs the command: one that marked it as it was stopped may have run it.
			t.Run("a wrapper that marks its start as it is stopped did not never run", func(t *testing.T) {
				var nomadRef *deploytest.Nomad
				var id string
				d, nomad, id := setup(t, 4321, func(try, round int, _ string) deploytest.ExecReply {
					file := nomadRef.Execs()[0].Command[4]
					nomadRef.WriteAllocFile(id, file, fmt.Sprintf("caravana-session %d 4321\ncaravana-started %d\n", try, try))
					return stopMark(try, round, 0)
				})
				nomadRef = nomad
				res, err := run(d, id)
				if res.NeverRan {
					t.Errorf("result = %+v; the wrapper marked its start, so it is not proven never to have run", res)
				}
				if n := wrapperRuns(nomad); n != 1 {
					t.Errorf("the wrapper ran %d times, want 1: the command is never run again", n)
				}
				if timedOut {
					// The limit passed and the wrapper started: the command ran, and the stop ended it at the limit.
					if err != nil || !res.TimedOut || !res.OutputLost || !res.Stopped || res.ExitCode != nil || res.Unconfirmed != "" {
						t.Errorf("result = %+v, err = %v; want timed out, output lost, stopped", res, err)
					}
					return
				}
				if err != nil || res.TimedOut || res.ExitCode != nil || res.Unconfirmed != UnconfirmedNotStarted {
					t.Errorf("result = %+v, err = %v; want not started", res, err)
				}
			})

			if p.limit == 0 {
				t.Run("a cancel during the stop is a cancelled result that says what the stop proved", func(t *testing.T) {
					cctx, cancel := context.WithCancel(ctx)
					defer cancel()
					d, _, nomad := newTestDeployer(t)
					id := execCopy(nomad, "running")
					answeredAtRead(nomad, id, 4321, p.reply, func(try, round int, _ string) deploytest.ExecReply {
						cancel()
						return stopMark(try, round, 0)
					})
					res, err := d.RunCommand(cctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
					if err != nil || !res.Cancelled || !res.Stopped || !res.NeverRan || res.TimedOut || res.ExitCode != nil {
						t.Errorf("result = %+v, err = %v; want cancelled, stopped, never ran", res, err)
					}
					if n := wrapperRuns(nomad); n != 1 {
						t.Errorf("the wrapper ran %d times, want 1", n)
					}
				})
			}
		})
	}

	// The wrapper's own exec held at its read to the limit: the same proof.
	t.Run("a wrapper whose own exec is held at its read to the limit never ran", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		// The stop waits 300 ms for a late start, which the wait the result is said with leaves out.
		d.Timing.UnansweredWaits = []time.Duration{300 * time.Millisecond}
		heldAtRead(nomad, id, 4321, counts(0))
		tctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		res, err := d.RunCommand(tctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
		if err != nil || !res.TimedOut || !res.Stopped || !res.NeverRan || res.ExitCode != nil || res.Waited <= 0 ||
			res.Waited >= 250*time.Millisecond {
			t.Errorf("result = %+v, err = %v; want timed out, stopped, never ran, with the time waited up to the limit", res, err)
		}
		if n := wrapperRuns(nomad); n != 1 {
			t.Errorf("the wrapper ran %d times, want 1", n)
		}
	})

	t.Run("a wrapper held at its read to the limit that marks its start as it is stopped did not never run", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		heldAtRead(nomad, id, 4321, func(try, round int, _ string) deploytest.ExecReply {
			file := nomad.Execs()[0].Command[4]
			nomad.WriteAllocFile(id, file, fmt.Sprintf("caravana-session %d 4321\ncaravana-started %d\n", try, try))
			return stopMark(try, round, 0)
		})
		tctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		res, err := d.RunCommand(tctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
		if err != nil || !res.TimedOut || !res.Stopped || res.NeverRan || res.ExitCode != nil {
			t.Errorf("result = %+v, err = %v; want timed out, stopped, not never ran", res, err)
		}
	})
}

// A wrapper whose input never arrived on any try ran nothing, and no try is left to start it: the result says the
// command never ran, with no stop exec.
func TestRunCommandNeverRanWhenTheInputNeverArrives(t *testing.T) {
	ctx := context.Background()
	noInput := func(nomad *deploytest.Nomad, id string) {
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, try, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, "caravana-no-input "+strconv.Itoa(try)+"\n")
			return deploytest.ExecReply{Stderr: "caravana-no-input " + strconv.Itoa(try) + "\n", ExitCode: 1}
		})
	}

	t.Run("every try", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		noInput(nomad, id)
		res, err := d.RunCommand(ctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
		tries := len(d.Timing.UnansweredWaits) + 1
		if err != nil || !res.NeverRan || !res.Stopped || res.TimedOut || res.Cancelled || res.ExitCode != nil || res.Unconfirmed != "" || res.Waited <= 0 {
			t.Errorf("result = %+v, err = %v; want never ran, stopped, with the time waited", res, err)
		}
		if n := wrapperRuns(nomad); n != tries || len(stops(nomad)) != 0 {
			t.Errorf("the wrapper ran %d times, want %d; stops %v, want none", n, tries, stops(nomad))
		}
	})

	t.Run("the deadline in the wait before another try", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.UnansweredWaits = []time.Duration{5 * time.Second} // the wait the deadline interrupts
		id := execCopy(nomad, "running")
		noInput(nomad, id)
		tctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		began := time.Now()
		res, err := d.RunCommand(tctx, id, "web", []string{"sleep", "9"}, 1024, "act_1")
		if err != nil || !res.NeverRan || !res.Stopped || !res.TimedOut || res.Cancelled || res.ExitCode != nil || res.Unconfirmed != "" || res.Waited <= 0 {
			t.Errorf("result = %+v, err = %v; want timed out, stopped, never ran, with the time waited", res, err)
		}
		if n := wrapperRuns(nomad); n != 1 || len(stops(nomad)) != 0 {
			t.Errorf("the wrapper ran %d times, want 1: the deadline comes before the second try; stops %v, want none", n, stops(nomad))
		}
		if time.Since(began) > 2*time.Second {
			t.Errorf("returned after %v, want at the deadline, not the end of the wait", time.Since(began))
		}
	})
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

	// Lab, 2026-12-07 (task gzcc): Nomad ended the exec with "io: read/write on closed pipe" 5 ms
	// into its session while the wrapper was running. It is followed like an early answer.
	t.Run("an exec Nomad drops after the wrapper started is followed to the command's exit code", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, _, _ := wrapped(req)
			nomad.WriteAllocFile(id, file, "caravana-started 1\ncaravana-exit 1 3\n")
			return deploytest.ExecReply{Fail: "io: read/write on closed pipe"}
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

	t.Run("a dropped exec whose wrapper says its input never arrived is run again", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			file, try, _ := wrapped(req)
			if try == 1 {
				nomad.WriteAllocFile(id, file, "caravana-no-input 1\n")
				return deploytest.ExecReply{Fail: "io: read/write on closed pipe"}
			}
			return markerReply(try, "ok\n", "", 0)
		})
		res, err := run(d, id)
		if err != nil || res.ExitCode == nil || *res.ExitCode != 0 || string(res.Stdout) != "ok\n" || len(nomad.Execs()) != 2 {
			t.Errorf("result = %+v, err = %v after %d execs", res, err, len(nomad.Execs()))
		}
	})

	t.Run("a dropped exec that marked nothing is not run again: not started", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Fail: "io: read/write on closed pipe"}
		})
		res, err := run(d, id)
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

	t.Run("a wrapper whose input never arrives on every try: never ran", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			_, try, _ := wrapped(req)
			return deploytest.ExecReply{Stderr: "caravana-no-input " + strconv.Itoa(try) + "\n", ExitCode: 1}
		})
		res, err := run(d, id)
		tries := len(d.Timing.UnansweredWaits) + 1
		if err != nil || res.ExitCode != nil || res.Unconfirmed != "" || !res.NeverRan || !res.Stopped || res.TimedOut || res.Cancelled || res.Waited <= 0 ||
			len(nomad.Execs()) != tries {
			t.Errorf("result = %+v, err = %v after %d execs; want never ran after %d", res, err, len(nomad.Execs()), tries)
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
