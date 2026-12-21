package service

import (
	"context"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// registerLookTimeout is how long a deploy whose register ran out of time looks at Nomad's job
// versions, once, to learn whether Nomad took the job anyway. The deploy's budget (DefaultBudget,
// 25 s) and this look must both end before the server's write timeout (30 s, cmd/caravana/main.go),
// so the caller still gets its answer.
const registerLookTimeout = 3 * time.Second

// registerFollowWindow is how long, counted from the deployment's creation, Caravana keeps looking for the
// version of a deploy whose register ran out of time before it calls the deploy failed (task 63x3). Nomad
// answers "no such version" from its state store while the register it was sent may still be waiting to be
// applied (a slow disk, a stalled raft), so one "no" is not proof that it never took the job. The window
// is long enough for such a stall to clear, and short enough that a deploy that really didn't start
// doesn't sit pending for long.
const registerFollowWindow = 2 * time.Minute

// registerRecheckGap is how long the background look waits before it asks Nomad for the version again
// while the window is open and Nomad keeps answering "no such version".
const registerRecheckGap = 5 * time.Second

// registerNoteTimeout is how long the write of a deploy's error to its record gets after that look found no
// answer. A delete waits for the app's lock long enough to outlast it (DeleteLockWait).
const registerNoteTimeout = 5 * time.Second

// SetDeployTimingForTests sets the deploy's budget and the look at Nomad's versions after a register ran out of
// time, so a test needs no 25 s to see a stall. Call it before Start.
func (s *Service) SetDeployTimingForTests(budget, look time.Duration) {
	s.budget, s.registerLook = budget, look
}

// SetRegisterWindowForTests sets how long a deploy whose register ran out of time keeps looking for its version
// (from the deployment's creation) and how long it waits between two looks, so a test needs no 2 minutes. Call it
// before Start.
func (s *Service) SetRegisterWindowForTests(window, recheck time.Duration) {
	s.registerWindow, s.registerRecheck = window, recheck
}

// SetDeleteTimingForTests sets how long a delete waits for the app's lock, the time its Nomad and secret store
// steps get and the time its steps that only log get, so a test needs no 25 s to see a stall. Call it before the
// first delete.
func (s *Service) SetDeleteTimingForTests(lockWait, budget, cleanup time.Duration) {
	s.deleteLockWait, s.deleteBudget, s.deleteCleanup = lockWait, budget, cleanup
}

// SetBeforeDeleteReadForTests makes every delete call f just before its first read of the app, so a test can stop
// Caravana (or end the caller's request) exactly there. Call it before the first delete.
func (s *Service) SetBeforeDeleteReadForTests(f func()) {
	s.beforeDeleteRead = f
}

// registerUnanswered is a deploy whose register call ran out of time (tasks tsc2 and 63x3). Nomad may
// have stored the job and answered after the deadline, or may still apply the register later, and then
// it runs a job Caravana would call failed, restoring the old secrets under copies that already read the
// new ones. So it takes one look at the job's versions, on a context of its own as the deploy's has run
// out, and keeps looking until a window (registerWindow, 2 minutes) counted from the deployment's
// creation has passed:
//
//   - A version carries this deployment: Nomad took the job. The deploy is a started one, whatever
//     the register's error said; the secrets stay, and the steps that need Nomad or DNS run in the
//     background (watchRegistered).
//   - The look got no answer, or Nomad answered that no version has it while the window is still open:
//     the record keeps the register's error while pending, the caller gets a started deploy, and the
//     background keeps looking (watchRegistered). The secrets stay and the passwords stay too: the job
//     may still be applied. The request never waits for the window: the server's write timeout is 30 s.
//   - Nomad answered that no version has it, and the window is over: it never took the job. The deploy
//     fails as it does for any refused register, with the register's error. (A request that follows the
//     deploy's budget and this look ends well inside the window, so this is only for correctness.)
//
// The look finds only a version that carries this deployment's marker. A deploy that changes nothing,
// or only removes a service, sends no group with its marker, so a late answer to it still reads as
// "didn't start": the job Nomad runs is then the one before it, or that one less a service, and the next
// deploy takes it over.
func (s *Service) registerUnanswered(ctx context.Context, state *appState, r registering, sent deploy.Registered, regErr error) (DeployResult, error) {
	appID, depID := r.a.ID, r.rec.Deployment.ID
	look, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.registerLook)
	v, found, lookErr := s.deployer.FindVersion(look, appID, depID)
	cancel()
	switch {
	case lookErr == nil && found:
		s.log.Warn("Nomad took a job whose register it answered too late; following it", "app", appID, "deployment", depID, "job_version", v)
		rec := s.markRunning(r.rec, store.DeploymentUpdate{Status: store.StatusRunning, JobVersion: &v, Digests: r.digests,
			Warnings: r.recordWarnings(sent.Warnings, nil), Markers: sent.Markers})
		s.watchRegistered(state, r, &v, sent, "")
		return s.started(rec, r.shown), nil
	case lookErr == nil && !s.clock.Now().Before(s.registerUntil(r.rec)):
		s.restoreSecrets(appID, depID)
		s.forgetShownPasswords(ctx, r)
		return asResult(s.fail(r.rec, regErr))
	}
	if lookErr != nil {
		s.log.Warn("a deploy's register ran out of time and Nomad can't say whether it took the job; looking in the background",
			"app", appID, "deployment", depID, "error", lookErr)
	} else {
		s.log.Warn("a deploy's register ran out of time and Nomad has no version for it yet; looking in the background until the window ends",
			"app", appID, "deployment", depID)
	}
	rec := r.rec
	noteCtx, cancelNote := context.WithTimeout(context.WithoutCancel(ctx), registerNoteTimeout)
	if noted, err := s.store.NoteDeploymentError(noteCtx, depID, regErr.Error()); err != nil {
		s.log.Error("keep the error of a deploy whose register ran out of time", "deployment", depID, "error", err)
	} else {
		rec = noted
		s.deploymentChanged(appID)
	}
	cancelNote()
	s.watchRegistered(state, r, nil, sent, regErr.Error())
	return s.started(rec, r.shown), nil
}

// registerUntil is when the window ends in which a deploy whose register ran out of time is still looked
// for: registerWindow after the deployment was created.
func (s *Service) registerUntil(rec store.DeploymentRecord) time.Time {
	return rec.CreatedAt.Add(s.registerWindow)
}

// awaitRegistered looks for the job version that carries deploymentID until Nomad has it or the window
// ends at until. It asks (findVersion retries while Nomad is unreachable) and, while Nomad answers "no such
// version" before until, asks again after registerRecheck: a register that Nomad took late shows up then.
// found is false when Nomad answered "no such version" at or after until, or ctx ended. A Nomad that
// answers nothing is asked for as long as it takes, also after until: its first answer decides.
func (s *Service) awaitRegistered(ctx context.Context, appID, deploymentID string, until time.Time) (version uint64, found bool) {
	for {
		v, found := s.findVersion(ctx, appID, deploymentID)
		if found || ctx.Err() != nil {
			return v, found
		}
		left := until.Sub(s.clock.Now())
		if left <= 0 {
			return 0, false
		}
		select {
		case <-time.After(min(s.registerRecheck, left)):
		case <-ctx.Done():
			return 0, false
		}
	}
}

// forgetShownPasswords undoes the Team-only passwords a deploy made and never showed, on a context
// of its own: the deploy's has run out.
func (s *Service) forgetShownPasswords(ctx context.Context, r registering) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	s.forgetTeamPasswords(ctx, r.shown)
}

// watchRegistered finishes, in the background, a deploy whose register Nomad didn't answer in time.
// version is the job version when the look found it, nil when it must still be found (then failed
// is the record's text if Nomad answers that it has no such version once the window is over). It tracks the app as followed
// from the start, so a test waiting for the app to be idle doesn't pass between the answer and the
// work. The goroutine:
//
//  1. finds the version when it isn't known (awaitRegistered): it asks again every registerRecheck
//     until the window that registerUnanswered describes is over, and keeps asking a Nomad that
//     answers nothing, with no time limit. Only Nomad answering that it has none at or after the end
//     of the window ends the deploy failed with the register's error, the passwords it made
//     forgotten, and the secrets put back. Until then the record stays pending (a failed record
//     can't become running) and nothing is put back, as the job may still be applied;
//  2. under the app's lock, runs the steps that need Nomad or DNS unless a newer deploy was asked for
//     since (that one does its own; if it fails before Nomad has its job, the backup jobs and counts
//     wait for the app's next deploy that reaches Nomad);
//  3. follows the rollout, which writes the record running with every warning.
//
// If the context ends first (shutdown, the app deleted) the record stays as it is, and the next
// start resumes it.
func (s *Service) watchRegistered(state *appState, r registering, version *uint64, sent deploy.Registered, failed string) {
	appID, depID := r.a.ID, r.rec.Deployment.ID
	s.mu.Lock()
	state.following++
	s.mu.Unlock()
	ctx := s.watchContext(appID)
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		defer func() {
			s.mu.Lock()
			state.following--
			s.mu.Unlock()
		}()
		if version == nil {
			v, found := s.awaitRegistered(ctx, appID, depID, s.registerUntil(r.rec))
			if ctx.Err() != nil {
				return
			}
			if !found {
				s.forgetIfLatest(ctx, state, r)
				s.finish(appID, depID, store.StatusFailed, failed)
				return
			}
			version = &v
		}
		var late []app.Warning
		state.mu.Lock()
		if !state.deleted && s.latestOf(appID) == depID {
			steps, cancel := context.WithTimeout(ctx, s.budget)
			late = s.afterRegister(steps, r, sent.Counts)
			cancel()
		}
		state.mu.Unlock()
		running := store.DeploymentUpdate{Status: store.StatusRunning, JobVersion: version, Digests: r.digests,
			Warnings: r.recordWarnings(sent.Warnings, late), Markers: sent.Markers}
		s.follow(ctx, appID, depID, version, running)
	}()
}

// forgetIfLatest forgets the Team-only passwords the deploy made, under the app's lock, unless a newer
// deploy started since: it may be using a password this one made (it makes none of its own when the
// host has one), and it keeps or forgets its own.
func (s *Service) forgetIfLatest(ctx context.Context, state *appState, r registering) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if s.latestOf(r.a.ID) == r.rec.Deployment.ID {
		s.forgetShownPasswords(ctx, r)
	}
}
