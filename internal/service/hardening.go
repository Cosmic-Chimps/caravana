package service

import (
	"context"
	"errors"

	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Hardened container defaults (feature 067, plan D5). An app is hardened unless
// it is one of those that existed before the feature and whose owner hasn't
// turned it on: a hardened app's services run with the documented minimum
// (app.DefaultCapabilities, no new privileges, a process limit) and an app with
// hardening off runs with Docker's defaults, as it always did. The setting is
// kept beside the app, never in its document, so it moves no revision.

// Hardening says whether the app runs its services with the documented minimum.
// An app that doesn't exist is store.ErrNotFound.
func (s *Service) Hardening(ctx context.Context, appID string) (bool, error) {
	if err := s.Allow(ctx, NeedApp(LevelView), Target{AppID: appID}); err != nil {
		return false, err
	}
	if _, err := s.store.GetApp(ctx, appID); err != nil {
		return false, err
	}
	return s.store.AppHardened(ctx, appID)
}

// LiveDeployment is the app's newest healthy deployment, what its copies run (view level); nil when none is
// healthy. The console compares its hardening with the app's setting.
func (s *Service) LiveDeployment(ctx context.Context, appID string) (*store.DeploymentRecord, error) {
	if err := s.Allow(ctx, NeedApp(LevelView), Target{AppID: appID}); err != nil {
		return nil, err
	}
	live, err := s.store.LatestHealthyDeployment(ctx, appID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &live, nil
}

// SetHardening turns hardening on or off for the app (maintain level) and returns
// the setting as stored. It never deploys: the services keep running as they are
// until the app's next deploy, which replaces every one of them, because the
// setting is part of the job each service's copies run from. One audit entry says
// that it changed; setting what it already is notes no change. An app that doesn't
// exist is store.ErrNotFound.
func (s *Service) SetHardening(ctx context.Context, appID string, on bool) (bool, error) {
	if err := s.Allow(ctx, NeedApp(LevelMaintain), Target{AppID: appID}); err != nil {
		return false, err
	}
	changed, err := s.store.SetAppHardened(ctx, appID, on)
	if err != nil {
		return false, err
	}
	if !changed {
		s.noChange(ctx)
		return on, nil
	}
	s.noteApp(ctx, audit.ActionUpdated, appID, nil, audit.Change{Path: "hardening", Op: audit.OpChanged,
		From: hardeningWords(!on), To: hardeningWords(on)})
	s.appChanged(appID)
	return on, nil
}

// hardeningWords is the setting as the audit log says it.
func hardeningWords(on bool) string {
	if on {
		return "hardened"
	}
	return "Docker's defaults"
}
