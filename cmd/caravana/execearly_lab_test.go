package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// TestExecEarlyLab proves task jjg7. Nomad can answer an alloc exec "exit 0, no output" before the command started
// (about 1 in 40 on the lab, 2026-12-06), so `sh -c 'exit 3'` by Exec is sometimes exit 0. It runs that through Exec to
// show the race in this run, then many times through Deployer.RunCommand, in a long-running busybox copy hardened and
// not, and fails on any run whose exit code isn't the command's (an early answer is followed to its real code, its
// output lost, and never taken for exit 0). In an image with no shell (traefik/whoami) the command runs bare.
//
//	CARAVANA_LAB=1 go test ./cmd/caravana -run TestExecEarlyLab -v -count=1 -timeout 20m
func TestExecEarlyLab(t *testing.T) {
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
	start := func(runID, image string, command []string, hardened bool) string {
		probe := app.App{ID: "execearly", Name: "execearly",
			Services: []app.Service{{Name: service, Image: image, Resources: app.Resources{MemoryMB: 64, MemoryMaxMB: 64}}}}
		job := nomadjob.ScheduleRunJob(probe, runID, probe.Services[0], image, command, 64, settings, nil, hardened)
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

	type sample struct {
		dur  time.Duration
		exit string
		out  int
		err  string
	}
	exec := func(alloc string, cmd []string) sample {
		t0 := time.Now()
		res, err := d.Exec(ctx, alloc, service, cmd, nil, 4096)
		s := sample{dur: time.Since(t0), out: len(res.Stdout) + len(res.Stderr)}
		if res.ExitCode != nil {
			s.exit = fmt.Sprint(*res.ExitCode)
		}
		if err != nil {
			s.err = err.Error()
		}
		return s
	}
	report := func(name string, samples []sample, early func(sample) bool) {
		var n int
		var ds, es []string
		durs := make([]time.Duration, 0, len(samples))
		for _, s := range samples {
			durs = append(durs, s.dur)
			if early(s) {
				n++
				es = append(es, fmt.Sprintf("%dms exit=%s out=%d", s.dur.Milliseconds(), s.exit, s.out))
			}
		}
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		for _, q := range []int{0, len(durs) / 2, len(durs) * 9 / 10, len(durs) - 1} {
			ds = append(ds, fmt.Sprint(durs[q].Milliseconds()))
		}
		first := samples[0]
		t.Logf("%s: %d of %d early; ms min/p50/p90/max %s; first: exit=%s out=%d err=%q; early: %s",
			name, n, len(samples), strings.Join(ds, "/"), first.exit, first.out, first.err, strings.Join(es, " | "))
	}

	// proveRun runs command through Deployer.RunCommand times times and fails on any result that took an early answer
	// for the command's end: want is the only exit code a run may have, and its stdout is wantOut unless OutputLost.
	proveRun := func(tag, alloc string, times int, command []string, want int, wantOut string) {
		lost := 0
		for i := range times {
			res, err := d.RunCommand(ctx, alloc, service, command, 4096, fmt.Sprintf("jjg7-%s-%d", strings.ReplaceAll(tag, " ", "-"), i))
			switch {
			case err != nil:
				t.Errorf("%s run %d: %v", tag, i, err)
			case res.Unconfirmed != "" || res.TimedOut || res.ExitCode == nil || *res.ExitCode != want:
				t.Errorf("%s run %d: %+v, want exit %d", tag, i, res, want)
			case res.OutputLost:
				lost++
			case !strings.Contains(string(res.Stdout)+string(res.Stderr), wantOut):
				t.Errorf("%s run %d: stdout %q stderr %q, want %q", tag, i, res.Stdout, res.Stderr, wantOut)
			}
		}
		t.Logf("%s: %d runs through RunCommand, %d followed after an early answer (output lost)", tag, times, lost)
	}

	const n = 40
	for _, hardened := range []bool{false, true} {
		alloc := start(fmt.Sprintf("bb%v", hardened), nomadjob.DefaultLingerImage, []string{"sleep", "900"}, hardened)
		tag := fmt.Sprintf("busybox hardened=%v", hardened)

		// The race itself, with Exec: an early answer of `exit 3` is exit 0.
		var fail []sample
		for range n {
			fail = append(fail, exec(alloc, []string{"sh", "-c", "exit 3"}))
		}
		report(tag+" exit 3 by Exec", fail, func(s sample) bool { return s.exit != "3" })

		// The fix, with RunCommand: never exit 0, through busybox's own sh.
		proveRun(tag+" exit 3", alloc, 2*n, []string{"sh", "-c", "echo out; exit 3"}, 3, "out")
		proveRun(tag+" echo", alloc, 10, []string{"echo", "probe"}, 0, "probe")
		proveRun(tag+" missing program", alloc, 3, []string{"caravana-no-such-program"}, 127, "not found")
	}

	// No shell in the image: RunCommand runs the command bare, and an answer with output is real.
	alloc := start("whoami", "traefik/whoami:v1.11", nil, true)
	var nosh []sample
	for range 5 {
		nosh = append(nosh, exec(alloc, []string{"sh", "-c", "true"}))
	}
	report("whoami sh by Exec", nosh, func(s sample) bool { return s.exit == "0" && s.out == 0 })
	proveRun("whoami --help", alloc, 5, []string{"/whoami", "--help"}, 0, "Usage")
}
