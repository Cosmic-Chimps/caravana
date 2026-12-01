package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/vulns"
)

// Updating images (feature 066, plan D8 and D10): a deploy of the newer image the
// check found and the scans judged better, made by the owner or, when the app's
// settings say so, by Caravana itself.

// ErrNoImageUpdate is the refusal of an update there is nothing to do for: the app's
// newest deployment isn't its live one, or a service has no newer image that fixes
// something. It comes in a *RefusalError naming services[i] when a service the
// caller named is at fault.
var ErrNoImageUpdate = errors.New("there is no newer image that fixes anything to update to")

// UpdateImages deploys the newer image of each named service of the app (every
// service whose candidate is Better when services is empty). It deploys the
// candidate's scanned digest, not what the tag points at now, and keeps every other
// service on the digest it runs, so only the updated services' copies are replaced.
// A candidate of a newer version (patch or minor) writes its tag in the service's
// image, in the kept Compose file too; a candidate of a moved tag leaves the image
// as it is. It needs deploy level on the app: an update is an images-only change.
//
// Refused before anything is saved: store.ErrNotFound for an app that doesn't
// exist, ErrAppNotDefined, ErrAppStopped, and ErrNoImageUpdate (in a
// *RefusalError naming services[i] for a service that was asked for). cond is the
// condition on the stored app, as for any deploy (ErrAppChanged). trigger is
// recorded on the deployment; the audit entry is the deploy's own.
func (s *Service) UpdateImages(ctx context.Context, appID string, services []string, cond Condition, trigger app.Trigger) (DeployResult, error) {
	if err := s.Allow(ctx, NeedApp(LevelDeploy), Target{AppID: appID}); err != nil {
		return DeployResult{}, err
	}
	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return DeployResult{}, err
	}
	if !rec.App.Defined() {
		return DeployResult{}, fmt.Errorf("app %q: %w", appID, ErrAppNotDefined)
	}
	// The app deployed is the one read here with new images: a caller that gave no condition gets the
	// revision read here as one, so a deploy saved in between is never overwritten by this older
	// definition (it is ErrAppChanged, and the caller reads again).
	if cond == (Condition{}) {
		cond = Condition{IfRevision: rec.Revision}
	}
	if rec.StoppedAt != nil {
		return DeployResult{}, fmt.Errorf("app %q: %w", appID, ErrAppStopped)
	}
	live, err := s.store.LatestHealthyDeployment(ctx, appID)
	if errors.Is(err, store.ErrNotFound) {
		return DeployResult{}, fmt.Errorf("app %q has no healthy deployment yet: %w", appID, ErrNoImageUpdate)
	}
	if err != nil {
		return DeployResult{}, err
	}
	newest, err := s.store.ListDeployments(ctx, appID, 1)
	if err != nil {
		return DeployResult{}, err
	}
	if inTheWay(newest, live) {
		return DeployResult{}, fmt.Errorf("app %q: its newest deployment isn't the one running: %w", appID, ErrNoImageUpdate)
	}
	better, err := s.betterCandidates(ctx, []store.AppRecord{rec})
	if err != nil {
		return DeployResult{}, err
	}

	var chosen []string
	if len(services) == 0 {
		for _, svc := range rec.App.Services {
			if _, ok := better[updateKey{appID, svc.Name}]; ok {
				chosen = append(chosen, svc.Name)
			}
		}
		if len(chosen) == 0 {
			return DeployResult{}, fmt.Errorf("app %q: %w", appID, ErrNoImageUpdate)
		}
	}
	for i, name := range services {
		if _, ok := better[updateKey{appID, name}]; !ok {
			return DeployResult{}, &RefusalError{Field: fmt.Sprintf("services[%d]", i),
				Err: fmt.Errorf("service %q has no newer image that fixes anything: %w", name, ErrNoImageUpdate)}
		}
		if !slices.Contains(chosen, name) {
			chosen = append(chosen, name)
		}
	}

	next := rec.App
	next.Services = slices.Clone(rec.App.Services)
	update := app.ImageUpdate{}
	prepinned := map[string]string{}
	rewritesFile := false
	for i, svc := range next.Services {
		view, updated := better[updateKey{appID, svc.Name}], slices.Contains(chosen, svc.Name)
		if updated {
			if view.Kind != ImageUpdateTag {
				next.Services[i].Image = view.Ref
				rewritesFile = true
			}
			prepinned[svc.Name] = view.Image
			update.Services = append(update.Services, app.ImageUpdateService{Service: svc.Name, From: view.Current, To: view.Image,
				Ref: view.Ref, Kind: view.Kind, FixesCritical: view.Verdict.Fixes.Critical, FixesHigh: view.Verdict.Fixes.High})
			continue
		}
		// Every other service stays on the digest it runs, as long as its image is what that digest
		// was resolved from. One of Caravana's own images resolves again: it follows Caravana's.
		if _, own := s.ownServiceImage(svc, svc.Image); own {
			continue
		}
		if def := live.Definition; def != nil && live.Deployment.Digests[svc.Name] != "" {
			if j := slices.IndexFunc(def.Services, func(d app.Service) bool { return d.Name == svc.Name }); j >= 0 && def.Services[j].Image == svc.Image {
				prepinned[svc.Name] = live.Deployment.Digests[svc.Name]
			}
		}
	}

	// A kept Compose file is rewritten with the new images; an update that can't be written into it
	// (a variable image, an alias) is refused, not made by dropping the file the owner edits.
	m := made{prepinned: prepinned, imageUpdate: &update, allowed: true}
	if rec.Compose != nil {
		if rewritesFile {
			if _, _, err := keptFileForImages(rec, next); err != nil {
				refusal := fmt.Errorf("the Compose file this app keeps can't take the new image (%v): %w", err, ErrNoImageUpdate)
				for i, name := range services {
					if better[updateKey{appID, name}].Kind != ImageUpdateTag {
						return DeployResult{}, &RefusalError{Field: fmt.Sprintf("services[%d]", i), Err: refusal}
					}
				}
				return DeployResult{}, refusal
			}
		} else {
			m.file = rec.Compose // nothing in the app changes: the file is as it was
		}
	}
	if hook := s.scan.afterUpdateRead; hook != nil {
		hook() // tests only: a change saved between the read above and this save
	}
	return s.saveAndDeploy(ctx, next, cond, trigger, m, nil)
}

// imageUpdateEnded settles the candidates of a deployment that updated images once it
// has ended (plan D8). A failed or reverted one marks each updated service's
// candidate failed, so the image isn't applied again on its own; a healthy one
// removes the candidates it applied (the next check finds newer ones). Any other end
// (superseded before it registered) says nothing about the image. It never fails the
// record: a write that fails is logged.
func (s *Service) imageUpdateEnded(rec store.DeploymentRecord) {
	up := rec.ImageUpdate
	if up == nil || len(up.Services) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	switch rec.Status {
	case store.StatusFailed, store.StatusReverted:
		// Only a deployment Nomad registered ran the image: one that failed before (Nomad down, a secret
		// provider unreachable) says nothing about it, and the next pass may try again.
		if rec.JobVersion == nil {
			return
		}
		now := s.clock.Now().UTC()
		for _, u := range up.Services {
			if err := s.store.MarkImageCandidateFailed(ctx, rec.AppID, u.Service, u.To, now); err != nil && !errors.Is(err, store.ErrNotFound) {
				s.log.Warn("image updates: mark a candidate failed", "app", rec.AppID, "service", u.Service, "error", err)
			}
		}
	case store.StatusHealthy:
		rows, err := s.store.ListImageCandidates(ctx, rec.AppID)
		if err != nil {
			s.log.Warn("image updates: read the candidates of an updated app", "app", rec.AppID, "error", err)
			return
		}
		for _, c := range rows {
			if !slices.ContainsFunc(up.Services, func(u app.ImageUpdateService) bool { return u.Service == c.Service && u.To == c.Image }) {
				continue
			}
			if err := s.store.DeleteImageCandidate(ctx, rec.AppID, c.Service); err != nil {
				s.log.Warn("image updates: delete an applied candidate", "app", rec.AppID, "service", c.Service, "error", err)
			}
		}
	default:
		return
	}
	s.publish(Change{AppID: rec.AppID, What: ChangeScans})
	s.publish(Change{What: ChangeAttention})
}

// SetAutoUpdateGapForTests sets how often the scanner's goroutine starts the pass
// of automatic image updates (a minute by default). Call it before Start.
func (s *Service) SetAutoUpdateGapForTests(d time.Duration) {
	s.scan.mu.Lock()
	defer s.scan.mu.Unlock()
	s.scan.autoGap = d
}

// checkAutoUpdates starts the automatic updates' pass when the gap since the last
// start has passed. The scanner's goroutine calls it on every round.
func (s *Service) checkAutoUpdates() {
	s.scan.mu.Lock()
	if time.Since(s.scan.autoPassed) < s.scan.autoGap {
		s.scan.mu.Unlock()
		return
	}
	s.scan.autoPassed = time.Now()
	s.scan.mu.Unlock()
	s.kickAutoUpdates()
}

// kickAutoUpdates runs the pass in its own goroutine: a deploy waits on the app's
// lock and on Nomad, which the scanner's goroutine, the only one that runs scans,
// must never do. A pass that is already going makes this one a no-op.
func (s *Service) kickAutoUpdates() {
	bg := s.background()
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		s.runAutoUpdates(bg)
	}()
}

// runAutoUpdates is the pass of automatic image updates (plan D10). For each app
// whose settings say auto (tag, or patch), that isn't stopped, inside its hour,
// whose newest deployment is the one running, it updates the services whose
// candidate is better: a moved tag, and with "patch" a newer patch version, never a
// minor one and never an image that failed before. It is one update per app, made as
// Caravana itself (no principal), on the app's revision as the condition: an app the
// owner changed meanwhile is left to the next pass. An app is tried at most once an
// hour. Nothing happens while the image scanner isn't installed.
func (s *Service) runAutoUpdates(ctx context.Context) {
	if !s.scan.autoRun.TryLock() {
		return
	}
	defer s.scan.autoRun.Unlock()
	installed, err := s.scannerInstalled(ctx)
	if err != nil || !installed {
		return
	}
	cands, err := s.store.ListImageCandidates(ctx, "")
	if err != nil || len(cands) == 0 {
		return
	}
	withCandidates := map[string]bool{}
	for _, c := range cands {
		withCandidates[c.AppID] = true
	}
	recs, err := s.store.ListApps(ctx)
	if err != nil {
		s.log.Warn("automatic image updates: list the apps", "error", err)
		return
	}
	var mine []store.AppRecord
	for _, rec := range recs {
		if withCandidates[rec.App.ID] && rec.StoppedAt == nil {
			mine = append(mine, rec)
		}
	}
	better, err := s.betterCandidates(ctx, mine)
	if err != nil || len(better) == 0 {
		if err != nil {
			s.log.Warn("automatic image updates: judge the candidates", "error", err)
		}
		return
	}
	now := s.clock.Now().UTC()
	for _, rec := range mine {
		if ctx.Err() != nil {
			return
		}
		s.autoUpdateApp(ctx, rec, better, now)
	}
}

// autoUpdateApp is the pass for one app.
func (s *Service) autoUpdateApp(ctx context.Context, rec store.AppRecord, better map[updateKey]ImageUpdateView, now time.Time) {
	id := rec.App.ID
	set, err := s.store.GetImageUpdateSettings(ctx, id)
	if err != nil {
		s.log.Warn("automatic image updates: read the settings", "app", id, "error", err)
		return
	}
	if set.Auto != ImageAutoTag && set.Auto != ImageAutoPatch {
		return
	}
	if set.Hour != nil && now.Hour() != *set.Hour {
		return
	}
	var names []string
	for _, svc := range rec.App.Services {
		v, ok := better[updateKey{id, svc.Name}]
		if !ok || v.Failed {
			continue
		}
		if v.Kind == ImageUpdateTag || v.Kind == ImageUpdatePatch && set.Auto == ImageAutoPatch {
			names = append(names, svc.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	live, err := s.store.LatestHealthyDeployment(ctx, id)
	if err != nil {
		return
	}
	// Nothing stands between the live deployment and an update: none is pending or running, and none but a
	// failed update ended after it.
	if newest, err := s.store.ListDeployments(ctx, id, 1); err != nil || inTheWay(newest, live) {
		return
	}
	// The deploy gate (044) checks every image of the deployment it would make, the updated ones and those it
	// keeps: with one of them holding a fixable critical, the update would be refused on every pass, so the app
	// is left for the owner (its Security tab says why when they press Update).
	if s.gateWouldRefuse(ctx, rec.App, live, better, names) {
		return
	}
	if !s.markAutoAttempt(id, now) {
		return
	}
	_, err = s.UpdateImages(ctx, id, names, Condition{IfRevision: rec.Revision}, app.TriggerAutoUpdate)
	switch {
	case err == nil:
	case errors.Is(err, ErrAppChanged):
		// The owner changed the app since this pass read it: not an attempt. The next pass looks again.
		s.forgetAutoAttempt(id)
	default:
		s.log.Warn("automatic image updates: an update failed", "app", id, "services", names, "error", err)
	}
}

// markAutoAttempt records an attempt for the app at now and reports whether it may
// be made: false when the app was tried within the last hour.
func (s *Service) markAutoAttempt(appID string, now time.Time) bool {
	s.scan.mu.Lock()
	defer s.scan.mu.Unlock()
	if last, ok := s.scan.autoAttempted[appID]; ok && now.Sub(last) < time.Hour {
		return false
	}
	s.scan.autoAttempted[appID] = now
	return true
}

func (s *Service) forgetAutoAttempt(appID string) {
	s.scan.mu.Lock()
	defer s.scan.mu.Unlock()
	delete(s.scan.autoAttempted, appID)
}

// gateWouldRefuse says the deploy gate is on and an image the update of names would deploy (each named
// service's candidate, every other service's live image) has a stored fixable critical finding.
func (s *Service) gateWouldRefuse(ctx context.Context, a app.App, live store.DeploymentRecord, better map[updateKey]ImageUpdateView, names []string) bool {
	set, err := s.store.GetScanSettings(ctx)
	if err != nil || !set.RefuseFixableCritical {
		return false
	}
	var images []string
	for _, svc := range a.Services {
		image := live.Deployment.Digests[svc.Name]
		if slices.Contains(names, svc.Name) {
			image = better[updateKey{a.ID, svc.Name}].Image
		}
		if scannable(image) && !slices.Contains(images, image) {
			images = append(images, image)
		}
	}
	found, err := s.store.FixableFindings(ctx, images, vulns.Critical)
	if err != nil {
		return true // unknown: leave it to the next pass
	}
	for _, image := range images {
		if len(found[image]) > 0 {
			return true
		}
	}
	return false
}
