package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/s3/s3test"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// whoamiIsCaravanas makes the image the fake registry gives whoami one of Caravana's own static images, as the Caddy
// of a static site is: the findings tests need an app running such an image, and Caravana's list names only the
// pins. It is Caravana's only under a service that has a Site (siteWhoami); under a plain whoami it is the owner's.
func whoamiIsCaravanas(e *env) {
	e.svc.ownImage = func(ref string) (nomadjob.OwnImage, bool) {
		if strings.HasPrefix(ref, "traefik/whoami@") {
			return nomadjob.OwnImage{Role: nomadjob.OwnRoleStatic, Name: "Caddy for static sites"}, true
		}
		return nomadjob.OwnImageOf(ref)
	}
}

// siteWhoami is whoami made a static site's service: the one placement of Caravana's static image. The app is
// stored and redeployed, since a first deploy of a definition would look for its archive in the bucket.
func siteWhoami(t *testing.T, e *env, id string) store.DeploymentRecord {
	t.Helper()
	ctx := context.Background()
	srv := s3test.New()
	t.Cleanup(srv.Close)
	secret := srv.SecretAccessKey
	if _, err := e.svc.SaveBackupDestination(ctx, "main", DestinationInput{Endpoint: srv.URL, Region: srv.Region,
		Bucket: srv.Bucket, Prefix: "caravana", AccessKeyID: srv.AccessKeyID, SecretAccessKey: &secret}); err != nil {
		t.Fatalf("SaveBackupDestination: %v", err)
	}
	a := whoami()
	a.ID = id
	a.Services[0].Domains = nil // whoami has the one domain
	a.Services[0].Site = &app.Site{Archive: strings.Repeat("a", 64), Size: 1, Files: 1, Destination: "main"}
	if _, err := e.store.InsertApp(ctx, a, nil); err != nil {
		t.Fatalf("InsertApp: %v", err)
	}
	rec, err := e.svc.Redeploy(ctx, id, app.TriggerManual)
	if err != nil {
		t.Fatalf("Redeploy %s: %v", id, err)
	}
	rec = waitFinal(t, e.store, rec.Deployment.ID)
	if rec.Status != store.StatusHealthy {
		t.Fatalf("deployment of %s ended %s: %s", id, rec.Status, rec.Error)
	}
	return rec
}

func caravanaImageItems(t *testing.T, e *env, ctx context.Context) []AttentionItem {
	t.Helper()
	att, err := e.svc.Attention(ctx)
	if err != nil {
		t.Fatalf("Attention: %v", err)
	}
	var out []AttentionItem
	for _, it := range att.Items {
		if it.Kind == AttentionCaravanaImageVulnerable {
			out = append(out, it)
		}
	}
	return out
}

// B1: the gate never refuses one of Caravana's own images: the deploy goes on with a warning.
func TestGateWarnsAboutACaravanaImageInsteadOfRefusing(t *testing.T) {
	e, _ := newScanEnv(t)
	playScans(t, e.nomad, everyScanOK(resultText(busyboxLine, zlibLine, opensslLine)))
	installScanner(t, e)
	gateOn(t, e)
	whoamiIsCaravanas(e)

	rec := siteWhoami(t, e, "whoami") // fails the test unless the deploy ended healthy
	want := "web's image is Caravana's own (Caddy for static sites) and has a fixable critical vulnerability. A Caravana update brings the fix."
	var got []app.Warning
	for _, w := range rec.Warnings {
		if w.Field == "services[0].image" {
			got = append(got, w)
		}
	}
	if len(got) != 1 || got[0].Message != want {
		t.Errorf("warnings = %+v, want one on services[0].image saying %q", rec.Warnings, want)
	}
}

// An owner's app that runs Caravana's own static image is the owner's: it is gated, since Caravana put the image
// under a static site's service and nowhere else.
func TestGateRefusesCaravanasImageUnderAnOwnersService(t *testing.T) {
	e, _ := newScanEnv(t)
	playScans(t, e.nomad, everyScanOK(resultText(zlibLine)))
	installScanner(t, e)
	gateOn(t, e)
	whoamiIsCaravanas(e)
	var refused *ImageVulnerableError
	_, err := e.svc.Deploy(context.Background(), whoami(), app.TriggerManual) // no Site: the owner's service
	if !errors.Is(err, ErrImageVulnerable) || !errors.As(err, &refused) || refused.Field != "services[0].image" {
		t.Fatalf("Deploy = %v, want ErrImageVulnerable at services[0].image", err)
	}
}

// An owner's image with the same finding is still refused.
func TestGateStillRefusesTheOwnersImage(t *testing.T) {
	e, _ := newScanEnv(t)
	playScans(t, e.nomad, everyScanOK(resultText(zlibLine)))
	installScanner(t, e)
	gateOn(t, e)
	whoamiIsCaravanas(e)
	a := whoami()
	a.Services[0].Image = "acme/web:1" // not Caravana's
	if _, err := e.svc.Deploy(context.Background(), a, app.TriggerManual); !errors.Is(err, ErrImageVulnerable) {
		t.Fatalf("Deploy of the owner's image = %v, want ErrImageVulnerable", err)
	}
}

// B2 and B3: an app is never raised for a finding in a Caravana image; one item per image is, for the installation.
func TestFindingsInACaravanaImageAreOneItemForTheInstallation(t *testing.T) {
	e, _ := newScanEnv(t)
	ctx := context.Background()
	second := matchLine("CVE-2023-1111", "Critical", "fixed", "2.0", "openssl", "1.0")
	text := resultText(zlibLine, second, busyboxLine, opensslLine)
	playScans(t, e.nomad, everyScanOK(text))
	installScanner(t, e)
	whoamiIsCaravanas(e)
	rec := siteWhoami(t, e, "whoami")
	image := rec.Deployment.Digests["web"]
	siteWhoami(t, e, "second")
	waitRun(t, e, image, 1)

	// (The store lists the worst first, then by package: the two criticals tie and openssl comes before zlib.)
	// image_vulnerable leaves the image out, for the list and for one app's own read.
	if items := vulnerableItems(t, e); len(items) != 0 {
		t.Errorf("image_vulnerable items = %+v, want none for Caravana's image", items)
	}
	items, installed, err := e.svc.AppScanItems(ctx, "whoami")
	if err != nil || !installed || len(items) != 0 {
		t.Errorf("AppScanItems = %+v, %v, %v; want no items", items, installed, err)
	}

	got := caravanaImageItems(t, e, ctx)
	if len(got) != 1 {
		t.Fatalf("caravana_image_vulnerable items = %+v, want one", got)
	}
	it := got[0]
	if it.AppID != "" || it.Service != "" || it.Level != metrics.DiskWarning || it.Image != image || it.ImageName != "Caddy for static sites" ||
		it.UsedBy != 2 || it.Fixable != 2 || it.Package != "openssl" || it.PackageVersion != "1.0" || it.Severity != "critical" ||
		it.Advisory != "CVE-2023-1111" || len(it.FixedIn) != 1 || it.FixedIn[0] != "2.0" || it.When.IsZero() {
		t.Errorf("item = %+v", it)
	}
	if key := problemKey(it); key != "caravana_image_vulnerable|||"+image {
		t.Errorf("key = %q", key)
	}
	short := nomadjob.ShortImage(image)
	wantText := "Caravana's own image " + short + " (Caddy for static sites), used by 2 apps, has 2 fixable packages, the worst openssl 1.0 " +
		"(CVE-2023-1111, critical). It clears when a Caravana update pins a fixed image."
	if it.Detail != wantText {
		t.Errorf("detail = %q, want %q", it.Detail, wantText)
	}
	parts := ProblemParts(it, func(s string) string { return s })
	if plainText(parts) != wantText {
		t.Errorf("ProblemParts = %q", plainText(parts))
	}
	monos := ""
	for _, p := range parts {
		if p.Mono {
			monos += "[" + p.Text + "]"
		}
	}
	if want := "[" + short + "][openssl][1.0][CVE-2023-1111]"; monos != want {
		t.Errorf("mono parts = %s, want %s", monos, want)
	}

	// The notification is the same item.
	ev := problemEvent(it, "https://c.example.com", time.Now())
	if ev.Kind != "caravana_image_vulnerable" || ev.Text != wantText || ev.ImageName != "Caddy for static sites" || ev.Image != image ||
		ev.Package != "openssl" || ev.AppID != "" || ev.URL != "https://c.example.com/ops/updates" || ev.Detail != "" ||
		ev.Title != "Caravana's own image "+short+" has CVE-2023-1111 (critical)" {
		t.Errorf("event = %+v", ev)
	}

	// One item per image: the installation's, so a member never sees it.
	member := WithPrincipal(ctx, Principal{PersonID: "m", Email: "m@example.com", OrgRole: OrgMember})
	if got := caravanaImageItems(t, e, member); len(got) != 0 {
		t.Errorf("a member sees %+v, want none", got)
	}
	// A problem of the kind is judged only while the scanner is installed.
	if !notJudged(AttentionCaravanaImageVulnerable, judged{Scans: false}) || notJudged(AttentionCaravanaImageVulnerable, allJudged) {
		t.Error("caravana_image_vulnerable isn't judged with the scanner off")
	}

	// The scan views say whose image it is, and each fixable finding's remedy is Caravana's.
	view, err := e.svc.AppScan(ctx, "whoami")
	if err != nil || len(view.Services) != 1 {
		t.Fatalf("AppScan = %+v, %v", view, err)
	}
	sv := view.Services[0]
	if sv.Caravana != "Caddy for static sites" {
		t.Errorf("ServiceScan.Caravana = %q", sv.Caravana)
	}
	for _, f := range sv.Scan.Findings {
		switch {
		case f.Fixable && f.Remediation != CaravanaFix:
			t.Errorf("fixable %s's remediation = %q, want Caravana's", f.Package, f.Remediation)
		case !f.Fixable && f.Remediation == CaravanaFix:
			t.Errorf("unfixable %s says a Caravana update brings the fix", f.Package)
		}
	}
	sums, err := e.svc.ImageScans(ctx)
	if err != nil || len(sums) != 1 || sums[0].Caravana != "Caddy for static sites" || len(sums[0].UsedBy) != 2 {
		t.Errorf("ImageScans = %+v, %v", sums, err)
	}
}

// With no Caravana image anywhere, nothing of the new kind exists and the owner's apps keep their items.
func TestAnOwnersImageHasNoCaravanaItem(t *testing.T) {
	e, _ := newScanEnv(t)
	playScans(t, e.nomad, everyScanOK(resultText(zlibLine)))
	installScanner(t, e)
	rec := deployApp(t, e, whoami())
	waitRun(t, e, rec.Deployment.Digests["web"], 1)
	offerFixingUpdate(t, e, "whoami", "web", rec.Deployment.Digests["web"])
	if got := caravanaImageItems(t, e, context.Background()); len(got) != 0 {
		t.Errorf("caravana_image_vulnerable items = %+v, want none", got)
	}
	if items := vulnerableItems(t, e); len(items) != 1 {
		t.Errorf("image_vulnerable items = %+v, want the app's", items)
	}
	view, err := e.svc.AppScan(context.Background(), "whoami")
	if err != nil || view.Services[0].Caravana != "" {
		t.Errorf("AppScan = %+v, %v; want no Caravana name", view, err)
	}
	for _, f := range view.Services[0].Scan.Findings {
		if f.Remediation == CaravanaFix {
			t.Errorf("an owner's image says %q", f.Remediation)
		}
	}
}

// An owner's app that runs the digest of Caravana's static image has the owner's findings: an image_vulnerable
// item, no caravana_image_vulnerable one, and the scanner's own remediation.
func TestCaravanasImageUnderAnOwnersServiceIsTheOwners(t *testing.T) {
	e, _ := newScanEnv(t)
	// Since 066 an image_vulnerable item opens for a newer image or a known-exploited finding: the finding is KEV,
	// so the owner's item exists whatever the candidates.
	playScans(t, e.nomad, everyScanOK(resultText(kevLine("CVE-2022-37434", "Critical", "1.2.12-r2", "zlib", "1.2.11-r3"), opensslLine)))
	installScanner(t, e)
	whoamiIsCaravanas(e)
	rec := deployApp(t, e, whoami())
	image := rec.Deployment.Digests["web"]
	waitRun(t, e, image, 1)
	ctx := context.Background()

	if got := caravanaImageItems(t, e, ctx); len(got) != 0 {
		t.Errorf("caravana_image_vulnerable items = %+v, want none: the app is the owner's", got)
	}
	if items := vulnerableItems(t, e); len(items) == 0 {
		t.Error("no image_vulnerable item, want the owner's")
	}
	view, err := e.svc.AppScan(ctx, "whoami")
	if err != nil || len(view.Services) != 1 || view.Services[0].Caravana != "" {
		t.Fatalf("AppScan = %+v, %v; want no Caravana name", view, err)
	}
	for _, f := range view.Services[0].Scan.Findings {
		if f.Remediation == CaravanaFix {
			t.Errorf("%s says %q for the owner's image", f.Package, f.Remediation)
		}
	}
	sums, err := e.svc.ImageScans(ctx)
	if err != nil || len(sums) != 1 || sums[0].Caravana != "" {
		t.Errorf("ImageScans = %+v, %v; want the owner's", sums, err)
	}
	scans, err := e.svc.ScansOf(ctx, "whoami", []string{image})
	if err != nil || len(scans) != 1 {
		t.Errorf("ScansOf = %+v, %v; want the owner's scan counted", scans, err)
	}
}

// One owner's use makes the image the owner's in the per-image views, so an owner's findings are never hidden;
// the site's own service still reads it as Caravana's.
func TestAnImageUsedByASiteAndAnOwnersAppIsTheOwners(t *testing.T) {
	e, _ := newScanEnv(t)
	// Since 066 an image_vulnerable item opens for a newer image or a known-exploited finding: the finding is KEV,
	// so the owner's item exists whatever the candidates.
	playScans(t, e.nomad, everyScanOK(resultText(kevLine("CVE-2022-37434", "Critical", "1.2.12-r2", "zlib", "1.2.11-r3"), opensslLine)))
	installScanner(t, e)
	whoamiIsCaravanas(e)
	rec := siteWhoami(t, e, "site")
	image := rec.Deployment.Digests["web"]
	other := whoami()
	other.ID = "owners"
	other.Services[0].Domains = nil
	deployApp(t, e, other)
	waitRun(t, e, image, 1)
	ctx := context.Background()

	sums, err := e.svc.ImageScans(ctx)
	if err != nil || len(sums) != 1 || len(sums[0].UsedBy) != 2 || sums[0].Caravana != "" {
		t.Fatalf("ImageScans = %+v, %v; want one image used by two, the owner's", sums, err)
	}
	for _, id := range []string{"site", "owners"} {
		scans, err := e.svc.ScansOf(ctx, id, []string{image})
		if err != nil || len(scans) != 1 {
			t.Errorf("ScansOf(%s) = %+v, %v; want the scan counted", id, scans, err)
		}
	}
	view, err := e.svc.AppScan(ctx, "site")
	if err != nil || len(view.Services) != 1 || view.Services[0].Caravana != "Caddy for static sites" {
		t.Errorf("the site's own AppScan = %+v, %v; want Caravana's image", view, err)
	}
	if items := vulnerableItems(t, e); len(items) == 0 {
		t.Error("no image_vulnerable item for the owner's app")
	}
}

// The site alone is Caravana's everywhere: the history's counts leave its image out.
func TestScansOfLeavesASitesImageOut(t *testing.T) {
	e, _ := newScanEnv(t)
	playScans(t, e.nomad, everyScanOK(resultText(zlibLine)))
	installScanner(t, e)
	whoamiIsCaravanas(e)
	rec := siteWhoami(t, e, "site")
	image := rec.Deployment.Digests["web"]
	waitRun(t, e, image, 1)
	scans, err := e.svc.ScansOf(context.Background(), "site", []string{image})
	if err != nil || len(scans) != 0 {
		t.Errorf("ScansOf = %+v, %v; want nothing: the image is Caravana's under a site", scans, err)
	}
}
