package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/vulns"
)

// image_vulnerable (feature 044, D11): a service's live image has an advisory at
// or above the owner's notify level (critical, or high) that has a known fix.
// One item per app, service and package, so a package with three advisories is
// one problem, named by its worst. Derived on every read from the stored
// findings, so it goes by itself when a deploy brings a fixed image, and it
// exists only while the image scanner is installed. A stopped app is not
// judged. A failed item is one with a critical advisory, else a warning.
//
// The key is image_vulnerable|<app>|<service>|<package>.
//
// A finding in one of Caravana's own images (feature 065) is not the app's: the owner can't change the image.
// Such uses are left out of image_vulnerable, so the app's tag, its line in the Security group and its Security
// tab's mark go with it, and one caravana_image_vulnerable item per image tells the admins instead. Its key is
// caravana_image_vulnerable|||<image>.

// The needs-you list holds an item only when it can be acted on (feature 066, plan D11, Actionable): its
// service has an update that fixes something (a candidate that is Better) or one of the package's findings at
// or above the notify level is known exploited. An app's findings tag counts more (task w9vf): every package
// with a fixable critical or high finding, whatever the notify level, which decides only what is raised.
//
// scanItems returns the needs-you items (items: at the notify level, actionable), the tag's items (all: one per
// package with a fixable critical or high finding, Raised when the package is in items too), and the
// caravana_image_vulnerable items for the images of Caravana's own that the apps run, at the notify level. off
// is true while the image scanner isn't installed: no kind is judged then, so the notifier sends no "resolved"
// for them (judged.Scans).
func (s *Service) scanItems(ctx context.Context, apps []store.AppRecord) (items, all, caravana []AttentionItem, off bool, err error) {
	installed, err := s.scannerInstalled(ctx)
	if err != nil || !installed {
		return nil, nil, nil, true, err
	}
	set, err := s.store.GetScanSettings(ctx)
	if err != nil {
		return nil, nil, nil, false, err
	}
	min := vulns.Critical
	if set.NotifyLevel == "high" {
		min = vulns.High
	}
	uses, err := s.liveUsesIn(ctx, apps)
	if err != nil {
		return nil, nil, nil, false, err
	}
	var running []scanUse
	for _, u := range uses {
		if !u.Stopped {
			running = append(running, u)
		}
	}
	images := distinctImages(running)
	// Read down to high whatever the notify level: an app's findings tag always counts critical and high (task
	// w9vf); the notify level decides only what is raised.
	found, err := s.store.FixableFindings(ctx, images, vulns.High)
	if err != nil || len(found) == 0 {
		return nil, nil, nil, false, err
	}
	scans, err := s.store.ListImageScans(ctx)
	if err != nil {
		return nil, nil, nil, false, err
	}
	// An update that fixes something is what the owner can act on (feature 066, D11).
	better, err := s.betterCandidates(ctx, apps)
	if err != nil {
		return nil, nil, nil, false, err
	}
	scannedAt := map[string]store.ImageScan{}
	for _, sc := range scans {
		scannedAt[sc.Image] = sc
	}
	places := map[string]store.AppRecord{}
	for _, rec := range apps {
		places[rec.App.ID] = rec
	}

	usedBy := map[string][]string{} // a Caravana image → the apps that run it
	ownName := map[string]string{}  // a Caravana image → its name
	for _, u := range running {
		if o, own := u.own(s); own {
			ownName[u.Image] = o.Name
			if !slices.Contains(usedBy[u.Image], u.App) {
				usedBy[u.Image] = append(usedBy[u.Image], u.App)
			}
			continue
		}
		// found is in the order of the store: the worst first, then by package.
		var order []string
		byPackage := map[string][]store.StoredFinding{}
		for _, f := range found[u.Image] {
			if _, ok := byPackage[f.Package]; !ok {
				order = append(order, f.Package)
			}
			byPackage[f.Package] = append(byPackage[f.Package], f)
		}
		update, hasUpdate := better[updateKey{u.App, u.Service}]
		// item is the package's item made from group (its findings, the worst first).
		item := func(pkg string, group []store.StoredFinding) AttentionItem {
			worst := group[0]
			it := AttentionItem{Kind: AttentionImageVulnerable, AppID: u.App, Service: u.Service,
				Package: pkg, PackageVersion: worst.Version, FixedIn: worst.FixedIn, Advisory: advisoryOf(worst.Finding),
				Severity: worst.Severity.String(), Image: u.Image, MoreAdvisories: len(group) - 1,
				Level: metrics.DiskWarning, When: scannedAt[u.Image].ScannedAt}
			for _, f := range group {
				it.KEV = it.KEV || f.KEV
			}
			if worst.Severity == vulns.Critical {
				it.Level = metrics.DiskFailed
			}
			if rec, ok := places[u.App]; ok {
				it.Project, it.Environment, it.AppName = rec.Place.Project, rec.Place.Environment, rec.Place.Name
			}
			if hasUpdate {
				it.UpdateRef, it.UpdateKind = update.Ref, update.Kind
				it.UpdateFixesCritical, it.UpdateFixesHigh = update.Verdict.Fixes.Critical, update.Verdict.Fixes.High
			}
			it.Detail = plainText(imageVulnerableParts(it, placeParts(func(s string) string { return s }, it, slashed(it.Service))))
			return it
		}
		for _, pkg := range order {
			group := byPackage[pkg]
			// The needs-you item is made from the findings at or above the notify level only, so its advisory
			// count and known-exploited flag are the level's; the tag's item from every critical and high one.
			it := item(pkg, group)
			if level := atLeast(group, min); len(level) > 0 {
				if raised := item(pkg, level); raised.Actionable() {
					it.Raised = true
					items = append(items, raised)
				}
			}
			all = append(all, it)
		}
	}
	for _, image := range images { // in the order of first use
		users, ok := usedBy[image]
		list := atLeast(found[image], min)
		if !ok || len(list) == 0 {
			continue
		}
		name := ownName[image]
		worst := list[0]
		packages := map[string]bool{}
		for _, f := range list {
			packages[f.Package] = true
		}
		it := AttentionItem{Kind: AttentionCaravanaImageVulnerable, Level: metrics.DiskWarning,
			Image: image, ImageName: name, Fixable: len(packages), UsedBy: len(users),
			Package: worst.Package, PackageVersion: worst.Version, FixedIn: worst.FixedIn,
			Advisory: advisoryOf(worst.Finding), Severity: worst.Severity.String(),
			When: scannedAt[image].ScannedAt}
		it.Detail = plainText(caravanaImageParts(it))
		caravana = append(caravana, it)
	}
	return items, all, caravana, false, nil
}

// atLeast is the findings of fs at or above min, in their order.
func atLeast(fs []store.StoredFinding, min vulns.Severity) []store.StoredFinding {
	var out []store.StoredFinding
	for _, f := range fs {
		if f.Severity >= min {
			out = append(out, f)
		}
	}
	return out
}

// AppScanItems is one app's image_vulnerable items, the same ones Attention
// keeps in Findings for it (every critical and high package, Raised when it is on
// the needs-you list), and whether the image scanner is installed (the items exist
// only then). It reads the app's record and its stored findings, never Nomad, so a
// page header can ask it on every render. An unknown app is store.ErrNotFound.
func (s *Service) AppScanItems(ctx context.Context, appID string) (items []AttentionItem, installed bool, err error) {
	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return nil, false, err
	}
	_, items, _, off, err := s.scanItems(ctx, []store.AppRecord{rec}) // an app's own: Caravana's images are the installation's
	if err != nil {
		return nil, false, fmt.Errorf("scan items of app %q: %w", appID, err)
	}
	return items, !off, nil
}

// Actionable says an image_vulnerable item is something the owner can act on: an update fixes its package, or
// one of its findings is known exploited (feature 066, D11). Only these are on the needs-you list.
func (it AttentionItem) Actionable() bool { return it.UpdateKind != "" || it.KEV }

// advisoryOf is the ID the owner searches for: the CVE when the finding has one.
func advisoryOf(f vulns.Finding) string {
	if f.CVE != "" {
		return f.CVE
	}
	return f.Advisory
}

// imageVulnerableParts is the item's one wording. where is the service's place.
func imageVulnerableParts(it AttentionItem, where []TextPart) []TextPart {
	out := parts(mono(it.Package), " ", mono(it.PackageVersion), " in ", where, " has ", mono(it.Advisory),
		" ("+it.Severity+"), fixed in ", mono(strings.Join(it.FixedIn, " or ")))
	if it.MoreAdvisories > 0 {
		word := "advisories"
		if it.MoreAdvisories == 1 {
			word = "advisory"
		}
		out = append(out, txt(fmt.Sprintf(" and %d more %s", it.MoreAdvisories, word)))
	}
	out = append(out, txt("."))
	if it.KEV {
		out = append(out, txt(" Known exploited."))
	}
	return out
}
