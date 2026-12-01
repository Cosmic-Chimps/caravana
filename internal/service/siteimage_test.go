package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// An earlier release's static image. Caravana's list has none yet, so the tests name one: pastCaddy is Caravana's
// once the lab says so (pastIsCaravanas).
const (
	pastDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	pastCaddy  = "caddy@" + pastDigest
	// ownersCaddy is an image the owner chose: never Caravana's.
	ownersCaddy = "caddy@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// pastIsCaravanas makes pastCaddy one of Caravana's static images, as a release that moved its pin would.
func (l *siteLab) pastIsCaravanas() {
	l.svc.ownImage = func(ref string) (nomadjob.OwnImage, bool) {
		if nomadjob.ImageDigest(ref) == pastDigest {
			return nomadjob.OwnImage{Role: nomadjob.OwnRoleStatic, Name: "Caddy for static sites"}, true
		}
		return nomadjob.OwnImageOf(ref)
	}
}

// nothingIsCaravanas makes every image the owner's, so a deploy keeps the image it is given.
func (l *siteLab) nothingIsCaravanas() {
	l.svc.ownImage = func(string) (nomadjob.OwnImage, bool) { return nomadjob.OwnImage{}, false }
}

// setImage stores appID with its site service on image, without a deploy.
func (l *siteLab) setImage(t *testing.T, appID, image string) {
	t.Helper()
	rec, err := l.svc.GetApp(context.Background(), appID)
	if err != nil {
		t.Fatal(err)
	}
	a := rec.App
	a.Services = slices.Clone(a.Services)
	a.Services[0].Image = image
	if _, err := l.store.SaveApp(context.Background(), a, nil); err != nil {
		t.Fatal(err)
	}
}

func (l *siteLab) imageOf(t *testing.T, appID string) string {
	t.Helper()
	rec, err := l.svc.GetApp(context.Background(), appID)
	if err != nil {
		t.Fatal(err)
	}
	return rec.App.Services[0].Image
}

func imageWarning(rec store.DeploymentRecord) (app.Warning, bool) {
	for _, w := range rec.Warnings {
		if w.Field == "services[0].image" {
			return w, true
		}
	}
	return app.Warning{}, false
}

func newPastLab(t *testing.T) *siteLab {
	t.Helper()
	l := newSiteLab(t)
	l.registry.AddIndex("library/caddy", "past", pastDigest)
	return l
}

func TestSiteOnAnEarlierImageTakesTheCurrentOneOnUpload(t *testing.T) {
	ctx := context.Background()
	l := newPastLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.setImage(t, siteID, pastCaddy)
	l.pastIsCaravanas()

	rec := l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	if got := l.imageOf(t, siteID); got != nomadjob.DefaultStaticImage {
		t.Errorf("stored image = %q, want Caravana's current one", got)
	}
	if got := rec.Deployment.Digests["web"]; got != nomadjob.DefaultStaticImage {
		t.Errorf("deployed digest = %q, want the current image", got)
	}
	w, ok := imageWarning(rec)
	if !ok {
		t.Fatalf("warnings = %+v, want one on services[0].image", rec.Warnings)
	}
	want := "Caravana moved the site to its updated image for static sites: `" + nomadjob.ShortImage(nomadjob.DefaultStaticImage) + "`, was `caddy@aaaaaaaaaaaa`."
	if w.Message != want {
		t.Errorf("warning = %q, want %q", w.Message, want)
	}
}

func TestSiteOnTheOwnersImageKeepsIt(t *testing.T) {
	ctx := context.Background()
	l := newPastLab(t)
	l.registry.AddIndex("library/caddy", "owners", strings.TrimPrefix(ownersCaddy, "caddy@"))
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.setImage(t, siteID, ownersCaddy)
	l.pastIsCaravanas()

	rec := l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	if got := l.imageOf(t, siteID); got != ownersCaddy {
		t.Errorf("stored image = %q, want the owner's kept", got)
	}
	if _, ok := imageWarning(rec); ok {
		t.Errorf("warnings = %+v, want none about the image", rec.Warnings)
	}
}

func TestSiteRedeployMovesToTheCurrentImage(t *testing.T) {
	ctx := context.Background()
	l := newPastLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.setImage(t, siteID, pastCaddy)
	l.pastIsCaravanas()

	rec, err := l.svc.Redeploy(ctx, siteID, app.TriggerWebhook)
	if err != nil {
		t.Fatalf("Redeploy = %v", err)
	}
	final := waitFinal(t, l.store, rec.Deployment.ID)
	if final.Status != store.StatusHealthy {
		t.Fatalf("redeploy = %s (%s)", final.Status, final.Error)
	}
	if got := l.imageOf(t, siteID); got != nomadjob.DefaultStaticImage {
		t.Errorf("stored image = %q, want the current one saved", got)
	}
	if _, ok := imageWarning(final); !ok {
		t.Errorf("warnings = %+v, want the image warning", final.Warnings)
	}
	if final.Deployment.Digests["web"] != nomadjob.DefaultStaticImage {
		t.Errorf("digest = %q", final.Deployment.Digests["web"])
	}
}

// A rollback takes the owner's old files, not the old server.
func TestSiteRollbackTakesTheCurrentServer(t *testing.T) {
	ctx := context.Background()
	l := newPastLab(t)
	l.nothingIsCaravanas()
	l.upload(t, ctx, siteID, page("seed"), SiteOptions{})
	l.setImage(t, siteID, pastCaddy)
	v1 := l.upload(t, ctx, siteID, page("one"), SiteOptions{}) // the image stays: nothing is Caravana's yet
	l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	if got := v1.Deployment.Digests["web"]; got != pastCaddy {
		t.Fatalf("version one ran %q, want the past image", got)
	}

	l.pastIsCaravanas()
	back, err := l.svc.RedeployVersion(ctx, siteID, v1.Deployment.ID, app.TriggerManual)
	if err != nil {
		t.Fatalf("RedeployVersion = %v", err)
	}
	final := waitFinal(t, l.store, back.Deployment.ID)
	if final.Status != store.StatusHealthy {
		t.Fatalf("rollback = %s (%s)", final.Status, final.Error)
	}
	if got := final.Deployment.Digests["web"]; got != nomadjob.DefaultStaticImage {
		t.Errorf("rollback's digest = %q, want the current image", got)
	}
	if got := l.imageOf(t, siteID); got != nomadjob.DefaultStaticImage {
		t.Errorf("stored image = %q, want the current one", got)
	}
	if got := l.storedSite(t, siteID).Archive; got != v1.Definition.Services[0].Site.Archive {
		t.Errorf("stored archive = %s, want version one's files", got)
	}
	if _, ok := imageWarning(final); !ok {
		t.Errorf("warnings = %+v, want the image warning", final.Warnings)
	}
}

func TestSitePromotionAndCopyTakeTheCurrentServer(t *testing.T) {
	ctx := context.Background()
	l := newPastLab(t)
	l.nothingIsCaravanas()
	l.upload(t, ctx, siteID, page("seed"), SiteOptions{})
	l.setImage(t, siteID, pastCaddy)
	l.upload(t, ctx, siteID, page("staging"), SiteOptions{})
	l.pastIsCaravanas()

	// A copy: no deploy, no warning, but the server is already the current one.
	copied, _, err := l.svc.CopyApp(ctx, siteID, "production")
	if err != nil {
		t.Fatalf("CopyApp = %v", err)
	}
	if got := copied.App.Services[0].Image; got != nomadjob.DefaultStaticImage {
		t.Errorf("the copy's image = %q, want the current one", got)
	}

	// A promotion into the copy: the preview says so, and the target runs the current image.
	preview, err := l.svc.PreviewPromotion(ctx, siteID, "production")
	if err != nil {
		t.Fatalf("PreviewPromotion = %v", err)
	}
	if !slices.ContainsFunc(preview.Warnings, func(w app.Warning) bool { return w.Field == "services[0].image" }) {
		t.Errorf("the preview's warnings = %+v, want the image warning", preview.Warnings)
	}
	rec, err := l.svc.Promote(ctx, siteID, "production", Condition{}, app.TriggerManual)
	if err != nil {
		t.Fatalf("Promote = %v", err)
	}
	final := waitFinal(t, l.store, rec.Deployment.ID)
	if final.Status != store.StatusHealthy {
		t.Fatalf("promotion = %s (%s)", final.Status, final.Error)
	}
	if got := final.Deployment.Digests["web"]; got != nomadjob.DefaultStaticImage {
		t.Errorf("promotion's digest = %q, want the current image", got)
	}
	if got := l.imageOf(t, siteProdID); got != nomadjob.DefaultStaticImage {
		t.Errorf("production's image = %q", got)
	}
	if _, ok := imageWarning(final); !ok {
		t.Errorf("warnings = %+v, want the image warning", final.Warnings)
	}
}

func TestFollowSiteImagesRedeploysTheStaleOnes(t *testing.T) {
	ctx := context.Background()
	l := newPastLab(t)
	l.registry.AddIndex("library/caddy", "owners", strings.TrimPrefix(ownersCaddy, "caddy@"))
	l.nothingIsCaravanas()

	deploy := func(id, image string) {
		l.upload(t, ctx, id, page(id), SiteOptions{})
		l.setImage(t, id, image)
	}
	deploy("shop--staging--stale", pastCaddy)   // moves
	deploy("shop--staging--stopped", pastCaddy) // stopped: left
	deploy("shop--staging--owners", ownersCaddy)
	deploy("shop--staging--current", nomadjob.DefaultStaticImage)
	deploy("shop--staging--failing", pastCaddy) // newest deployment failed: the owner's to look at
	if _, err := l.svc.StopApp(ctx, "shop--staging--stopped", app.TriggerManual); err != nil {
		t.Fatal(err)
	}
	l.nomad.Default(api.Deployment{Status: api.DeploymentStatusFailed, StatusDescription: "Failed"})
	failing, err := l.svc.Redeploy(ctx, "shop--staging--failing", app.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if got := waitFinal(t, l.store, failing.Deployment.ID); got.Status == store.StatusHealthy {
		t.Fatalf("the failing site's deployment is %s, want it not healthy", got.Status)
	}
	l.nomad.Succeed()
	before := map[string]int{}
	for _, id := range []string{"shop--staging--stale", "shop--staging--stopped", "shop--staging--owners", "shop--staging--current", "shop--staging--failing"} {
		recs, err := l.svc.ListDeployments(ctx, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		before[id] = len(recs)
	}

	l.pastIsCaravanas()
	l.svc.followSiteImages(ctx)

	for id, n := range before {
		recs, err := l.svc.ListDeployments(ctx, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		if id == "shop--staging--stale" {
			if len(recs) != n+1 {
				t.Errorf("%s has %d deployments, want %d", id, len(recs), n+1)
				continue
			}
			newest := recs[0]
			if newest.Deployment.Trigger != app.TriggerUpdate || newest.Status != store.StatusHealthy {
				t.Errorf("%s: newest = %s %s, want a healthy deployment triggered by update", id, newest.Deployment.Trigger, newest.Status)
			}
			if newest.Deployment.Actor != "" {
				t.Errorf("actor = %q, want none: Caravana itself", newest.Deployment.Actor)
			}
			if got := l.imageOf(t, id); got != nomadjob.DefaultStaticImage {
				t.Errorf("%s: stored image = %q, want the current one", id, got)
			}
			if _, ok := imageWarning(newest); !ok {
				t.Errorf("%s: warnings = %+v, want the image warning", id, newest.Warnings)
			}
		} else if len(recs) != n {
			t.Errorf("%s has %d deployments, want %d (left alone)", id, len(recs), n)
		}
	}
	// A second pass finds nothing to do.
	l.svc.followSiteImages(ctx)
	if recs, _ := l.svc.ListDeployments(ctx, "shop--staging--stale", 0); len(recs) != before["shop--staging--stale"]+1 {
		t.Errorf("a second pass made another deployment: %d", len(recs))
	}
}

// An owner's upload made after the pass judged a site and before it redeploys is theirs: the pass leaves it, and
// neither supersedes the owner's deployment nor writes the older archive over their files.
func TestFollowSiteImagesLeavesASiteItsOwnerChangedMeanwhile(t *testing.T) {
	ctx := context.Background()
	l := newPastLab(t)
	l.nothingIsCaravanas()
	l.upload(t, ctx, siteID, page("seed"), SiteOptions{})
	l.setImage(t, siteID, pastCaddy)
	l.upload(t, ctx, siteID, page("old"), SiteOptions{}) // healthy, on the past image
	l.pastIsCaravanas()

	var owners store.DeploymentRecord
	l.svc.siteJudged = func(id string) {
		owners = l.upload(t, ctx, id, page("the owner's"), SiteOptions{})
	}
	l.svc.followSiteImages(ctx)

	if owners.Deployment.ID == "" {
		t.Fatal("the pass never judged the site")
	}
	recs, err := l.svc.ListDeployments(ctx, siteID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		if rec.Deployment.Trigger == app.TriggerUpdate {
			t.Errorf("deployment %s was made by the pass, want none: the owner's deploy came first", rec.Deployment.ID)
		}
	}
	if recs[0].Deployment.ID != owners.Deployment.ID || recs[0].Status != store.StatusHealthy {
		t.Errorf("newest = %s %s, want the owner's %s still live", recs[0].Deployment.ID, recs[0].Status, owners.Deployment.ID)
	}
	if got, want := l.storedSite(t, siteID).Archive, owners.Definition.Services[0].Site.Archive; got != want {
		t.Errorf("stored archive = %s, want the owner's %s", got, want)
	}
}

// redeployIf with a revision the app has left is refused before anything is saved or deployed, also when the
// redeploy would save nothing.
func TestRedeployIfRefusesAChangedApp(t *testing.T) {
	ctx := context.Background()
	l := newPastLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{}) // on the current image: a redeploy saves nothing
	rec, err := l.svc.GetApp(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	before, err := l.svc.ListDeployments(ctx, siteID, 0)
	if err != nil {
		t.Fatal(err)
	}

	_, err = l.svc.redeployIf(ctx, siteID, app.TriggerUpdate, Condition{IfRevision: rec.Revision})
	if !errors.Is(err, ErrAppChanged) {
		t.Fatalf("redeployIf at an old revision = %v, want ErrAppChanged", err)
	}
	after, _ := l.svc.ListDeployments(ctx, siteID, 0)
	if len(after) != len(before) {
		t.Errorf("deployments = %d, want %d: a refused redeploy records none", len(after), len(before))
	}
	now, _ := l.svc.GetApp(ctx, siteID)
	if _, err := l.svc.redeployIf(ctx, siteID, app.TriggerUpdate, Condition{IfRevision: now.Revision}); err != nil {
		t.Errorf("redeployIf at the current revision = %v, want it to go ahead", err)
	}
}

// The redeploy Caravana makes of itself is said "by Caravana" everywhere the service words who deployed.
func TestUpdateTriggerWords(t *testing.T) {
	rec := store.DeploymentRecord{Deployment: app.Deployment{Trigger: app.TriggerUpdate}}
	if got := deployWhoWords(rec); got != "by Caravana" {
		t.Errorf("deployWhoWords = %q", got)
	}
	if got := triggerLead(string(app.TriggerUpdate)); got != "by Caravana" {
		t.Errorf("triggerLead = %q", got)
	}
	if got := startedBy(app.TriggerUpdate); got != ", started by Caravana" {
		t.Errorf("startedBy = %q", got)
	}
}

// The warning says whose image the site moved to: Caravana's updated one, or the one the installation sets.
func TestSiteImageWarningWords(t *testing.T) {
	const old = "caddy@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const next = "ghcr.io/cosmic-chimps/caravana-static@sha256:1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d1a2b"
	if got, want := siteImageWarning(old, next, true).Message,
		"Caravana moved the site to its updated image for static sites: `caravana-static@1a2b3c4d5e6f`, was `caddy@aaaaaaaaaaaa`."; got != want {
		t.Errorf("own = %q, want %q", got, want)
	}
	if got, want := siteImageWarning(old, next, false).Message,
		"Caravana moved the site to the image this installation sets for static sites: `caravana-static@1a2b3c4d5e6f`, was `caddy@aaaaaaaaaaaa`."; got != want {
		t.Errorf("set = %q, want %q", got, want)
	}
}

// With an image the installation sets (nothing of Caravana's is the target), a site on an earlier pin moves to it
// and the warning says so.
func TestSiteMovesToTheInstallationsOwnImage(t *testing.T) {
	ctx := context.Background()
	l := newPastLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.setImage(t, siteID, pastCaddy)
	l.svc.ownImage = func(ref string) (nomadjob.OwnImage, bool) {
		if nomadjob.ImageDigest(ref) == pastDigest { // the earlier pin is Caravana's; the current image isn't
			return nomadjob.OwnImage{Role: nomadjob.OwnRoleStatic, Name: "Caddy for static sites"}, true
		}
		return nomadjob.OwnImage{}, false
	}
	rec := l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	w, ok := imageWarning(rec)
	want := "Caravana moved the site to the image this installation sets for static sites: `" + nomadjob.ShortImage(nomadjob.DefaultStaticImage) + "`, was `caddy@aaaaaaaaaaaa`."
	if !ok || w.Message != want {
		t.Errorf("warnings = %+v, want %q", rec.Warnings, want)
	}
}
