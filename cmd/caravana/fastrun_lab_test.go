package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// TestFastRunLab probes task z444: a schedule run whose command ends at once keeps its output (Nomad's docker driver
// loses it otherwise, hashicorp/nomad#6931; the linger wrapper of internal/nomadjob/linger.go keeps the container
// alive two seconds longer). It registers 50 runs of `echo probe-out; echo probe-err >&2`, 25 of them hardened and
// 25 not, ten at a time, and fails listing every run whose stdout lacks probe-out or whose stderr lacks probe-err.
// One more run names a program that isn't in the image and must come back as StartProgramNotFound.
//
// It talks to the lab's Nomad directly (NOMAD_ADDR and NOMAD_TOKEN, from `deploy/dev/lab.sh env`) and registers
// through Deployer.StartScheduleRun, so the job is what Caravana registers. Like every lab test it takes the lab lock:
//
//	CARAVANA_LAB=1 go test ./cmd/caravana -run TestFastRunLab -v -count=1 -timeout 20m
func TestFastRunLab(t *testing.T) {
	if os.Getenv("CARAVANA_LAB") != "1" {
		t.Skip("set CARAVANA_LAB=1 (and NOMAD_ADDR/NOMAD_TOKEN from deploy/dev/lab.sh env) to run against the lab")
	}
	addr, token := os.Getenv("NOMAD_ADDR"), os.Getenv("NOMAD_TOKEN")
	if addr == "" {
		t.Fatal("NOMAD_ADDR is empty; run: eval \"$(deploy/dev/lab.sh env)\"")
	}
	nomad, err := deploy.NewNomadClient(addr, token)
	if err != nil {
		t.Fatal(err)
	}
	settings := nomadjob.Settings{Entrypoint: "websecure", DefaultCPUMHz: 100, DefaultMemoryMB: 64, DefaultMemoryMaxMB: 256}
	d := deploy.New(nomad, nil, settings)

	const (
		runs     = 50
		parallel = 10
		service  = "probe"
	)
	image := nomadjob.DefaultLingerImage // busybox 1.37 musl, the image the probe's commands run in
	probe := app.App{
		ID:       "fastrun",
		Name:     "fastrun",
		Services: []app.Service{{Name: service, Image: image}},
	}

	// run registers one run, waits until its allocation is terminal and returns its state and output.
	run := func(ctx context.Context, runID string, command []string, hardened bool) (deploy.RunState, string, string, error) {
		job := nomadjob.ScheduleRunJob(probe, runID, probe.Services[0], image, command, 32, settings, nil, hardened)
		jobID := *job.ID
		if err := d.StartScheduleRun(ctx, job, nil); err != nil {
			return deploy.RunState{}, "", "", fmt.Errorf("start %s: %w", jobID, err)
		}
		defer func() {
			purge, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			_ = d.PurgeScheduleRun(purge, jobID)
		}()
		for {
			st, err := d.ScheduleRunState(ctx, jobID, service)
			if err != nil {
				return deploy.RunState{}, "", "", fmt.Errorf("state of %s: %w", jobID, err)
			}
			if st.Terminal {
				stdout, stderr, _, _, err := d.ScheduleRunOutput(ctx, st.AllocID, service)
				if err != nil {
					return st, "", "", fmt.Errorf("output of %s: %w", jobID, err)
				}
				return st, string(stdout), string(stderr), nil
			}
			select {
			case <-ctx.Done():
				return st, "", "", fmt.Errorf("%s did not end: %w", jobID, ctx.Err())
			case <-time.After(500 * time.Millisecond):
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	var (
		mu     sync.Mutex
		failed []string
		wg     sync.WaitGroup
		slots  = make(chan struct{}, parallel)
	)
	command := []string{"sh", "-c", "echo probe-out; echo probe-err >&2"}
	for i := range runs {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			hardened := i%2 == 0
			runID := fmt.Sprintf("fast%03d", i)
			st, stdout, stderr, err := run(ctx, runID, command, hardened)
			var problems []string
			switch {
			case err != nil:
				problems = append(problems, err.Error())
			default:
				if !strings.Contains(stdout, "probe-out") {
					problems = append(problems, fmt.Sprintf("stdout = %q", stdout))
				}
				if !strings.Contains(stderr, "probe-err") {
					problems = append(problems, fmt.Sprintf("stderr = %q", stderr))
				}
				if st.ExitCode == nil || *st.ExitCode != 0 {
					problems = append(problems, fmt.Sprintf("exit code = %v, start failed = %v", st.ExitCode, st.StartFailed))
				}
			}
			if len(problems) > 0 {
				mu.Lock()
				failed = append(failed, fmt.Sprintf("%s (hardened %v): %s", runID, hardened, strings.Join(problems, "; ")))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Strings(failed)
	if len(failed) > 0 {
		t.Errorf("%d of %d runs lost their output or failed:\n%s", len(failed), runs, strings.Join(failed, "\n"))
	}

	// A program that isn't in the image: the wrapper's marker makes it a start failure, as Docker's refusal was.
	st, stdout, stderr, err := run(ctx, "nosuch", []string{"nosuch-program"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !st.StartFailed || st.StartFailure != deploy.StartProgramNotFound || st.ExitCode != nil {
		t.Errorf("a program that isn't in the image: state = %+v (stdout %q, stderr %q), want StartFailed, %s and no exit code",
			st, bytes.TrimSpace([]byte(stdout)), bytes.TrimSpace([]byte(stderr)), deploy.StartProgramNotFound)
	}
}
