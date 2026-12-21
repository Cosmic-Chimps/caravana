package service

import (
	"context"
	"maps"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// This file is how a deploy moves secrets (research R4–R6): build the full
// sets from the definition and the values in the store, replace them before
// Nomad gets the job, and once the rollout ends either commit them (healthy)
// or put the previous ones back (failed, reverted).

// buildSecrets returns the sets a deploy of a must make live: a's secrets
// applied to the values in the store now, with the values of its references
// as resolveReferences read them (nil when it has none). A keep with no value
// is an *app.FieldError; an unreachable store matches secrets.ErrUnavailable.
//
// changed names the services whose values differ from the ones in the store
// now (a set added or removed counts). Running copies keep the env they
// started with, so only a rollout brings new values to a service's copies:
// Register rolls exactly these services, whatever else changed.
func (s *Service) buildSecrets(ctx context.Context, a app.App, resolved secrets.Sets) (sets secrets.Sets, changed map[string]bool, err error) {
	current, err := s.secrets.Read(ctx, a.ID)
	if err != nil {
		return nil, nil, err
	}
	sets, err = secrets.Build(a, current, resolved)
	if err != nil {
		return nil, nil, err
	}
	return sets, changedServices(current, sets), nil
}

// changedServices names the services whose set in next differs from the one in
// current. An empty set and an absent one are the same.
func changedServices(current, next secrets.Sets) map[string]bool {
	changed := map[string]bool{}
	for name, set := range next {
		if !maps.Equal(set, current[name]) {
			changed[name] = true
		}
	}
	for name, set := range current {
		if _, kept := next[name]; !kept && len(set) > 0 {
			changed[name] = true
		}
	}
	return changed
}

// checkSecrets checks a's secrets once before anything is saved, so a keep
// without a value, a reference to a provider that doesn't exist or isn't
// allowed for the app's place, an oversized set or an unreachable store saves
// nothing. It reads nothing from a provider: deploy resolves the references
// under the app's lock, and builds the sets again, because the values may
// change in between.
func (s *Service) checkSecrets(ctx context.Context, a app.App) error {
	if err := s.checkReferences(ctx, a); err != nil {
		return err
	}
	for _, svc := range a.Services {
		if len(svc.Secrets) > 0 {
			_, _, err := s.buildSecrets(ctx, a, placeholderSets(a))
			return err
		}
	}
	return nil
}

// secretsTimeout is how long the secret store work of a deploy that failed gets, and secretsAfterBudget how
// much of that may run past the deploy's budget: the request that runs the deploy still has to be answered
// before the server's write timeout (25 s of budget and 3 s more, under 30 s).
const (
	secretsTimeout     = 10 * time.Second
	secretsAfterBudget = 3 * time.Second
)

// secretsContext is the context of that work, not ended with deploy, which may have run out. Its end is counted
// from the deploy's, so two such steps one after the other don't add up.
func secretsContext(deploy context.Context) (context.Context, context.CancelFunc) {
	limit := secretsTimeout
	if end, ok := deploy.Deadline(); ok {
		limit = min(limit, time.Until(end)+secretsAfterBudget)
	}
	return context.WithTimeout(context.WithoutCancel(deploy), limit)
}

// restoreSecrets puts back the secrets a deploy replaced before Nomad
// accepted its job. The caller holds the app's lock. One try: if it fails,
// the kept copy stays owned by this deployment, and the app's next deploy
// takes it over.
func (s *Service) restoreSecrets(deploy context.Context, appID, deploymentID string) {
	ctx, cancel := secretsContext(deploy)
	defer cancel()
	if err := s.secrets.Restore(ctx, appID, deploymentID); err != nil {
		s.log.Error("put back the secrets of a failed deploy", "app", appID, "deployment", deploymentID, "error", err)
	}
}

// keepNewSecrets is for a deploy that fails before it replaced the secrets (the
// image couldn't be resolved, or the scanner's gate refused it). A service that
// had no values before, a new app's, would be left with none: its stored
// definition names secrets, so "deploy again" is refused for want of values
// (and a template's generated password is gone for good). So the values this
// deploy would have made live are written and put back at once, and Restore's
// rule (a service with nothing earlier to put back keeps what it has) leaves
// exactly those services with their new values, and every other service as it
// was. The caller holds the app's lock. It is best effort: any failure is
// logged, and the caller returns the deploy's own error.
func (s *Service) keepNewSecrets(ctx context.Context, a app.App, deploymentID string) {
	// A newer deploy owns the secrets now (the lock isn't first-come, first-served,
	// so it may even have finished): this one's values must not outlive it.
	if s.latestOf(a.ID) != deploymentID {
		return
	}
	deploy := ctx
	ctx, cancel := secretsContext(deploy)
	defer cancel()
	resolved, err := s.resolveReferences(ctx, a)
	if err != nil {
		s.log.Warn("keep the secrets of a deploy that failed before registering: references not read", "app", a.ID, "deployment", deploymentID)
		return
	}
	sets, _, err := s.buildSecrets(ctx, a, resolved)
	if err != nil {
		s.log.Warn("keep the secrets of a deploy that failed before registering: not built", "app", a.ID, "deployment", deploymentID)
		return
	}
	if err := s.secrets.Replace(ctx, a.ID, deploymentID, sets); err != nil {
		s.log.Error("keep the secrets of a deploy that failed before registering: not written", "app", a.ID, "deployment", deploymentID, "error", err)
		s.restoreSecrets(deploy, a.ID, deploymentID) // Replace may have written some of them
		return
	}
	if err := s.secrets.Restore(ctx, a.ID, deploymentID); err != nil {
		s.log.Error("keep the secrets of a deploy that failed before registering: not settled", "app", a.ID, "deployment", deploymentID, "error", err)
	}
}

// settleSecrets tells the store how a deployment ended: a healthy one's
// secrets are the running ones now (Commit), a failed or reverted one's
// never ran, so the previous ones go back (Restore). A superseded one does
// nothing: the newer deploy owns the kept copy. It retries until it works or
// the process stops, taking the app's lock per try, so a newer deploy's
// Replace never interleaves with it and a struggling store doesn't hold the
// app's deploys up.
//
// simplified: when the process stops while a Restore keeps failing, the
// failed deploy's values stay live until the app's next deploy, which takes
// the kept copy over and settles it. Persisting pending settles would close
// that gap if it ever matters.
func (s *Service) settleSecrets(appID, deploymentID string, status store.Status) {
	var call func(context.Context, string, string) error
	switch status {
	case store.StatusHealthy:
		call = s.secrets.Commit
	case store.StatusFailed, store.StatusReverted:
		call = s.secrets.Restore
	default:
		return
	}
	ctx := s.background()
	gap := s.retryGap
	for {
		state := s.stateOf(appID)
		state.mu.Lock()
		err := call(ctx, appID, deploymentID)
		state.mu.Unlock()
		if err == nil {
			return
		}
		if ctx.Err() != nil {
			s.log.Error("settle secrets: stopping; the app's next deploy settles them", "app", appID, "deployment", deploymentID, "error", err)
			return
		}
		s.log.Warn("settle secrets; retrying", "app", appID, "deployment", deploymentID, "status", status, "error", err)
		select {
		case <-time.After(gap):
			gap = min(2*gap, 30*time.Second)
		case <-ctx.Done():
		}
	}
}
