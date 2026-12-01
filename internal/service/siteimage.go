package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/site"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// A static site follows Caravana's image (feature 065, plan D4). The server of a site is Caravana's choice, not
// the owner's: a site whose service runs one of Caravana's own static images, the current pin or an earlier
// release's, runs the one Caravana serves sites with now on every deploy that reaches it, whatever path it
// takes (an upload, an edit, a redeploy, a rollback, a promotion, a copy). A site the owner pointed at another
// image keeps it.

// siteImageField is the field a site's image warning names: a site app has the one service.
const siteImageField = "services[0].image"

// The two sentences of a site's image warning. The console draws either as a note on the deployment (the designer's
// ruling R6) and parses the names between backticks into mono; the API lists it with the deployment's warnings.
const (
	// siteImageMovedWords is for a move to one of Caravana's own images.
	siteImageMovedWords = "Caravana moved the site to its updated image for static sites: `%s`, was `%s`."
	// siteImageSetWords is for a move to the image the installation sets itself (CARAVANA_STATIC_IMAGE), which
	// isn't Caravana's.
	siteImageSetWords = "Caravana moved the site to the image this installation sets for static sites: `%s`, was `%s`."
)

// siteImageWarning says a site's image was replaced by current, a Caravana image when ownCurrent is true.
func siteImageWarning(replaced, current string, ownCurrent bool) app.Warning {
	words := siteImageSetWords
	if ownCurrent {
		words = siteImageMovedWords
	}
	return app.Warning{Field: siteImageField, Message: fmt.Sprintf(words, nomadjob.ShortImage(current), nomadjob.ShortImage(replaced))}
}

// followSiteImage is a with its site service moved onto the image this installation serves sites with, and the
// warning for it (none when nothing changed). a is not changed.
func (s *Service) followSiteImage(a app.App) (app.App, []app.Warning) {
	current := s.deployer.SiteImage()
	out, replaced, changed := site.FollowImage(a, current, s.ownStatic)
	if !changed {
		return a, nil
	}
	_, own := s.ownImage(current)
	return out, []app.Warning{siteImageWarning(replaced, current, own)}
}

// followSiteDigests is digests with each site service's entry replaced by the image a runs now, when it differs:
// a past deployment's digests name the old server. digests is not changed.
func (s *Service) followSiteDigests(a app.App, digests map[string]string) map[string]string {
	var out map[string]string
	for _, svc := range a.Services {
		if svc.Site == nil || digests[svc.Name] == "" || digests[svc.Name] == svc.Image {
			continue
		}
		if nomadjob.ImageDigest(digests[svc.Name]) == nomadjob.ImageDigest(svc.Image) {
			continue
		}
		if !s.ownStatic(digests[svc.Name]) {
			continue // not one of Caravana's: the owner's image stays
		}
		if out == nil {
			out = maps.Clone(digests)
		}
		out[svc.Name] = svc.Image
	}
	if out == nil {
		return digests
	}
	return out
}

// followSiteImages is the pass that moves the static sites an update left on an earlier image (feature 065, plan
// D5). It runs once, a minute after Start: Caravana's image changes only with a new binary, so no other loop
// could find anything. The owner's files, domains and settings stay; only the server under them moves, through
// the ordinary redeploy, which takes the new image and warns about it, and only while the app is still at the
// revision the pass judged: a site its owner changed since is left, since that deploy moves the image itself.
//
// It visits a site that is defined and not stopped, whose newest deployment is healthy (a site whose last deploy
// failed is the owner's to look at) and whose image is one of Caravana's static images other than the current
// one. Each is redeployed by Caravana itself (no principal, trigger update, so the audit log's actor is
// "caravana"), one after the other: the next one starts when the deployment of the last has ended. A failure is
// logged and left: the deploy reverts on its own and is a deploy_failed item like any other, and the next start
// tries again.
func (s *Service) followSiteImages(ctx context.Context) {
	apps, err := s.store.ListApps(ctx)
	if err != nil {
		s.log.Warn("sites: list the apps to move to Caravana's current image", "error", err)
		return
	}
	for _, rec := range apps {
		if ctx.Err() != nil {
			return
		}
		if !s.siteNeedsNewImage(ctx, rec) {
			continue
		}
		if s.siteJudged != nil {
			s.siteJudged(rec.App.ID)
		}
		// Only while the app is still as it was judged: an owner's upload or edit made since is theirs, and
		// their own deploy already moves the image (followSiteImage runs in saveAndDeploy).
		moved, err := s.redeployIf(ctx, rec.App.ID, app.TriggerUpdate, Condition{IfRevision: rec.Revision})
		if errors.Is(err, ErrAppChanged) {
			s.log.Info("sites: a site changed while it was judged; left to its owner's deploy", "app", rec.App.ID)
			continue
		}
		if err != nil {
			s.log.Warn("sites: move a site to Caravana's current image", "app", rec.App.ID, "error", err)
			continue
		}
		s.log.Info("sites: moved a site to Caravana's current image", "app", rec.App.ID, "deployment", moved.Deployment.ID)
		s.awaitDeploymentEnd(ctx, moved.Deployment.ID)
	}
}

// siteNeedsNewImage is whether followSiteImages should redeploy rec.
func (s *Service) siteNeedsNewImage(ctx context.Context, rec store.AppRecord) bool {
	if !rec.App.Defined() || rec.StoppedAt != nil || !rec.App.HasSite() {
		return false
	}
	if _, _, changed := site.FollowImage(rec.App, s.deployer.SiteImage(), s.ownStatic); !changed {
		return false
	}
	newest, err := s.store.ListDeployments(ctx, rec.App.ID, 1)
	if err != nil {
		s.log.Warn("sites: read a site's newest deployment", "app", rec.App.ID, "error", err)
		return false
	}
	return len(newest) == 1 && newest[0].Status == store.StatusHealthy
}

// awaitDeploymentEnd returns when deployment id has a final status, or after siteFollowWait, or when ctx ends.
func (s *Service) awaitDeploymentEnd(ctx context.Context, id string) {
	deadline := time.NewTimer(s.siteFollowWait)
	defer deadline.Stop()
	tick := time.NewTicker(s.siteFollowPoll)
	defer tick.Stop()
	for {
		if rec, err := s.store.GetDeployment(ctx, id); err != nil || (rec.Status != store.StatusPending && rec.Status != store.StatusRunning) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-tick.C:
		}
	}
}

// runSiteImageFollow waits delay, then makes the one pass.
func (s *Service) runSiteImageFollow(ctx context.Context, delay time.Duration) {
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return
	case <-t.C:
	}
	s.followSiteImages(ctx)
}
