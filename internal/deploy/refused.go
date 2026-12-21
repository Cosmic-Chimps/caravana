package deploy

import (
	"context"
	"strings"
	"sync"

	"github.com/hashicorp/nomad/api"
)

// connRefused is how Go's dialer words ECONNREFUSED. Nomad's TCP and HTTP checks put the dial error
// in their output as it came: "dial tcp 10.99.0.1:28513: connect: connection refused", or
// "nomad: Get \"http://…\": dial tcp …: connect: connection refused".
//
// In a bridge network the check reaches the copy's own address, so an app that listens only on
// 127.0.0.1 (a dev server: Vite, Astro, Next dev, Flask's default) refuses it, and the check fails
// with exactly this.
const connRefused = "connect: connection refused"

// checksRefused says a failing check's last output is a refused connection. It is pure.
func checksRefused(checks api.AllocCheckStatuses) bool {
	for _, ch := range checks {
		if ch.Status != "success" && strings.Contains(ch.Output, connRefused) {
			return true
		}
	}
	return false
}

// RefusedChecks reads the checks of jobID's copies at jobVersion whose service task is running, and
// returns the services (task groups) with a copy whose failing check last said the connection was
// refused. read is false when no such copy's checks could be read, so the caller keeps what it saw
// before.
//
// Nomad purges a copy's check results when it stops the copy, and a rollout that fails on its health
// checks stops them at once (auto-revert), so this is read while the rollout goes, not after it
// failed. An error is returned only when the copies can't be listed; a copy whose checks can't be
// read is skipped.
func (d *Deployer) RefusedChecks(ctx context.Context, jobID string, jobVersion uint64) (refused map[string]bool, read bool, err error) {
	ctx, done := limitRead(ctx)
	defer done()
	stubs, _, err := d.nomad.Jobs().Allocations(jobID, false, (&api.QueryOptions{}).WithContext(ctx))
	if err != nil {
		return nil, false, d.callError("list copies of "+jobID, err)
	}
	var todo []*api.AllocationListStub
	for _, s := range stubs {
		if s.JobVersion != jobVersion || s.ClientStatus != api.AllocClientStatusRunning ||
			(s.DesiredStatus != "" && s.DesiredStatus != api.AllocDesiredStatusRun) {
			continue
		}
		// A task between two runs (a crash loop) refuses connections too, and says nothing about
		// where the app listens: only a running service task counts.
		if ts := s.TaskStates[s.TaskGroup]; ts == nil || ts.State != "running" {
			continue
		}
		todo = append(todo, s)
	}

	refused = map[string]bool{}
	var mu sync.Mutex
	sem := make(chan struct{}, checkReads)
	var wg sync.WaitGroup
	for _, s := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			cctx, cancel := context.WithTimeout(ctx, checkTimeout)
			defer cancel()
			checks, err := d.nomad.Allocations().Checks(s.ID, (&api.QueryOptions{}).WithContext(cctx))
			if err != nil || len(checks) == 0 {
				return // a client that didn't answer, or no results yet: nothing seen
			}
			mu.Lock()
			defer mu.Unlock()
			read = true
			if checksRefused(checks) {
				refused[s.TaskGroup] = true
			}
		}()
	}
	wg.Wait()
	return refused, read, nil
}
