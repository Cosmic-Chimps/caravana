package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// vulnerableItems are the image_vulnerable items of the needs-you list.
func vulnerableItems(t *testing.T, e *env) []AttentionItem {
	t.Helper()
	att, err := e.svc.Attention(context.Background())
	if err != nil {
		t.Fatalf("Attention: %v", err)
	}
	var out []AttentionItem
	for _, it := range att.Items {
		if it.Kind == AttentionImageVulnerable {
			out = append(out, it)
		}
	}
	return out
}

// scannedWhoami installs the scanner, makes every scan return the text in text and deploys whoami,
// and waits for its first scan. It returns the image.
func scannedWhoami(t *testing.T, e *env, text *atomic.Value) string {
	t.Helper()
	playScans(t, e.nomad, func(p playedScan) scanPlay {
		if p.Source == "database" {
			return scanPlay{}
		}
		return scanPlay{Text: text.Load().(string)}
	})
	installScanner(t, e)
	rec := deployApp(t, e, whoami())
	image := rec.Deployment.Digests["web"]
	waitRun(t, e, image, 1)
	return image
}

// offerFixingUpdate gives appID's service a newer image that is Better than the one it runs (feature 066,
// D11): its candidate row with a stored, clean scan, so the service's fixable findings are listed as items
// ("an update fixes them"). It is the setup of the tests that predate the rule that an item is listed only
// when it can be acted on; they test what an item says, not whether an update exists.
func offerFixingUpdate(t *testing.T, e *env, appID, service, current string) string {
	t.Helper()
	return offerUpdate(t, e, appID, service, current)
}

// offerUpdate is offerFixingUpdate for a candidate whose stored scan has the given lines: none fixes everything,
// the live image's own lines fix nothing.
func offerUpdate(t *testing.T, e *env, appID, service, current string, lines ...string) string {
	t.Helper()
	ctx := context.Background()
	cand := "traefik/whoami@sha256:" + strings.Repeat("9", 64)
	if err := e.store.UpsertImageCandidate(ctx, store.ImageCandidate{AppID: appID, Service: service, Kind: store.ImageKindTag,
		Current: current, Ref: "traefik/whoami:latest", Image: cand}); err != nil {
		t.Fatalf("UpsertImageCandidate: %v", err)
	}
	if err := e.store.SaveScanResult(ctx, cand, scanResultOf(lines...), true, time.Now().UTC()); err != nil {
		t.Fatalf("SaveScanResult: %v", err)
	}
	return cand
}

func kevLine(advisory, severity, fixed, pkg, version string) string {
	l := strings.Split(matchLine(advisory, severity, "fixed", fixed, pkg, version), "\t")
	l[len(l)-1] = "kev"
	return strings.Join(l, "\t")
}

func TestImageVulnerableOpensOneItemPerPackage(t *testing.T) {
	e, _ := newScanEnv(t)
	var text atomic.Value
	zlib2 := matchLine("CVE-2022-37435", "Critical", "fixed", "1.2.12-r3", "zlib", "1.2.11-r3")
	curl := matchLine("CVE-2023-0001", "High", "fixed", "8.1", "curl", "8.0")
	unfixed := matchLine("CVE-2024-5535", "Critical", "not-fixed", "", "libssl", "1.1")
	text.Store(resultText(zlibLine, zlib2, curl, unfixed, busyboxLine, opensslLine))
	image := scannedWhoami(t, e, &text)
	offerFixingUpdate(t, e, "whoami", "web", image)

	items := vulnerableItems(t, e)
	if len(items) != 1 {
		t.Fatalf("items at the critical level = %+v, want only zlib", items)
	}
	it := items[0]
	if it.Package != "zlib" || it.PackageVersion != "1.2.11-r3" || it.Severity != "critical" || it.Advisory != "CVE-2022-37434" ||
		len(it.FixedIn) != 1 || it.FixedIn[0] != "1.2.12-r2" || it.MoreAdvisories != 1 || it.Image != image ||
		it.AppID != "whoami" || it.Service != "web" || it.Level != metrics.DiskFailed || it.KEV || it.When.IsZero() {
		t.Errorf("item = %+v", it)
	}
	if key := problemKey(it); key != "image_vulnerable|whoami|web|zlib" {
		t.Errorf("key = %q", key)
	}
	if want := "zlib 1.2.11-r3 in whoami/web has CVE-2022-37434 (critical), fixed in 1.2.12-r2 and 1 more advisory."; it.Detail != want {
		t.Errorf("detail = %q, want %q", it.Detail, want)
	}
	// The same words in the feed and the notification.
	if got := plainText(ProblemParts(it, func(s string) string { return s })); got != it.Detail {
		t.Errorf("ProblemParts = %q", got)
	}
	if ev := problemEvent(it, "https://c.example.com", time.Now()); ev.Text != it.Detail || ev.Package != "zlib" || ev.PackageVersion != "1.2.11-r3" ||
		ev.Advisory != "CVE-2022-37434" || ev.Severity != "critical" || ev.Image != image || len(ev.FixedIn) != 1 ||
		ev.Title != "whoami/web: zlib has CVE-2022-37434 (critical)" || ev.Kind != "image_vulnerable" ||
		ev.URL != "https://c.example.com/apps/whoami/security" || ev.Detail != "" {
		t.Errorf("event = %+v", ev)
	}

	// At the high level the highs with a fix count too: curl is a warning of its own,
	// and zlib's group is the same item (key and level), now with one more advisory.
	if _, err := e.svc.SetScanSettings(context.Background(), ScanSettings{NotifyLevel: "high", DailyHour: 4}); err != nil {
		t.Fatal(err)
	}
	items = vulnerableItems(t, e)
	byPkg := map[string]AttentionItem{}
	for _, it := range items {
		byPkg[it.Package] = it
	}
	if len(items) != 2 || byPkg["curl"].Level != metrics.DiskWarning || byPkg["curl"].Severity != "high" || byPkg["curl"].MoreAdvisories != 0 ||
		byPkg["zlib"].Level != metrics.DiskFailed || byPkg["zlib"].MoreAdvisories != 1 {
		t.Errorf("items at the high level = %+v", items)
	}
	if want := "curl 8.0 in whoami/web has CVE-2023-0001 (high), fixed in 8.1."; byPkg["curl"].Detail != want {
		t.Errorf("curl detail = %q, want %q", byPkg["curl"].Detail, want)
	}
}

func TestImageVulnerableSaysKnownExploited(t *testing.T) {
	e, _ := newScanEnv(t)
	var text atomic.Value
	text.Store(resultText(kevLine("CVE-2021-44228", "Critical", "2.15.0", "log4j-core", "2.14.1")))
	scannedWhoami(t, e, &text)
	items := vulnerableItems(t, e)
	if len(items) != 1 || !items[0].KEV {
		t.Fatalf("items = %+v", items)
	}
	if want := "log4j-core 2.14.1 in whoami/web has CVE-2021-44228 (critical), fixed in 2.15.0. Known exploited."; items[0].Detail != want {
		t.Errorf("detail = %q, want %q", items[0].Detail, want)
	}
	parts := ProblemParts(items[0], func(s string) string { return s })
	monos := ""
	for _, p := range parts {
		if p.Mono {
			monos += "[" + p.Text + "]"
		}
	}
	if monos != "[log4j-core][2.14.1][whoami/web][CVE-2021-44228][2.15.0]" {
		t.Errorf("mono parts = %s", monos)
	}
}

func TestUnfixableFindingsOpenNothing(t *testing.T) {
	e, _ := newScanEnv(t)
	var text atomic.Value
	text.Store(resultText(matchLine("CVE-2024-5535", "Critical", "not-fixed", "", "libssl", "1.1"),
		matchLine("CVE-2024-5536", "Critical", "wont-fix", "", "libcrypto", "1.1"), busyboxLine))
	scannedWhoami(t, e, &text)
	if items := vulnerableItems(t, e); len(items) != 0 {
		t.Errorf("items = %+v, want none: nothing has a fix", items)
	}
}

func TestAFixedImageRemovesTheItem(t *testing.T) {
	e, _ := newScanEnv(t)
	ctx := context.Background()
	var text atomic.Value
	text.Store(resultText(zlibLine))
	image := scannedWhoami(t, e, &text)
	offerFixingUpdate(t, e, "whoami", "web", image)
	if len(vulnerableItems(t, e)) != 1 {
		t.Fatal("no item before the fix")
	}
	// A redeploy with a fixed image: its scan finds nothing at that level.
	text.Store(resultText(opensslLine))
	if _, err := e.svc.RequestScan(ctx, "whoami"); err != nil {
		t.Fatal(err)
	}
	waitRun(t, e, image, 2)
	if items := vulnerableItems(t, e); len(items) != 0 {
		t.Errorf("items after the fix = %+v", items)
	}
}

func TestAStoppedAppIsNotJudgedAndNotInstalledMeansNoItems(t *testing.T) {
	e, _ := newScanEnv(t)
	ctx := context.Background()
	var text atomic.Value
	text.Store(resultText(zlibLine))
	image := scannedWhoami(t, e, &text)
	offerFixingUpdate(t, e, "whoami", "web", image)
	if len(vulnerableItems(t, e)) != 1 {
		t.Fatal("no item")
	}
	if _, err := e.svc.StopApp(ctx, "whoami", app.TriggerManual); err != nil {
		t.Fatal(err)
	}
	if items := vulnerableItems(t, e); len(items) != 0 {
		t.Errorf("items of a stopped app = %+v", items)
	}
	if att, _ := e.svc.Attention(ctx); att.ScansOff {
		t.Error("ScansOff while installed")
	}
	if _, err := e.svc.StartApp(ctx, "whoami", app.TriggerManual); err != nil {
		t.Fatal(err)
	}
	if len(vulnerableItems(t, e)) != 1 {
		t.Fatal("the item didn't come back with the app")
	}

	// Findings stored by an installation that has no scanner (a leftover) judge nothing.
	if _, err := e.svc.RemoveImageScanner(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the removal", func() bool {
		_, err := e.store.GetAddon(ctx, store.AddonImageScanner)
		return err != nil
	})
	att, _ := e.svc.Attention(ctx)
	if !att.ScansOff || len(vulnerableItems(t, e)) != 0 {
		t.Errorf("after the removal: ScansOff = %v, items = %+v", att.ScansOff, vulnerableItems(t, e))
	}
}

func TestRemovingTheScannerSendsNoResolved(t *testing.T) {
	e, _ := newScanEnv(t)
	ctx := context.Background()
	var text atomic.Value
	text.Store(resultText(zlibLine))
	image := scannedWhoami(t, e, &text)
	offerFixingUpdate(t, e, "whoami", "web", image)
	e.svc.resolveAfter = time.Nanosecond

	if err := e.svc.checkProblems(ctx); err != nil {
		t.Fatal(err)
	}
	sent, _ := e.store.ListSentProblems(ctx)
	if len(sent) != 1 || sent[0].Kind != "image_vulnerable" || sent[0].Key != "image_vulnerable|whoami|web|zlib" {
		t.Fatalf("sent problems = %+v", sent)
	}
	if _, err := e.svc.RemoveImageScanner(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the removal", func() bool {
		_, err := e.store.GetAddon(ctx, store.AddonImageScanner)
		return err != nil
	})
	if sent, _ := e.store.ListSentProblems(ctx); len(sent) != 0 {
		t.Errorf("sent problems after the removal = %+v, want them forgotten", sent)
	}
	time.Sleep(5 * time.Millisecond)
	if err := e.svc.checkProblems(ctx); err != nil {
		t.Fatal(err)
	}
	if sent, _ := e.store.ListSentProblems(ctx); len(sent) != 0 {
		t.Errorf("sent problems after another check = %+v", sent)
	}
}

func TestDiffProblemsDoesNotJudgeImageVulnerableWithoutTheScanner(t *testing.T) {
	at := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	prev := []store.SentProblem{{Key: "image_vulnerable|whoami|web|zlib", Kind: "image_vulnerable", AppID: "whoami", Service: "web",
		OpenedAt: at.Add(-time.Hour), LastSeenAt: at.Add(-time.Hour)}}
	exists := map[string]bool{"whoami": true}
	item := AttentionItem{Kind: AttentionImageVulnerable, AppID: "whoami", Service: "web", Package: "zlib"}

	// Judged and gone for long enough: resolved, as every kind.
	if got := diffProblems(prev, nil, allJudged, exists, at, time.Minute); len(got.Resolved) != 1 {
		t.Errorf("judged, gone: %+v", got)
	}
	// Not judged (the add-on is off): neither resolved nor opened.
	off := allJudged
	off.Scans = false
	if got := diffProblems(prev, nil, off, exists, at, time.Minute); len(got.Resolved) != 0 || len(got.Opened) != 0 {
		t.Errorf("not judged, gone: %+v", got)
	}
	if got := diffProblems(nil, []AttentionItem{item}, off, exists, at, time.Minute); len(got.Opened) != 0 {
		t.Errorf("not judged, present: %+v", got)
	}
	if !notJudged(AttentionImageVulnerable, judged{Copies: true, Disks: true, OS: true, Servers: true}) ||
		notJudged(AttentionImageVulnerable, judged{Scans: true}) {
		t.Error("notJudged doesn't follow Scans")
	}
}

func TestTheStoreAndTheServiceAgreeOnTheKind(t *testing.T) {
	if store.ProblemImageVulnerable != string(AttentionImageVulnerable) {
		t.Errorf("store says %q, service says %q", store.ProblemImageVulnerable, AttentionImageVulnerable)
	}
}

// AppScanItems is Attention's image_vulnerable items for one app, from the same code, and says whether the
// scanner is installed (which the app's Security tab depends on).
func TestAppScanItemsAreAttentionsItemsForTheApp(t *testing.T) {
	e, _ := newScanEnv(t)
	ctx := context.Background()
	var text atomic.Value
	curl := matchLine("CVE-2023-0001", "High", "fixed", "8.1", "curl", "8.0")
	text.Store(resultText(zlibLine, curl, busyboxLine))
	image := scannedWhoami(t, e, &text)
	offerFixingUpdate(t, e, "whoami", "web", image)
	if _, err := e.svc.SetScanSettings(ctx, ScanSettings{NotifyLevel: "high", DailyHour: 4}); err != nil {
		t.Fatal(err)
	}

	want := vulnerableItems(t, e)
	if len(want) != 2 {
		t.Fatalf("Attention's items = %+v, want zlib and curl", want)
	}
	got, installed, err := e.svc.AppScanItems(ctx, "whoami")
	if err != nil || !installed {
		t.Fatalf("AppScanItems = %v, installed %v", err, installed)
	}
	att, err := e.svc.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, att.Findings) {
		t.Errorf("AppScanItems = %+v\nFindings   = %+v", got, att.Findings)
	}
	// Both packages are raised (an update fixes them, at the notify level): the same as Attention's items.
	for i, it := range got {
		it.Raised = false
		if i >= len(want) || !reflect.DeepEqual(it, want[i]) || !got[i].Raised {
			t.Errorf("AppScanItems[%d] = %+v, want Attention's item %d, raised", i, got[i], i)
		}
	}

	// An app nobody has is store.ErrNotFound, for the page's 404.
	if _, _, err := e.svc.AppScanItems(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("AppScanItems of an unknown app = %v, want store.ErrNotFound", err)
	}

	// Without the scanner: no items and not installed, whatever findings are left behind.
	if _, err := e.svc.RemoveImageScanner(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the removal", func() bool {
		_, err := e.store.GetAddon(ctx, store.AddonImageScanner)
		return err != nil
	})
	got, installed, err = e.svc.AppScanItems(ctx, "whoami")
	if err != nil || installed || len(got) != 0 {
		t.Errorf("AppScanItems without the scanner = %+v, installed %v, %v; want none and not installed", got, installed, err)
	}
}

// A notification about an image finding links to the app's Security tab, where the findings are, not to the
// Deployments tab.
func TestImageVulnerableLinksToTheSecurityTab(t *testing.T) {
	if got, want := problemPath(AttentionImageVulnerable, "shop--staging--web", "zlib"), "/apps/shop--staging--web/security"; got != want {
		t.Errorf("problemPath = %q, want %q", got, want)
	}
}

// An image_vulnerable item is listed only when it can be acted on (feature 066, D11): its service has an
// update that fixes something, or the package has a known exploited finding.
func TestImageVulnerableIsListedOnlyForAnUpdateOrKnownExploited(t *testing.T) {
	kev := kevLine("CVE-2021-44228", "Critical", "2.15.0", "log4j-core", "2.14.1")

	t.Run("a fixable finding with no update opens nothing", func(t *testing.T) {
		e, _ := newScanEnv(t)
		var text atomic.Value
		text.Store(resultText(zlibLine))
		scannedWhoami(t, e, &text)
		if items := vulnerableItems(t, e); len(items) != 0 {
			t.Errorf("items = %+v, want none: nothing can be done about it", items)
		}
		// It is still counted (task w9vf): in Attention's Findings and in the app's own read, not actionable.
		att, err := e.svc.Attention(context.Background())
		if err != nil || len(att.Findings) != 1 || att.Findings[0].Package != "zlib" || att.Findings[0].Actionable() {
			t.Errorf("Attention.Findings = %+v, %v; want zlib, not actionable", att.Findings, err)
		}
		got, installed, err := e.svc.AppScanItems(context.Background(), "whoami")
		if err != nil || !installed || !reflect.DeepEqual(got, att.Findings) {
			t.Errorf("AppScanItems = %+v, %v, %v; want Attention's Findings", got, installed, err)
		}
	})

	t.Run("an update that fixes it opens the item and says which", func(t *testing.T) {
		e, _ := newScanEnv(t)
		var text atomic.Value
		text.Store(resultText(zlibLine))
		image := scannedWhoami(t, e, &text)
		offerFixingUpdate(t, e, "whoami", "web", image)
		items := vulnerableItems(t, e)
		if len(items) != 1 {
			t.Fatalf("items = %+v, want zlib", items)
		}
		it := items[0]
		if it.UpdateRef != "traefik/whoami:latest" || it.UpdateKind != store.ImageKindTag || it.UpdateFixesCritical != 1 || it.UpdateFixesHigh != 0 {
			t.Errorf("update fields = %q %q %d %d, want the tag candidate fixing 1 critical", it.UpdateRef, it.UpdateKind, it.UpdateFixesCritical, it.UpdateFixesHigh)
		}
		got, _, err := e.svc.AppScanItems(context.Background(), "whoami")
		if err != nil || len(got) != 1 || !got[0].Raised {
			t.Fatalf("AppScanItems = %+v, %v; want zlib, raised", got, err)
		}
		got[0].Raised = false
		if !reflect.DeepEqual(got, items) {
			t.Errorf("AppScanItems = %+v; want Attention's %+v", got, items)
		}
	})

	t.Run("a high below the notify level is counted, never raised", func(t *testing.T) {
		e, _ := newScanEnv(t)
		var text atomic.Value
		curl := kevLine("CVE-2023-0001", "High", "8.1", "curl", "8.0") // known exploited, but high
		text.Store(resultText(curl))
		image := scannedWhoami(t, e, &text)
		offerFixingUpdate(t, e, "whoami", "web", image) // and an update fixes it: still below the level
		if items := vulnerableItems(t, e); len(items) != 0 {
			t.Errorf("items = %+v, want none at the critical notify level", items)
		}
		att, err := e.svc.Attention(context.Background())
		if err != nil || len(att.Findings) != 1 || att.Findings[0].Package != "curl" || att.Findings[0].Raised {
			t.Errorf("Findings = %+v, %v; want curl, counted and not raised", att.Findings, err)
		}
	})

	t.Run("a candidate that fixes nothing is no update", func(t *testing.T) {
		e, _ := newScanEnv(t)
		var text atomic.Value
		text.Store(resultText(zlibLine))
		image := scannedWhoami(t, e, &text)
		offerUpdate(t, e, "whoami", "web", image, zlibLine) // the newer image still has it
		if items := vulnerableItems(t, e); len(items) != 0 {
			t.Errorf("items = %+v, want none", items)
		}
	})

	t.Run("a candidate that adds a critical finding is no update", func(t *testing.T) {
		e, _ := newScanEnv(t)
		var text atomic.Value
		text.Store(resultText(zlibLine))
		image := scannedWhoami(t, e, &text)
		offerUpdate(t, e, "whoami", "web", image, matchLine("CVE-2025-0001", "Critical", "not-fixed", "", "libfoo", "1.0"))
		if items := vulnerableItems(t, e); len(items) != 0 {
			t.Errorf("items = %+v, want none", items)
		}
	})

	t.Run("a known exploited finding is listed with no update", func(t *testing.T) {
		e, _ := newScanEnv(t)
		var text atomic.Value
		text.Store(resultText(zlibLine, kev))
		scannedWhoami(t, e, &text)
		items := vulnerableItems(t, e)
		if len(items) != 1 || items[0].Package != "log4j-core" || !items[0].KEV {
			t.Fatalf("items = %+v, want only log4j-core, known exploited", items)
		}
		if it := items[0]; it.UpdateRef != "" || it.UpdateKind != "" || it.UpdateFixesCritical != 0 || it.UpdateFixesHigh != 0 {
			t.Errorf("update fields = %+v, want none", it)
		}
	})

	t.Run("an update beside a known exploited finding carries its fields", func(t *testing.T) {
		e, _ := newScanEnv(t)
		var text atomic.Value
		text.Store(resultText(zlibLine, kev))
		image := scannedWhoami(t, e, &text)
		offerFixingUpdate(t, e, "whoami", "web", image)
		items := vulnerableItems(t, e)
		if len(items) != 2 {
			t.Fatalf("items = %+v, want zlib and log4j-core", items)
		}
		for _, it := range items {
			if it.UpdateRef == "" || it.UpdateFixesCritical != 2 {
				t.Errorf("item %s: update %q fixes %d critical, want the tag candidate fixing 2", it.Package, it.UpdateRef, it.UpdateFixesCritical)
			}
		}
	})
}
