package service

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/registry"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Reading image scans (feature 044, D12) and the scanner's settings. These are
// the models the API and the console draw; nothing here is the scanner's own
// text.

// ScanSettings are the owner's settings for scanning.
type ScanSettings struct {
	// NotifyLevel is "critical" or "high": the lowest severity that opens a
	// needs-you item.
	NotifyLevel string
	// RefuseFixableCritical makes a deploy of an image with a fixable critical
	// finding fail (the gate).
	RefuseFixableCritical bool
	// DailyHour is the UTC hour, 0 to 23, the daily rescan starts at or after.
	DailyHour int
	// DatabaseURL is the scanner's database update URL (a mirror's latest.json),
	// https:// or empty for the scanner's own.
	DatabaseURL string
}

// ScanSettings returns the settings (the defaults before the owner saved any).
func (s *Service) ScanSettings(ctx context.Context) (ScanSettings, error) {
	set, err := s.store.GetScanSettings(ctx)
	if err != nil {
		return ScanSettings{}, err
	}
	return ScanSettings{NotifyLevel: set.NotifyLevel, RefuseFixableCritical: set.RefuseFixableCritical,
		DailyHour: set.DailyHour, DatabaseURL: set.DatabaseURL}, nil
}

// SetScanSettings validates and stores the settings. A bad value is an
// *app.FieldError naming it (notifyLevel, dailyHour, databaseUrl); turning the
// gate on while the image scanner isn't installed is ErrScannerNotInstalled.
func (s *Service) SetScanSettings(ctx context.Context, in ScanSettings) (ScanSettings, error) {
	in.DatabaseURL = strings.TrimSpace(in.DatabaseURL)
	switch {
	case in.NotifyLevel != "critical" && in.NotifyLevel != "high":
		return ScanSettings{}, app.NewFieldError("notifyLevel", "must be critical or high")
	case in.DailyHour < 0 || in.DailyHour > 23:
		return ScanSettings{}, app.NewFieldError("dailyHour", "must be an hour from 0 to 23 (UTC)")
	}
	if err := checkDatabaseURL(in.DatabaseURL); err != nil {
		return ScanSettings{}, err
	}
	if in.RefuseFixableCritical {
		installed, err := s.scannerInstalled(ctx)
		if err != nil {
			return ScanSettings{}, err
		}
		if !installed {
			return ScanSettings{}, ErrScannerNotInstalled
		}
	}
	was, _ := s.ScanSettings(ctx)
	if err := s.store.SaveScanSettings(ctx, store.ScanSettings{NotifyLevel: in.NotifyLevel,
		RefuseFixableCritical: in.RefuseFixableCritical, DailyHour: in.DailyHour, DatabaseURL: in.DatabaseURL}); err != nil {
		return ScanSettings{}, err
	}
	if changes := audit.Diff(scanSettingsView(was), scanSettingsView(in)); len(changes) > 0 {
		s.noteSetting(ctx, audit.ActionUpdated, settingsResource("scans"), nil, changes...)
	} else {
		s.noChange(ctx)
	}
	s.publish(Change{What: ChangeScans})
	s.publish(Change{What: ChangeAttention}) // the notify level moves what is listed
	return in, nil
}

// checkDatabaseURL accepts an empty URL or an https:// one with a host and no
// user name or password (the URL is kept in the clear).
func checkDatabaseURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Scheme != "https" || u.Hostname() == "":
		return app.NewFieldError("databaseUrl", "must be an https:// address, or empty to use the scanner's own")
	case u.User != nil:
		return app.NewFieldError("databaseUrl", "must not hold a user name or password")
	}
	return nil
}

// ScanFinding is a stored finding with what the readers add: whether it can be
// fixed and what to do about it, in Caravana's words.
type ScanFinding struct {
	store.StoredFinding
	Fixable     bool
	Remediation string
}

// ImageScanView is an image's stored scan: the counts, the newest try and, when
// asked for, the findings.
type ImageScanView struct {
	store.ImageScan
	Findings []ScanFinding
}

// ServiceScan is one service's image and what is known of its scan.
type ServiceScan struct {
	Service string
	Image   string
	// Servers are the servers running a copy of the service now; empty when
	// that isn't known (the deployment isn't the live one, or Nomad couldn't be
	// read).
	Servers []string
	// Scan is the stored scan; nil before the image's first.
	Scan *ImageScanView
	// Open is the run queued or running for the image; nil when none is.
	Open *store.ScanRun
	// Caravana is what the image is, in the console's words ("Caddy for static sites"), when it is one of
	// Caravana's own images (feature 065); "" for an image of the owner's. The owner can't change such an
	// image, so each of its findings' Remediation is CaravanaFix.
	Caravana string
	// Update is the newer image found for the service (feature 066) and what is
	// known of it; nil when there is none, or when the view isn't of the live
	// deployment.
	Update *ImageUpdateView
	// Hint is the newer version of the service's image found while its version line
	// is off: only a hint, never scanned and never offered. Nil when there is none,
	// when the service names another tag than the hint was found for, when its
	// version line has been turned on since, when its image is the owner's own
	// build, and when the view isn't of the live deployment.
	Hint *ImageHintView
	// Rebuild says the service's image is the owner's own build: "git" (built
	// from a Git repository here, so Build again takes the newest base) or "ci"
	// (built by the owner's CI). RebuildFrom is the repository, RebuildBranch the
	// branch for "git". Such a service has no Update.
	Rebuild, RebuildFrom, RebuildBranch string
}

// ImageHintView is the newer version tags of a service's image: Patch the newest
// of its own minor, Minor the newest with a higher minor. Each is "" when there is
// none; the view exists only when one is not.
type ImageHintView struct {
	Patch, Minor string
}

// AppScanView is an app's scans: one entry per service of the live deployment.
type AppScanView struct {
	App string
	// Installed says the image scanner is installed. When it isn't, Services is
	// empty and the page says so.
	Installed bool
	Services  []ServiceScan
	// Settings are the app's image update settings (feature 066); the defaults
	// before it saved any. Set only while the scanner is installed.
	Settings ImageUpdateSettings
}

// AppScan reads the scans of the images the app's live deployment (its newest
// healthy one) runs. An app that doesn't exist is store.ErrNotFound; one with no
// healthy deployment has no services.
func (s *Service) AppScan(ctx context.Context, appID string) (AppScanView, error) {
	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return AppScanView{}, err
	}
	view := AppScanView{App: appID}
	installed, err := s.scannerInstalled(ctx)
	if err != nil || !installed {
		return view, err
	}
	view.Installed = true
	if view.Settings, err = s.imageUpdateSettings(ctx, appID); err != nil {
		return AppScanView{}, err
	}
	dep, err := s.store.LatestHealthyDeployment(ctx, appID)
	if errors.Is(err, store.ErrNotFound) {
		return view, nil
	}
	if err != nil {
		return AppScanView{}, err
	}
	if view.Services, err = s.serviceScans(ctx, appID, dep.Deployment.Digests, siteServices(rec, dep), true); err != nil {
		return AppScanView{}, err
	}
	err = s.attachUpdates(ctx, rec, dep, view.Settings, view.Services)
	return view, err
}

// DeploymentScan reads the scans of the images one deployment of the app ran. A
// deployment of another app is store.ErrNotFound. The servers are given only for
// the live deployment: the others' copies are gone or replaced.
func (s *Service) DeploymentScan(ctx context.Context, appID, deploymentID string) (AppScanView, error) {
	rec, err := s.GetDeployment(ctx, appID, deploymentID)
	if err != nil {
		return AppScanView{}, err
	}
	view := AppScanView{App: appID}
	installed, err := s.scannerInstalled(ctx)
	if err != nil || !installed {
		return view, err
	}
	view.Installed = true
	if view.Settings, err = s.imageUpdateSettings(ctx, appID); err != nil {
		return AppScanView{}, err
	}
	stored, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return AppScanView{}, err
	}
	live, err := s.store.LatestHealthyDeployment(ctx, appID)
	isLive := err == nil && live.Deployment.ID == deploymentID
	if view.Services, err = s.serviceScans(ctx, appID, rec.Deployment.Digests, siteServices(stored, rec), isLive); err != nil {
		return AppScanView{}, err
	}
	if isLive {
		if err := s.attachUpdates(ctx, stored, live, view.Settings, view.Services); err != nil {
			return AppScanView{}, err
		}
	}
	return view, nil
}

// attachUpdates sets each entry's Update, Hint and Rebuild (feature 066) from the
// app's stored candidates and hints, its settings and its live deployment. A
// candidate whose Current isn't what the service runs now is stale (a deploy moved
// it since the check): no Update. A hint found for another tag than the service's
// now, or for a service whose version line is on, is stale too: no Hint.
func (s *Service) attachUpdates(ctx context.Context, rec store.AppRecord, live store.DeploymentRecord, set ImageUpdateSettings, entries []ServiceScan) error {
	cands, err := s.store.ListImageCandidates(ctx, rec.App.ID)
	if err != nil {
		return err
	}
	hints, err := s.store.ListImageHints(ctx, rec.App.ID)
	if err != nil {
		return err
	}
	views, err := s.updateViews(ctx, cands)
	if err != nil {
		return err
	}
	for i := range entries {
		e := &entries[i]
		svc := slices.IndexFunc(rec.App.Services, func(sv app.Service) bool { return sv.Name == e.Service })
		if svc >= 0 {
			e.Rebuild, e.RebuildFrom, e.RebuildBranch = rebuildOf(rec.App.Services[svc], live)
		}
		if v := views[updateKey{rec.App.ID, e.Service}]; v != nil && v.Current == e.Image && e.Rebuild == "" {
			e.Update = v
		}
		if svc < 0 || e.Rebuild != "" || set.Versions[e.Service] != "" {
			continue
		}
		ref, err := registry.Parse(rec.App.Services[svc].Image)
		if err != nil {
			continue
		}
		for _, h := range hints {
			if h.Service == e.Service && h.Tag == ref.Tag && (h.Patch != "" || h.Minor != "") {
				e.Hint = &ImageHintView{Patch: h.Patch, Minor: h.Minor}
			}
		}
	}
	return nil
}

// serviceScans builds the entries for digests (service → image), with findings. sites names the services that
// serve a static site: only their image can be Caravana's own (ownimages.go).
func (s *Service) serviceScans(ctx context.Context, appID string, digests map[string]string, sites map[string]bool, withServers bool) ([]ServiceScan, error) {
	open, err := s.openRunsByImage(ctx)
	if err != nil {
		return nil, err
	}
	var lookup *serverLookup
	if withServers {
		lookup = s.newServerLookup(ctx)
	}
	names := make([]string, 0, len(digests))
	for name := range digests {
		names = append(names, name)
	}
	slices.Sort(names)
	var out []ServiceScan
	for _, name := range names {
		image := digests[name]
		if !scannable(image) {
			continue
		}
		entry := ServiceScan{Service: name, Image: image, Open: open[image]}
		own, isOwn := s.ownPlacedImage(sites[name], image)
		entry.Caravana = own.Name
		if lookup != nil {
			entry.Servers = lookup.of(appID, name)
		}
		if entry.Scan, err = s.imageScanView(ctx, image, isOwn, true); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, nil
}

// imageScanView reads one image's stored scan, nil when it has none. own says the image is Caravana's where the
// caller runs it: each fixable finding then says a Caravana update brings the fix.
func (s *Service) imageScanView(ctx context.Context, image string, own, findings bool) (*ImageScanView, error) {
	scan, err := s.store.GetImageScan(ctx, image)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := &ImageScanView{ImageScan: scan}
	if findings && scan.HasResult() {
		stored, err := s.store.ImageFindings(ctx, image)
		if err != nil {
			return nil, err
		}
		v.Findings = make([]ScanFinding, len(stored))
		for i, f := range stored {
			v.Findings[i] = ScanFinding{StoredFinding: f, Fixable: f.Fixable(), Remediation: f.Remediation()}
			if own && v.Findings[i].Fixable {
				// "Upgrade … and rebuild the image" is the owner's to do; for Caravana's own image it isn't.
				v.Findings[i].Remediation = CaravanaFix
			}
		}
	}
	return v, nil
}

// openRunsByImage maps each image with a queued or running scan to that run.
func (s *Service) openRunsByImage(ctx context.Context) (map[string]*store.ScanRun, error) {
	runs, err := s.store.OpenScanRuns(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]*store.ScanRun{}
	for i := range runs {
		if runs[i].Image != "" {
			out[runs[i].Image] = &runs[i]
		}
	}
	return out, nil
}

// ScanUse is one service that runs an image, and where.
type ScanUse struct {
	App, Service string
	Servers      []string
}

// ImageScanSummary is one image the installation runs: who runs it and the
// counts of its scan, without the findings.
type ImageScanSummary struct {
	Image  string
	UsedBy []ScanUse
	// Scan is the stored scan; nil for an image not scanned yet.
	Scan *store.ImageScan
	// Open is the run queued or running for it.
	Open *store.ScanRun
	// Caravana is what the image is, in the console's words, when it is one of Caravana's own (feature 065) and
	// every live use of it is Caravana's placement; "" for an owner's image, also one an owner shares with a site.
	Caravana string
	// Newer are the services among UsedBy that have a newer image that fixes something (feature 066,
	// plan D7): the update the owner is offered for this image. Servers is not set.
	Newer []ScanUse
}

// ImageScans lists every image an app's live deployment runs, in order of first
// use, with its scan. It is empty while the image scanner isn't installed.
func (s *Service) ImageScans(ctx context.Context) ([]ImageScanSummary, error) {
	installed, err := s.scannerInstalled(ctx)
	if err != nil || !installed {
		return nil, err
	}
	uses, err := s.liveUses(ctx)
	if err != nil {
		return nil, err
	}
	open, err := s.openRunsByImage(ctx)
	if err != nil {
		return nil, err
	}
	apps, err := s.store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	better, err := s.betterCandidates(ctx, apps)
	if err != nil {
		return nil, err
	}
	lookup := s.newServerLookup(ctx)
	var out []ImageScanSummary
	for _, image := range distinctImages(uses) {
		sum := ImageScanSummary{Image: image, Open: open[image]}
		var own nomadjob.OwnImage
		allOwn := true // one use that isn't Caravana's placement makes the image the owner's
		for _, u := range uses {
			if u.Image == image {
				sum.UsedBy = append(sum.UsedBy, ScanUse{App: u.App, Service: u.Service, Servers: lookup.of(u.App, u.Service)})
				if _, ok := better[updateKey{u.App, u.Service}]; ok {
					sum.Newer = append(sum.Newer, ScanUse{App: u.App, Service: u.Service})
				}
				o, ok := u.own(s)
				own, allOwn = o, allOwn && ok
			}
		}
		if allOwn {
			sum.Caravana = own.Name
		}
		if scan, err := s.store.GetImageScan(ctx, image); err == nil {
			sum.Scan = &scan
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		out = append(out, sum)
	}
	return out, nil
}

// ScansOf reads the stored scans of the given images, which the deployments of app appID ran, in one query, for
// the history's one-line counts. It is nil while the image scanner isn't installed, and an image with no scan is
// missing from the map. An image of Caravana's own (feature 065) is missing too: the owner can't act on its
// findings, so a count line never counts them (the designer's ruling R3, as scanItems leaves them out). An image is
// Caravana's here only when the app is a static site and no live use of the image anywhere is an owner's service,
// so an owner's findings are never left out.
func (s *Service) ScansOf(ctx context.Context, appID string, images []string) (map[string]store.ImageScan, error) {
	installed, err := s.scannerInstalled(ctx)
	if err != nil || !installed || len(images) == 0 {
		return nil, err
	}
	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	var ownersUses map[string]bool // images some live service of an owner runs
	if rec.App.HasSite() {
		uses, err := s.liveUses(ctx)
		if err != nil {
			return nil, err
		}
		ownersUses = map[string]bool{}
		for _, u := range uses {
			if !u.Site {
				ownersUses[u.Image] = true
			}
		}
	}
	all, err := s.store.ListImageScans(ctx)
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(images))
	for _, image := range images {
		want[image] = true
	}
	out := map[string]store.ImageScan{}
	for _, scan := range all {
		if !want[scan.Image] {
			continue
		}
		if _, own := s.ownPlacedImage(rec.App.HasSite(), scan.Image); own && !ownersUses[scan.Image] {
			continue
		}
		out[scan.Image] = scan
	}
	return out, nil
}

// ScanRuns lists the newest scan runs, newest first, at most n (the newest 50
// when n isn't positive).
func (s *Service) ScanRuns(ctx context.Context, n int) ([]store.ScanRun, error) {
	if n <= 0 {
		n = 50
	}
	return s.store.ListScanRuns(ctx, n)
}

// serverLookup answers which servers run a service, reading Nomad's copies and
// the server directory once, on the first question. A Nomad that can't be read
// gives no server, never an error: the page shows the scan without them.
type serverLookup struct {
	s      *Service
	ctx    context.Context
	loaded bool
	byJob  map[string][]deploy.Copy
	dir    serverDirectory
}

func (s *Service) newServerLookup(ctx context.Context) *serverLookup {
	return &serverLookup{s: s, ctx: ctx}
}

// of returns the names of the servers with a copy of the service that hasn't
// ended, sorted.
func (l *serverLookup) of(appID, service string) []string {
	if !l.loaded {
		l.loaded = true
		copies, err := l.s.deployer.AllCopies(l.ctx)
		if err != nil {
			l.s.log.Warn("scans: read the copies for the servers of each image", "error", err)
			return nil
		}
		l.byJob = copies
		if dir, err := l.s.directory(l.ctx); err == nil {
			l.dir = dir
		}
	}
	var names []string
	for _, c := range l.byJob[appID] {
		if c.Service != service || c.Terminal || c.Node == "" {
			continue
		}
		name := c.Node
		for _, n := range l.dir.nodes {
			if n.NodeName == c.Node && n.Name != "" {
				name = n.Name
			}
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
