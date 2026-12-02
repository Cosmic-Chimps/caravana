package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/imagetags"
	"github.com/cosmic-chimps/caravana/internal/registry"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Keeping images current (feature 066). The scanner says what is wrong in the
// images apps run; this finds the newer image the project already published and
// judges, from the two stored scans, whether it fixes anything. A candidate is
// one row per service in image_candidates (store/imageupdates.go); the verdict is
// derived on every read from the two images' stored findings, never stored.
//
// Nothing here does anything while the image scanner isn't installed: without it
// there is nothing to judge a candidate by.

// The kinds of a candidate, as the store has them.
const (
	ImageUpdateTag   = store.ImageKindTag
	ImageUpdatePatch = store.ImageKindPatch
	ImageUpdateMinor = store.ImageKindMinor
)

// The automatic modes of an app's settings (plan D4).
const (
	ImageAutoOff   = store.ImageAutoOff
	ImageAutoTag   = store.ImageAutoTag
	ImageAutoPatch = store.ImageAutoPatch
)

// What ServiceScan.Rebuild says: a service Caravana can't update to a newer image
// because its image is the owner's own build (plan D9).
const (
	RebuildGit = "git" // built from a Git repository on the host (050): Build again takes the newest base
	RebuildCI  = "ci"  // built by the owner's CI, which deployed it with an origin repository
)

// The scan states of a candidate image (ImageUpdateView.Scan).
const (
	UpdateScanNone    = "none" // nothing queued and nothing stored yet
	UpdateScanQueued  = store.ScanQueued
	UpdateScanRunning = store.ScanRunning
	UpdateScanOK      = store.ScanOK
	UpdateScanFailed  = store.ScanFailed
	UpdateScanSkipped = store.ScanSkipped
)

// imageUpdateCheckLimit is how long the daily pass lets the check take.
const imageUpdateCheckLimit = 10 * time.Minute

// ImageUpdateSettings is what the owner chose for updating one app's images
// (plan D4). The zero value reads as the defaults: off, any hour, no versions.
type ImageUpdateSettings struct {
	// Auto is "off", "tag" (when the tag moved) or "patch" (when it moved or a
	// newer patch version exists).
	Auto string
	// Hour is the UTC hour automatic updates run in; nil means any hour.
	Hour *int
	// Versions says per service how far to look for a newer version tag: "patch"
	// or "minor". A service not listed gets no version candidates.
	Versions map[string]string
}

// ImageUpdateView is a service's candidate and what is known of it.
type ImageUpdateView struct {
	// Kind is "tag", "patch" or "minor"; Ref the image to write in the app and
	// Image the candidate pinned by digest, which is what was scanned and what an
	// update deploys; Current the live pinned image it would replace.
	Kind, Ref, Image, Current string
	// FoundAt is when Image was first seen as the candidate.
	FoundAt time.Time
	// Scan is the state of the candidate's scan: queued, running, ok, failed,
	// skipped, or none; Reason is Caravana's sentence for the last two.
	Scan, Reason string
	// Verdict is what the candidate does to the live image's findings. It is the
	// zero Verdict (Scanned false) until both images have a stored result.
	Verdict imagetags.Verdict
	// FailedImage is the newest candidate whose update failed ("" when none) and
	// FailedAt when; Failed says that is this very Image, so it is never applied
	// on its own.
	FailedImage string
	FailedAt    time.Time
	Failed      bool
}

// updateKey names a service of an app.
type updateKey struct{ App, Service string }

// CheckImageUpdates looks for a newer image for every service of appID's live
// deployment (every app's when appID is ""), stores what it finds and queues a
// scan of each candidate (plan D6), and returns when that is done. It needs the
// image scanner installed (ErrScannerNotInstalled) and, for one app, deploy level
// on it; for every app, an admin. Only one check goes at a time: a call made while
// one runs returns at once, since that check is already looking. An owner's check
// is noted in the audit log.
func (s *Service) CheckImageUpdates(ctx context.Context, appID string) error {
	if err := s.beginImageUpdateCheck(ctx, appID); err != nil {
		return err
	}
	return s.checkImageUpdates(ctx, appID)
}

// RequestImageUpdateCheck is CheckImageUpdates that answers once the request is
// accepted: the refusals (access, scanner, app) come back now, and the check goes on
// in the background for at most imageUpdateCheckLimit. What it finds reaches the
// readers through the ChangeScans notice. The API's check routes use it, since a
// check of every app reads a registry per service.
func (s *Service) RequestImageUpdateCheck(ctx context.Context, appID string) error {
	if err := s.beginImageUpdateCheck(ctx, appID); err != nil {
		return err
	}
	bg := s.background()
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		checkCtx, cancel := context.WithTimeout(bg, imageUpdateCheckLimit)
		defer cancel()
		if err := s.checkImageUpdates(checkCtx, appID); err != nil && bg.Err() == nil {
			s.log.Warn("image updates: the check failed", "app", appID, "error", err)
		}
	}()
	return nil
}

// beginImageUpdateCheck is what both entry points settle before any check: the
// access, the scanner, the app, and the audit note.
func (s *Service) beginImageUpdateCheck(ctx context.Context, appID string) error {
	need, target := NeedAdmin(), Target{}
	if appID != "" {
		need, target = NeedApp(LevelDeploy), Target{AppID: appID}
	}
	if err := s.Allow(ctx, need, target); err != nil {
		return err
	}
	installed, err := s.scannerInstalled(ctx)
	if err != nil {
		return err
	}
	if !installed {
		return ErrScannerNotInstalled
	}
	if appID != "" {
		if _, err := s.store.GetApp(ctx, appID); err != nil {
			return err
		}
	}
	res := settingsResource("image-updates")
	if appID != "" {
		res = appResource(appID)
	}
	s.noteSetting(ctx, audit.ActionRequested, res, nil, audit.Change{Path: "image updates check", Op: audit.OpAdded, To: "requested"})
	return nil
}

// checkImageUpdates is the check without the access, the scanner and the audit
// asks: the daily pass runs it (the scanner is known to be installed there).
func (s *Service) checkImageUpdates(ctx context.Context, appID string) error {
	if !s.scan.updateCheck.TryLock() {
		return nil
	}
	defer s.scan.updateCheck.Unlock()

	var recs []store.AppRecord
	if appID != "" {
		rec, err := s.store.GetApp(ctx, appID)
		if err != nil {
			return err
		}
		recs = []store.AppRecord{rec}
	} else {
		var err error
		if recs, err = s.store.ListApps(ctx); err != nil {
			return err
		}
	}
	rows, err := s.store.ListImageCandidates(ctx, appID)
	if err != nil {
		return err
	}
	byApp := map[string]map[string]store.ImageCandidate{}
	for _, c := range rows {
		if byApp[c.AppID] == nil {
			byApp[c.AppID] = map[string]store.ImageCandidate{}
		}
		byApp[c.AppID][c.Service] = c
	}
	hintRows, err := s.store.ListImageHints(ctx, appID)
	if err != nil {
		return err
	}
	hintsByApp := map[string]map[string]store.ImageHint{}
	for _, h := range hintRows {
		if hintsByApp[h.AppID] == nil {
			hintsByApp[h.AppID] = map[string]store.ImageHint{}
		}
		hintsByApp[h.AppID][h.Service] = h
	}
	changed := false
	for _, rec := range recs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.checkAppImages(ctx, rec, byApp[rec.App.ID], hintsByApp[rec.App.ID]) {
			changed = true
			s.publish(Change{AppID: rec.App.ID, What: ChangeScans})
		}
	}
	if changed {
		s.publish(Change{What: ChangeScans})
		s.publish(Change{What: ChangeAttention})
	}
	return nil
}

// checkAppImages checks one app, given its stored candidates and hints by service,
// and reports whether it changed any. A failure for one service is logged and
// leaves that service's rows as they were.
func (s *Service) checkAppImages(ctx context.Context, rec store.AppRecord, have map[string]store.ImageCandidate, hints map[string]store.ImageHint) (changed bool) {
	id := rec.App.ID
	dropAll := func() bool {
		for name := range have {
			if err := s.store.DeleteImageCandidate(ctx, id, name); err != nil {
				s.log.Warn("image updates: delete a candidate", "app", id, "service", name, "error", err)
			}
		}
		for name := range hints {
			if err := s.store.DeleteImageHint(ctx, id, name); err != nil {
				s.log.Warn("image updates: delete a hint", "app", id, "service", name, "error", err)
			}
		}
		return len(have) > 0 || len(hints) > 0
	}
	if !rec.App.Defined() || rec.StoppedAt != nil {
		return dropAll()
	}
	live, err := s.store.LatestHealthyDeployment(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return dropAll()
	}
	if err != nil {
		s.log.Warn("image updates: read the live deployment", "app", id, "error", err)
		return false
	}
	// A deployment pending, running or failed after the live one: the owner or Caravana is in
	// the middle of something. Leave the rows as they are. A failed update isn't in the way: its
	// image is marked, and a newer one may still come.
	newest, err := s.store.ListDeployments(ctx, id, 1)
	if err != nil {
		s.log.Warn("image updates: read the newest deployment", "app", id, "error", err)
		return false
	}
	if inTheWay(newest, live) {
		return false
	}
	set, err := s.store.GetImageUpdateSettings(ctx, id)
	if err != nil {
		s.log.Warn("image updates: read the settings", "app", id, "error", err)
		return false
	}

	kept := map[string]bool{}
	for _, svc := range rec.App.Services {
		cand, found, err := s.findCandidate(ctx, rec.App, svc, live, set)
		if err != nil {
			// The registry's error is the client's: it never quotes a body. Name the image only.
			s.log.Warn("image updates: look for a newer image", "app", id, "service", svc.Name, "image", svc.Image, "error", err)
			kept[svc.Name] = true
			continue
		}
		if !found {
			continue
		}
		kept[svc.Name] = true
		cand.AppID, cand.Service = id, svc.Name
		prior, had := have[svc.Name]
		if !had || prior.Image != cand.Image || prior.Kind != cand.Kind || prior.Ref != cand.Ref || prior.Current != cand.Current {
			changed = true
		}
		if err := s.store.UpsertImageCandidate(ctx, cand); err != nil {
			s.log.Warn("image updates: store a candidate", "app", id, "service", svc.Name, "error", err)
			continue
		}
		s.queueCandidateScan(ctx, cand.Image)
	}
	for name := range have {
		if kept[name] {
			continue
		}
		if err := s.store.DeleteImageCandidate(ctx, id, name); err != nil {
			s.log.Warn("image updates: delete a candidate", "app", id, "service", name, "error", err)
			continue
		}
		changed = true
	}
	if s.checkAppHints(ctx, rec.App, live, set, hints) {
		changed = true
	}
	return changed
}

// checkAppHints looks for a newer version of each service whose version line is
// off (findHint), stores what it finds and drops the hints that no longer apply,
// and reports whether any hint changed. A hint is never scanned. A registry error
// leaves that service's hint as it was.
func (s *Service) checkAppHints(ctx context.Context, a app.App, live store.DeploymentRecord, set store.ImageUpdateSettings, have map[string]store.ImageHint) (changed bool) {
	kept := map[string]bool{}
	for _, svc := range a.Services {
		h, found, err := s.findHint(ctx, svc, live, set)
		if err != nil {
			// The registry's error never quotes a body. Name the image only.
			s.log.Warn("image updates: look for a newer version", "app", a.ID, "service", svc.Name, "image", svc.Image, "error", err)
			kept[svc.Name] = true
			continue
		}
		if !found {
			continue
		}
		kept[svc.Name] = true
		h.AppID, h.Service = a.ID, svc.Name
		if prior, had := have[svc.Name]; !had || prior.Ref != h.Ref || prior.Patch != h.Patch || prior.Minor != h.Minor {
			changed = true
		}
		if err := s.store.UpsertImageHint(ctx, h); err != nil {
			s.log.Warn("image updates: store a hint", "app", a.ID, "service", svc.Name, "error", err)
		}
	}
	for name := range have {
		if kept[name] {
			continue
		}
		if err := s.store.DeleteImageHint(ctx, a.ID, name); err != nil {
			s.log.Warn("image updates: delete a hint", "app", a.ID, "service", name, "error", err)
			continue
		}
		changed = true
	}
	return changed
}

// queueCandidateScan queues a scan of a candidate image unless it has a result
// younger than a day; an open run for it is the queued one (queueScan returns it),
// so an image several services or apps share is scanned once.
func (s *Service) queueCandidateScan(ctx context.Context, image string) {
	if prior, err := s.store.GetImageScan(ctx, image); err == nil && prior.HasResult() &&
		s.clock.Now().Sub(prior.ScannedAt) < scanFreshFor {
		return
	}
	if _, err := s.queueScan(ctx, image, store.ScanTriggerCandidate); err != nil {
		s.log.Warn("image updates: queue the scan of a candidate", "image", image, "error", err)
	}
}

// rebuildOf says whether the service's image is the owner's own build, so its way
// to a newer base is a rebuild (plan D9): a service built from Git on the host, or
// a service of an app whose live deployment came from CI with an origin repository
// when the service's image is named like that repository (ghcr.io/acme/web for
// acme/web, case aside): CI built that one. An upstream image beside it (a
// postgres of the same app) is no build of the owner's and gets candidates. It
// returns what built it ("git" or "ci"), the repository, and for Git the branch;
// "" when the service is an upstream image.
func rebuildOf(svc app.Service, live store.DeploymentRecord) (kind, from, branch string) {
	if svc.Build != nil {
		branch = svc.Build.Branch
		if branch == "" {
			branch = app.DefaultBuildBranch
		}
		return RebuildGit, svc.Build.Repository, branch
	}
	if o := live.Deployment.Origin; o != nil && o.Repository != "" && builtBy(svc.Image, o.Repository) {
		return RebuildCI, o.Repository, ""
	}
	return "", "", ""
}

// builtBy says the image's repository has the origin repository's name as its last
// segment: CI pushes owner/name to <registry>/<owner>/name, and a mirror path may
// differ in the owner, never in the name.
func builtBy(image, repository string) bool {
	ref, err := registry.Parse(image)
	if err != nil {
		return false
	}
	last := func(s string) string {
		s = strings.TrimSuffix(strings.Trim(s, "/"), ".git")
		return strings.ToLower(s[strings.LastIndex(s, "/")+1:])
	}
	return last(repository) != "" && last(ref.Repository) == last(repository)
}

// lookupImage says whether a service of the live deployment can have a newer image
// at all, and returns what the look-up starts from: the live pinned image and the
// stored image reference, parsed. It can't when the service is built or built in CI,
// is one of Caravana's own, runs an image that isn't pinned by digest, or names an
// image the owner pinned by digest.
func (s *Service) lookupImage(svc app.Service, live store.DeploymentRecord) (liveImage string, ref registry.Reference, ok bool) {
	if kind, _, _ := rebuildOf(svc, live); kind != "" {
		return "", registry.Reference{}, false
	}
	liveImage = live.Deployment.Digests[svc.Name]
	if !scannable(liveImage) {
		return "", registry.Reference{}, false
	}
	if _, own := s.ownServiceImage(svc, svc.Image); own {
		return "", registry.Reference{}, false
	}
	if _, own := s.ownServiceImage(svc, liveImage); own {
		return "", registry.Reference{}, false
	}
	ref, err := registry.Parse(svc.Image)
	if err != nil || ref.Digest != "" {
		return "", registry.Reference{}, false // unreadable (a deploy would have said) or pinned by the owner
	}
	return liveImage, ref, true
}

// findHint looks for a newer version tag of a service whose version line is off
// (no versions setting): the newest patch of its tag and the newest tag with a
// higher minor. It is only a hint for the owner, never scanned and never a
// candidate. It returns false when the service can't have one, has its line on
// (findCandidate looks then), names a tag that isn't a release version, or is on
// the newest. An error is the registry's, and means "unknown": the caller leaves
// the stored hint.
func (s *Service) findHint(ctx context.Context, svc app.Service, live store.DeploymentRecord, set store.ImageUpdateSettings) (store.ImageHint, bool, error) {
	_, ref, ok := s.lookupImage(svc, live)
	if !ok || set.Versions[svc.Name] != "" {
		return store.ImageHint{}, false, nil
	}
	v, ok := imagetags.ParseVersion(ref.Tag)
	// A tag with one number ("17") has no line to look in: it moves instead, and is a "tag" candidate.
	if !ok || v.IsPre() || v.Parts < 2 {
		return store.ImageHint{}, false, nil
	}
	tags, err := s.deployer.ListTags(ctx, svc.Image)
	if err != nil {
		return store.ImageHint{}, false, err
	}
	h := store.ImageHint{Ref: svc.Image}
	h.Patch, _ = imagetags.Newest(v, tags, imagetags.LinePatch)
	// The newest of the minor line is also the newest patch when no higher minor exists: say it once.
	if newest, ok := imagetags.Newest(v, tags, imagetags.LineMinor); ok {
		if nv, ok := imagetags.ParseVersion(newest); ok && nv.Minor > v.Minor {
			h.Minor = newest
		}
	}
	return h, h.Patch != "" || h.Minor != "", nil
}

// findCandidate looks for a newer image for one service of the live deployment
// (plan D1). It returns false when the service can't have one: built or built in
// CI, pinned by the owner, one of Caravana's own, or already on the newest. An
// error is the registry's, and means "unknown": the caller leaves the row.
func (s *Service) findCandidate(ctx context.Context, a app.App, svc app.Service, live store.DeploymentRecord, set store.ImageUpdateSettings) (store.ImageCandidate, bool, error) {
	liveImage, ref, ok := s.lookupImage(svc, live)
	if !ok {
		return store.ImageCandidate{}, false, nil
	}

	// A newer version in the line the owner chose wins over a moved tag: it usually carries both.
	if line := set.Versions[svc.Name]; line != "" {
		if v, ok := imagetags.ParseVersion(ref.Tag); ok {
			tags, err := s.deployer.ListTags(ctx, svc.Image)
			if err != nil {
				return store.ImageCandidate{}, false, err
			}
			if newest, ok := imagetags.Newest(v, tags, imageLine(line)); ok {
				candRef := ref.Name + ":" + newest
				pinned, err := s.deployer.ResolveImage(ctx, candRef)
				if err != nil {
					return store.ImageCandidate{}, false, err
				}
				if pinned != liveImage {
					return store.ImageCandidate{Kind: line, Current: liveImage, Ref: candRef, Image: pinned}, true, nil
				}
			}
		}
	}
	pinned, err := s.deployer.ResolveImage(ctx, svc.Image)
	if err != nil {
		return store.ImageCandidate{}, false, err
	}
	if pinned == liveImage {
		return store.ImageCandidate{}, false, nil
	}
	return store.ImageCandidate{Kind: store.ImageKindTag, Current: liveImage, Ref: svc.Image, Image: pinned}, true, nil
}

// imageLine is the version line a settings value names.
func imageLine(kind string) imagetags.Line {
	if kind == store.ImageKindMinor {
		return imagetags.LineMinor
	}
	return imagetags.LinePatch
}

// toFindings converts stored findings to what imagetags.Judge reads. The advisory
// is the scanner's own ID, the same on every image that has it.
func toFindings(stored []store.StoredFinding) []imagetags.Finding {
	out := make([]imagetags.Finding, len(stored))
	for i, f := range stored {
		out[i] = imagetags.Finding{Advisory: f.Advisory, Package: f.Package, Severity: int(f.Severity), Fixable: f.Fixable(), KEV: f.KEV}
	}
	return out
}

// updateViews builds the view of each candidate, reading the store once for all of
// them: the stored scans, the queued and running runs, and the critical and high
// findings of the images that have a result. A candidate is judged only when both
// its images have one.
func (s *Service) updateViews(ctx context.Context, cands []store.ImageCandidate) (map[updateKey]*ImageUpdateView, error) {
	out := map[updateKey]*ImageUpdateView{}
	if len(cands) == 0 {
		return out, nil
	}
	all, err := s.store.ListImageScans(ctx)
	if err != nil {
		return nil, err
	}
	scans := map[string]store.ImageScan{}
	for _, sc := range all {
		scans[sc.Image] = sc
	}
	open, err := s.openRunsByImage(ctx)
	if err != nil {
		return nil, err
	}
	var images []string
	for _, c := range cands {
		for _, image := range []string{c.Current, c.Image} {
			if sc, ok := scans[image]; ok && sc.HasResult() && !slices.Contains(images, image) {
				images = append(images, image)
			}
		}
	}
	findings, err := s.store.SevereFindings(ctx, images)
	if err != nil {
		return nil, err
	}
	for _, c := range cands {
		v := &ImageUpdateView{Kind: c.Kind, Ref: c.Ref, Image: c.Image, Current: c.Current, FoundAt: c.FoundAt,
			FailedImage: c.FailedImage, FailedAt: c.FailedAt, Failed: c.FailedImage != "" && c.FailedImage == c.Image}
		sc, scanned := scans[c.Image]
		switch run := open[c.Image]; {
		case run != nil:
			v.Scan = run.Status
		case scanned && sc.HasResult():
			v.Scan = UpdateScanOK
		case scanned && (sc.Status == store.ScanFailed || sc.Status == store.ScanSkipped):
			v.Scan, v.Reason = sc.Status, sc.Reason
		default:
			v.Scan = UpdateScanNone
		}
		cur, curOK := scans[c.Current]
		if scanned && sc.HasResult() && curOK && cur.HasResult() {
			v.Verdict = imagetags.Judge(toFindings(findings[c.Current]), toFindings(findings[c.Image]))
		}
		out[updateKey{c.AppID, c.Service}] = v
	}
	return out, nil
}

// betterCandidates returns, for the given apps, the services whose candidate is
// Better (plan D7): scanned on both sides, it fixes a fixable critical or high
// finding and adds no critical one. Only a candidate that still replaces what is
// live counts (its Current is the service's live image), and the apps are read in
// a handful of queries whatever their number, so the needs-you list can ask it on
// every read. A stopped app has none.
func (s *Service) betterCandidates(ctx context.Context, apps []store.AppRecord) (map[updateKey]ImageUpdateView, error) {
	out := map[updateKey]ImageUpdateView{}
	cands, err := s.store.ListImageCandidates(ctx, "")
	if err != nil || len(cands) == 0 {
		return out, err
	}
	running := map[string]bool{}
	for _, rec := range apps {
		if rec.StoppedAt == nil {
			running[rec.App.ID] = true
		}
	}
	uses, err := s.liveUsesIn(ctx, apps)
	if err != nil {
		return nil, err
	}
	liveImage := map[updateKey]string{}
	for _, u := range uses {
		liveImage[updateKey{u.App, u.Service}] = u.Image
	}
	var mine []store.ImageCandidate
	for _, c := range cands {
		if running[c.AppID] && liveImage[updateKey{c.AppID, c.Service}] == c.Current {
			mine = append(mine, c)
		}
	}
	views, err := s.updateViews(ctx, mine)
	if err != nil {
		return nil, err
	}
	for k, v := range views {
		if v.Verdict.Better {
			out[k] = *v
		}
	}
	return out, nil
}

// ImageUpdateSettings returns the app's settings (the defaults before it saved
// any). An app that doesn't exist is store.ErrNotFound.
func (s *Service) ImageUpdateSettings(ctx context.Context, appID string) (ImageUpdateSettings, error) {
	if err := s.Allow(ctx, NeedApp(LevelView), Target{AppID: appID}); err != nil {
		return ImageUpdateSettings{}, err
	}
	if _, err := s.store.GetApp(ctx, appID); err != nil {
		return ImageUpdateSettings{}, err
	}
	return s.imageUpdateSettings(ctx, appID)
}

func (s *Service) imageUpdateSettings(ctx context.Context, appID string) (ImageUpdateSettings, error) {
	set, err := s.store.GetImageUpdateSettings(ctx, appID)
	if err != nil {
		return ImageUpdateSettings{}, err
	}
	return ImageUpdateSettings{Auto: set.Auto, Hour: set.Hour, Versions: set.Versions}, nil
}

// SetImageUpdateSettings validates and stores the app's settings (maintain level).
// A bad value is an *app.FieldError naming it: auto, hour, versions.<service> (the
// service must be in the stored app, its image must have a version tag and no
// digest, and the value must be patch or minor). auto "patch" with no versions is
// allowed: it then acts as "tag".
func (s *Service) SetImageUpdateSettings(ctx context.Context, appID string, in ImageUpdateSettings) (ImageUpdateSettings, error) {
	if err := s.Allow(ctx, NeedApp(LevelMaintain), Target{AppID: appID}); err != nil {
		return ImageUpdateSettings{}, err
	}
	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return ImageUpdateSettings{}, err
	}
	switch in.Auto {
	case ImageAutoOff, ImageAutoTag, ImageAutoPatch:
	default:
		return ImageUpdateSettings{}, app.NewFieldError("auto", "must be off, tag or patch")
	}
	if in.Hour != nil && (*in.Hour < 0 || *in.Hour > 23) {
		return ImageUpdateSettings{}, app.NewFieldError("hour", "must be an hour from 0 to 23 (UTC), or empty for any hour")
	}
	for name, kind := range in.Versions {
		field := "versions." + name
		i := slices.IndexFunc(rec.App.Services, func(sv app.Service) bool { return sv.Name == name })
		if i < 0 {
			return ImageUpdateSettings{}, app.NewFieldError(field, "%q is not a service of this app", name)
		}
		if kind != ImageUpdatePatch && kind != ImageUpdateMinor {
			return ImageUpdateSettings{}, app.NewFieldError(field, "must be patch or minor")
		}
		svc := rec.App.Services[i]
		ref, err := registry.Parse(svc.Image)
		if err != nil || ref.Digest != "" {
			return ImageUpdateSettings{}, app.NewFieldError(field, "the image of %q is pinned by a digest, so it has no newer version to look for", name)
		}
		if _, ok := imagetags.ParseVersion(ref.Tag); !ok {
			return ImageUpdateSettings{}, app.NewFieldError(field, "the tag %q of %q is not a version (like 1.4.2), so there is no newer version to look for", ref.Tag, name)
		}
	}
	was, err := s.imageUpdateSettings(ctx, appID)
	if err != nil {
		return ImageUpdateSettings{}, err
	}
	versions := map[string]string{}
	for name, kind := range in.Versions {
		versions[name] = kind
	}
	if err := s.store.SaveImageUpdateSettings(ctx, store.ImageUpdateSettings{AppID: appID, Auto: in.Auto, Hour: in.Hour, Versions: versions}); err != nil {
		return ImageUpdateSettings{}, err
	}
	in.Versions = versions
	if changes := audit.Diff(imageUpdateSettingsView(was), imageUpdateSettingsView(in)); len(changes) > 0 {
		s.noteApp(ctx, audit.ActionUpdated, appID, nil, changes...)
	} else {
		s.noChange(ctx)
	}
	s.publish(Change{AppID: appID, What: ChangeScans})
	return in, nil
}

// imageUpdateSettingsView is the settings as the audit diff reads them.
func imageUpdateSettingsView(v ImageUpdateSettings) map[string]any {
	hour := "any"
	if v.Hour != nil {
		hour = fmt.Sprintf("%02d:00 UTC", *v.Hour)
	}
	versions := map[string]any{}
	for name, kind := range v.Versions {
		versions[name] = kind
	}
	auto := v.Auto
	if auto == "" {
		auto = ImageAutoOff
	}
	return map[string]any{"imageUpdates": map[string]any{"auto": auto, "hour": hour, "versions": versions}}
}

// inTheWay says the app's newest deployment (newest holds at most one) stands between its live one and an
// update: it is pending or running, or it ended without being healthy and wasn't an update of images. A failed or
// reverted update leaves the live deployment running and the app as it was, apart from a newer version's tag:
// the owner may try it again by hand, and the check keeps looking for a newer image.
func inTheWay(newest []store.DeploymentRecord, live store.DeploymentRecord) bool {
	if len(newest) == 0 || newest[0].Deployment.ID == live.Deployment.ID {
		return false
	}
	n := newest[0]
	failed := n.Status == store.StatusFailed || n.Status == store.StatusReverted
	return !failed || n.ImageUpdate == nil
}
