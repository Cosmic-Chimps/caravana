package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// TestStopAtLimitLab proves task pp6d. Nomad never stops a command whose exec reaches its deadline (lab, 2026-12-07:
// a timed-out `sleep` ran on), so Deployer.RunCommand stops a command that runs past its limit itself, by the
// wrapper's session. In a long-running busybox copy, hardened and not, it runs commands that outlive a short limit:
// one whose shell leaves a grandchild (TERM to the child alone would leave it), and one that ignores TERM (only the
// KILL round ends it). Every run must come back TimedOut and Stopped, and afterwards no process of it may be left in
// the copy. A run that Nomad answered early is followed and stopped the same way (OutputLost); how many there were
// is logged, as an early answer can't be made on purpose. Task b44w adds the same commands cancelled with their
// context after 3 s instead of reaching a deadline: each must come back Cancelled and Stopped, with nothing left.
// A wrapper held at its input (a session mark, no start; task pgrh) is stopped with the wrapper counted and comes back
// NeverRan, still TimedOut or Cancelled and Stopped. It can't be made on purpose either: each run whose result file has
// stop marks and no start for its last try, or that says NeverRan, is logged with its whole file, and counted.
//
//	CARAVANA_LAB=1 go test ./cmd/caravana -run TestStopAtLimitLab -v -count=1 -timeout 20m
func TestStopAtLimitLab(t *testing.T) {
	if os.Getenv("CARAVANA_LAB") != "1" {
		t.Skip("set CARAVANA_LAB=1 (and NOMAD_ADDR/NOMAD_TOKEN from deploy/dev/lab.sh env) to run against the lab")
	}
	nomad, err := deploy.NewNomadClient(os.Getenv("NOMAD_ADDR"), os.Getenv("NOMAD_TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	settings := nomadjob.Settings{Entrypoint: "websecure", DefaultCPUMHz: 100, DefaultMemoryMB: 64, DefaultMemoryMaxMB: 256}
	d := deploy.New(nomad, nil, settings)
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Minute)
	defer cancel()

	const service = "probe"
	start := func(runID string, hardened bool) string {
		image := nomadjob.DefaultLingerImage
		probe := app.App{ID: "stopatlimit", Name: "stopatlimit",
			Services: []app.Service{{Name: service, Image: image, Resources: app.Resources{MemoryMB: 64, MemoryMaxMB: 64}}}}
		job := nomadjob.ScheduleRunJob(probe, runID, probe.Services[0], image, []string{"sleep", "900"}, 64, settings, nil, hardened)
		if err := d.StartScheduleRun(ctx, job, nil); err != nil {
			t.Fatalf("start %s: %v", runID, err)
		}
		t.Cleanup(func() {
			purge, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = d.PurgeScheduleRun(purge, *job.ID)
		})
		for {
			st, err := d.ScheduleRunState(ctx, *job.ID, service)
			if err != nil {
				t.Fatal(err)
			}
			if st.AllocID != "" && st.ClientStatus == "running" {
				time.Sleep(3 * time.Second)
				return st.AllocID
			}
			if st.Terminal {
				t.Fatalf("%s ended: %+v", runID, st)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	// left lists the copy's processes whose command line holds mark. ps always prints its header, so an answer with no
	// output is Nomad's early answer (CLAUDE.md "Exec"), and ps runs again.
	left := func(alloc, mark string) []string {
		var res deploy.ExecResult
		var err error
		for range 5 {
			res, err = d.Exec(ctx, alloc, service, []string{"ps", "-o", "pid,args"}, nil, 65536)
			if err != nil || len(res.Stdout) > 0 {
				break
			}
		}
		if err != nil || res.ExitCode == nil || *res.ExitCode != 0 || len(res.Stdout) == 0 {
			t.Fatalf("ps: %+v, %v", res, err)
		}
		var out []string
		for line := range strings.Lines(string(res.Stdout)) {
			if strings.Contains(line, mark) && !strings.Contains(line, "ps -o") {
				out = append(out, strings.TrimSpace(line))
			}
		}
		return out
	}

	// resultFile is the wrapper's result file of the run named id. The file always holds the session mark, so an answer
	// with no output is Nomad's early one, and cat runs again.
	resultFile := func(alloc, id string) string {
		var res deploy.ExecResult
		var err error
		for range 5 {
			res, err = d.Exec(ctx, alloc, service, []string{"sh", "-c", "cat /alloc/data/caravana-run-*-" + id + ".result"}, nil, 4096)
			if err != nil || len(res.Stdout) > 0 {
				break
			}
		}
		if err != nil {
			return fmt.Sprintf("(unreadable: %v)", err)
		}
		return string(res.Stdout)
	}
	// held says whether the run was held at its input: Caravana says it never ran, or the file shows stop marks for its
	// last try and no start. It returns the whole file for the log.
	held := func(alloc, id string, res deploy.ExecResult) (string, bool) {
		text := resultFile(alloc, id)
		last := 0
		for line := range strings.Lines(text) {
			if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "caravana-session" {
				if try, err := strconv.Atoi(fields[1]); err == nil {
					last = max(last, try)
				}
			}
		}
		stopped := false
		for line := range strings.Lines(text) {
			if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "caravana-stop" && fields[1] == strconv.Itoa(last) {
				stopped = true
			}
		}
		return text, res.NeverRan || (last > 0 && stopped && !nomadjob.ParseCommandResult(text, last).Started)
	}

	const runs = 12
	for _, hardened := range []bool{false, true} {
		alloc := start(fmt.Sprintf("stop%v", hardened), hardened)
		followed, heldCases := 0, 0
		for i := range runs {
			// A unique sleep names the run's processes in ps; every other run ignores TERM.
			secs := fmt.Sprint(400 + i)
			script := "sleep " + secs + "; echo after"
			if i%2 == 1 {
				script = "trap '' TERM; sleep " + secs + "; echo after"
			}
			limit, stop := context.WithTimeout(ctx, 4*time.Second)
			t0 := time.Now()
			res, err := d.RunCommand(limit, alloc, service, []string{"sh", "-c", script}, 4096, fmt.Sprintf("pp6d-%v-%d", hardened, i))
			stop()
			took := time.Since(t0)
			switch {
			case err != nil:
				t.Errorf("hardened=%v run %d: %v", hardened, i, err)
			case !res.TimedOut || !res.Stopped:
				t.Errorf("hardened=%v run %d (%q): %+v, want TimedOut and Stopped", hardened, i, script, res)
				// What the wrapper and the stop rounds marked, for the reason.
				file, ferr := d.Exec(ctx, alloc, service, []string{"sh", "-c", fmt.Sprintf("cat /alloc/data/caravana-run-*-pp6d-%v-%d.result", hardened, i)}, nil, 4096)
				t.Logf("its result file: %q (%v)", file.Stdout, ferr)
			}
			if res.OutputLost {
				followed++
			}
			if text, ok := held(alloc, fmt.Sprintf("pp6d-%v-%d", hardened, i), res); ok {
				heldCases++
				t.Logf("hardened=%v run %d: held at its input: NeverRan=%v, its result file:\n%s", hardened, i, res.NeverRan, text)
			}
			if procs := left(alloc, "sleep "+secs); len(procs) > 0 {
				t.Errorf("hardened=%v run %d (%q): still running after the stop: %q", hardened, i, script, procs)
			}
			t.Logf("hardened=%v run %d (%q): TimedOut=%v Stopped=%v OutputLost=%v NeverRan=%v in %s", hardened, i, script,
				res.TimedOut, res.Stopped, res.OutputLost, res.NeverRan, took.Round(100*time.Millisecond))
		}
		t.Logf("hardened=%v: %d runs stopped at their limit, %d of them followed after an early answer, %d held at their input", hardened, runs, followed, heldCases)

		// Task b44w: a command whose caller's context is cancelled (the browser closed, a Stop, Caravana ending) is stopped
		// the same way. Same copy, same kinds of command; every run must come back Cancelled and Stopped with no error and
		// no exit code, and nothing of it may be left.
		cancelHeld := 0
		for i := range runs {
			secs := fmt.Sprint(500 + i)
			script := "sleep " + secs + "; echo after"
			if i%2 == 1 {
				script = "trap '' TERM; sleep " + secs + "; echo after"
			}
			runCtx, cancelRun := context.WithCancel(ctx)
			time.AfterFunc(3*time.Second, cancelRun)
			t0 := time.Now()
			res, err := d.RunCommand(runCtx, alloc, service, []string{"sh", "-c", script}, 4096, fmt.Sprintf("b44w-%v-%d", hardened, i))
			cancelRun()
			took := time.Since(t0)
			switch {
			case err != nil:
				t.Errorf("hardened=%v cancelled run %d: %v", hardened, i, err)
			case !res.Cancelled || !res.Stopped || res.TimedOut || res.ExitCode != nil:
				t.Errorf("hardened=%v cancelled run %d (%q): %+v, want Cancelled and Stopped", hardened, i, script, res)
				file, ferr := d.Exec(ctx, alloc, service, []string{"sh", "-c", fmt.Sprintf("cat /alloc/data/caravana-run-*-b44w-%v-%d.result", hardened, i)}, nil, 4096)
				t.Logf("its result file: %q (%v)", file.Stdout, ferr)
			}
			if procs := left(alloc, "sleep "+secs); len(procs) > 0 {
				t.Errorf("hardened=%v cancelled run %d (%q): still running after the stop: %q", hardened, i, script, procs)
			}
			if text, ok := held(alloc, fmt.Sprintf("b44w-%v-%d", hardened, i), res); ok {
				cancelHeld++
				t.Logf("hardened=%v cancelled run %d: held at its input: NeverRan=%v, its result file:\n%s", hardened, i, res.NeverRan, text)
			}
			t.Logf("hardened=%v cancelled run %d (%q): Cancelled=%v Stopped=%v NeverRan=%v in %s", hardened, i, script,
				res.Cancelled, res.Stopped, res.NeverRan, took.Round(100*time.Millisecond))
		}
		t.Logf("hardened=%v: %d runs stopped after a cancel, %d held at their input", hardened, runs, cancelHeld)
	}
}
