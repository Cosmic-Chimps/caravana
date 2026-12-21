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

// registerFollowWindow is how long, counted from the moment a deploy's register ran out of time, Caravana keeps
// looking for the deploy's version before it calls the deploy failed (task 63x3). It counts from then, not from
// the deployment's creation: a deploy from Git is created when its build is queued, and any deploy may wait for
// the app's lock, so its register can come minutes after the record. Nomad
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
// (from the moment the register ran out of time) and how long it waits between two looks, so a test needs no 2 minutes. Call it
// before Start.
func (s *Service) SetRegisterWindowForTests(window, recheck time.Duration) {
	s.registerWindow, s.registerRecheck = window, recheck
}

// SetClockForTests makes the service read the time from c, so a test of another package can move it past the
// window a deploy whose register ran out of time is looked for (task g3k2). Call it before Start.
func (s *Service) SetClockForTests(c interface{ Now() time.Time }) {
	s.clock = c
}

// SetTeamHashForTests sets how a Team-only domain's password is hashed (deploytest.CheapTeamHash), so bcrypt's cost
// doesn't eat a deploy's short test budget. Call it before Start.
func (s *Service) SetTeamHashForTests(hash func(password string) (string, error)) {
	s.teamHash = hash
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
// out, and keeps looking until a window (registerWindow, 2 minutes) counted from now has passed:
//
//   - A version carries this deployment: Nomad took the job. The deploy is a started one, whatever
//     the register's error said; the secrets stay, and the steps that need Nomad or DNS run in the
//     background (watchRegistered).
//   - The look got no answer, or Nomad answered that no version has it: the record keeps the
//     register's error while pending (a failed record can't become running), the caller gets a started
//     deploy, and the background keeps looking (watchRegistered). The secrets stay: the job may still
//     be applied. The request never waits for the window: the server's write timeout is 30 s. Only a
//     "no such version" at or after the window's end fails the deploy. The Team-only passwords stay
//     whatever the end: a deploy's answer may have shown them, and a password that was shown is kept
//     (task g3k2). A caller that answers with the record alone (recordOnly, a build's deploy) showed
//     nobody its password; it stays too, as after a healthy deploy, and New password replaces it.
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
	if lookErr == nil && found {
		s.log.Warn("Nomad took a job whose register it answered too late; following it", "app", appID, "deployment", depID, "job_version", v)
		rec := s.markRunning(r.rec, store.DeploymentUpdate{Status: store.StatusRunning, JobVersion: &v, Digests: r.digests,
			Warnings: r.recordWarnings(sent.Warnings, nil), Markers: sent.Markers})
		s.watchRegistered(state, r, &v, sent, "", time.Time{})
		return s.started(rec, r.shown), nil
	}
	if lookErr != nil {
		s.log.Warn("a deploy's register ran out of time and Nomad can't say whether it took the job; looking in the background",
			"app", appID, "deployment", depID, "error", lookErr)
	} else {
		s.log.Warn("a deploy's register ran out of time and Nomad has no version for it yet; looking in the background until the window ends",
			"app", appID, "deployment", depID)
	}
	// The window starts when the register's error is noted: the record's updated_at, which is where a resumed
	// deploy counts it from too (settle). Now, if the note can't be written.
	until := s.clock.Now().Add(s.registerWindow)
	rec := r.rec
	noteCtx, cancelNote := context.WithTimeout(context.WithoutCancel(ctx), registerNoteTimeout)
	if noted, err := s.store.NoteDeploymentError(noteCtx, depID, regErr.Error()); err != nil {
		s.log.Error("keep the error of a deploy whose register ran out of time", "deployment", depID, "error", err)
	} else {
		rec = noted
		until = noted.UpdatedAt.Add(s.registerWindow)
		s.deploymentChanged(appID)
	}
	cancelNote()
	s.watchRegistered(state, r, nil, sent, regErr.Error(), until)
	return s.started(rec, r.shown), nil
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

// watchRegistered finishes, in the background, a deploy whose register Nomad didn't answer in time.
// version is the job version when the look found it, nil when it must still be found (then failed
// is the record's text if Nomad answers that it has no such version once the window is over at until). It tracks the app as followed
// from the start, so a test waiting for the app to be idle doesn't pass between the answer and the
// work. The goroutine:
//
//  1. finds the version when it isn't known (awaitRegistered): it asks again every registerRecheck
//     until the window that registerUnanswered describes is over, and keeps asking a Nomad that
//     answers nothing, with no time limit. Only Nomad answering that it has none at or after the end
//     of the window ends the deploy failed with the register's error and the secrets put back (the
//     Team-only passwords it showed stay, see registerUnanswered). Until then the record stays pending
//     (a failed record can't become running) and nothing is put back, as the job may still be applied;
//  2. under the app's lock, runs the steps that need Nomad or DNS unless a newer deploy was asked for
//     since (that one does its own; if it fails before Nomad has its job, the backup jobs and counts
//     wait for the app's next deploy that reaches Nomad);
//  3. follows the rollout, which writes the record running with every warning.
//
// If the context ends first (shutdown, the app deleted) the record stays as it is, and the next
// start resumes it.
func (s *Service) watchRegistered(state *appState, r registering, version *uint64, sent deploy.Registered, failed string, until time.Time) {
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
			v, found := s.awaitRegistered(ctx, appID, depID, until)
			if ctx.Err() != nil {
				return
			}
			if !found {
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
