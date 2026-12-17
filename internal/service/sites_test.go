package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/site"
	"github.com/cosmic-chimps/caravana/internal/store"
)

const (
	siteID     = "shop--staging--home"
	siteProdID = "shop--production--home"
)

// siteLab is an installation with a fake bucket as its default backup destination "main" (prefix "caravana"),
// project shop with staging and production, and a registry that knows the static site image.
type siteLab struct {
	*selfEnv
}

func newSiteLab(t *testing.T) *siteLab {
	t.Helper()
	l := &siteLab{newSelfEnv(t, true)}
	ctx := context.Background()
	l.registry.AddPinned(nomadjob.DefaultStaticImage) // the built-in static site image
	if _, err := l.svc.CreateProject(ctx, "shop", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := l.svc.CreateEnvironment(ctx, "shop", "staging"); err != nil {
		t.Fatal(err)
	}
	// The service's clock is a fake one, set in the past. The fake bucket stamps its objects with the real time and
	// the deletes of a site's archives compare the two, so the clock is brought to the real time here (it stays
	// there until a test advances it).
	clock := l.svc.clock.(*fakeClock)
	clock.Advance(time.Since(clock.Now()))
	// The clean-up after each deployment keeps the default grace period: with none, one that read what to keep
	// just before the next upload was saved would delete that upload. Tests of the clean-up run it themselves.
	return l
}

// page is the HTML of a one-file site that is different for each n.
func page(n string) []byte {
	return []byte("<!doctype html><title>" + n + "</title><h1>hello " + n + "</h1>")
}

// zipOf is a zip of the files, in the order of the slice.
func zipOf(t *testing.T, files ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		fw, err := w.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// upload deploys data to appID as Caravana itself and waits for the deployment to end healthy.
func (l *siteLab) upload(t *testing.T, ctx context.Context, appID string, data []byte, o SiteOptions) store.DeploymentRecord {
	t.Helper()
	res, err := l.svc.DeploySite(ctx, appID, bytes.NewReader(data), "", o, Condition{}, app.TriggerManual)
	if err != nil {
		t.Fatalf("DeploySite(%s) = %v", appID, err)
	}
	final := waitFinal(t, l.store, res.Deployment.ID)
	if final.Status != store.StatusHealthy {
		t.Fatalf("site deployment = %s (%s), want healthy", final.Status, final.Error)
	}
	waitIdle(t, l.svc, appID)
	return final
}

// archiveKeys are the keys under an app's folder in the fake bucket.
func (l *siteLab) archiveKeys(prefix, appID string) []string {
	var out []string
	for _, k := range l.s3.Keys() {
		if strings.HasPrefix(k, prefix+"/_sites/"+appID+"/") {
			out = append(out, k)
		}
	}
	return out
}

// ageArchives makes the archives of an app's folder an hour old, as the bucket reports them: a delete of the app
// leaves what changed in the second of the delete, so the archives of a test that deletes at once must be older.
func (l *siteLab) ageArchives(prefix, appID string) {
	for _, k := range l.archiveKeys(prefix, appID) {
		l.s3.SetModified(k, time.Now().Add(-time.Hour))
	}
}

func (l *siteLab) storedSite(t *testing.T, appID string) *app.Site {
	t.Helper()
	rec, err := l.svc.GetApp(context.Background(), appID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.App.Services) != 1 || rec.App.Services[0].Site == nil {
		t.Fatalf("app %s has no site: %+v", appID, rec.App)
	}
	return rec.App.Services[0].Site
}

func TestDeploySiteNewApp(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	rec := l.upload(t, ctx, siteID, page("one"), SiteOptions{Domain: "home.example.com"})

	st := l.storedSite(t, siteID)
	stored, _ := l.svc.GetApp(ctx, siteID)
	if stored.App.Source.Kind != app.SourceSite {
		t.Errorf("source kind = %q, want site", stored.App.Source.Kind)
	}
	if st.Destination != "main" || st.Files != 1 || st.SinglePage {
		t.Errorf("site = %+v", st)
	}
	if got := stored.App.Services[0].Image; got != nomadjob.DefaultStaticImage {
		t.Errorf("image = %q, want the built-in static image", got)
	}
	if hosts := stored.App.Services[0].Domains; len(hosts) != 1 || hosts[0].Host != "home.example.com" {
		t.Errorf("domains = %+v, want the one asked for", hosts)
	}

	// The archive is in the bucket under the app's own folder, named by its SHA-256.
	key := "caravana/_sites/" + siteID + "/" + st.Archive + ".tar.gz"
	data, ok := l.s3.Object(key)
	if !ok {
		t.Fatalf("no object %s; the bucket has %v", key, l.s3.Keys())
	}
	if int64(len(data)) != st.Size {
		t.Errorf("object is %d bytes, the definition says %d", len(data), st.Size)
	}

	// The task's variable names the folder and holds the key; the job holds neither.
	v := l.nomad.Variable(nomadjob.SiteVariablePath(siteID, "web"))
	if v["SITE_PATH"] != "backups/caravana/_sites/"+siteID {
		t.Errorf("SITE_PATH = %q", v["SITE_PATH"])
	}
	if v["RCLONE_CONFIG_SITE_SECRET_ACCESS_KEY"] != selfDestinationKey {
		t.Errorf("the variable lacks the destination's key: %v", v)
	}
	job := mustMarshal(t, l.nomad.Job(siteID))
	if !strings.Contains(job, nomadjob.SiteTaskName) {
		t.Error("the job has no caravana-site task")
	}
	if rec.Deployment.Digests["web"] == "" {
		t.Errorf("the deployment pinned no image: %v", rec.Deployment.Digests)
	}
}

func TestDeploySiteSamePayloadAgain(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	versions := l.nomad.Versions(siteID)

	// A bucket that refuses writes: the same files must not be put again.
	l.s3.Fail("PUT", 500)
	rec := l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.s3.Fail("PUT", 0)
	if got := l.nomad.Versions(siteID); got != versions {
		t.Errorf("job versions = %d, want %d: the same site makes no new version", got, versions)
	}
	if rec.Status != store.StatusHealthy {
		t.Errorf("status = %s", rec.Status)
	}
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 1 {
		t.Errorf("archives = %v, want one", keys)
	}
}

func TestDeploySiteRefusals(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)

	// A zip with a file that climbs out of the site's folder: refused, nothing saved or put.
	bad := zipOf(t, [2]string{"index.html", "<h1>x</h1>"}, [2]string{"../evil.txt", "x"})
	_, err := l.svc.DeploySite(ctx, siteID, bytes.NewReader(bad), "application/zip", SiteOptions{}, Condition{}, app.TriggerManual)
	var se *site.Error
	if !errors.As(err, &se) || se.Entry != "../evil.txt" {
		t.Fatalf("DeploySite(zip slip) = %v, want a *site.Error naming ../evil.txt", err)
	}
	if _, err := l.svc.GetApp(ctx, siteID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the refused upload stored an app: %v", err)
	}
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 0 {
		t.Errorf("the refused upload put %v in the bucket", keys)
	}

	// A destination that doesn't exist is a field error on destination, before anything is put.
	_, err = l.svc.DeploySite(ctx, siteID, bytes.NewReader(page("one")), "", SiteOptions{Destination: "nowhere"}, Condition{}, app.TriggerManual)
	if fieldOf(err) != "destination" {
		t.Errorf("DeploySite(unknown destination) = %v, want a field error on destination", err)
	}

	// A bucket that can't be reached: no app is saved, and the message names no address or key.
	l.s3.Fail("PUT", 403)
	_, err = l.svc.DeploySite(ctx, siteID, bytes.NewReader(page("one")), "", SiteOptions{}, Condition{}, app.TriggerManual)
	var storeErr *SiteStoreError
	if !errors.As(err, &storeErr) {
		t.Fatalf("DeploySite(bucket refuses) = %v, want a *SiteStoreError", err)
	}
	for _, leak := range []string{l.s3.URL, selfDestinationKey, "127.0.0.1"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("the error holds %q: %v", leak, err)
		}
	}
	l.s3.Fail("PUT", 0)
	if _, err := l.svc.GetApp(ctx, siteID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a failed upload stored an app: %v", err)
	}
}

func TestDeploySiteWithoutDestination(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t) // no destination at all
	_, err := e.svc.DeploySite(ctx, "web", bytes.NewReader(page("one")), "", SiteOptions{}, Condition{}, app.TriggerManual)
	if !errors.Is(err, ErrNoBackupDestination) {
		t.Fatalf("DeploySite with no destination = %v, want ErrNoBackupDestination", err)
	}
	if !strings.Contains(err.Error(), "Settings › Backup storage") {
		t.Errorf("message = %q, want it to say where to add a destination", err)
	}
}

func TestDeploySiteToAnAppThatIsNotASite(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	l.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	a := whoamiAs(siteID)
	deployHealthy(t, l.env, a)
	_, err := l.svc.DeploySite(ctx, siteID, bytes.NewReader(page("one")), "", SiteOptions{}, Condition{}, app.TriggerManual)
	if !errors.Is(err, ErrNotASite) {
		t.Fatalf("DeploySite to an image app = %v, want ErrNotASite", err)
	}
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 0 {
		t.Errorf("the refused upload put %v in the bucket", keys)
	}
}

func TestDeploySiteBecomesTheAppOfAnUndefinedOne(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	if _, err := l.svc.CreateAppOnly(ctx, app.App{ID: siteID}); err != nil {
		t.Fatal(err)
	}
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.storedSite(t, siteID)
}

func TestDeploySiteKeepsTheStoredAppsOwnSettings(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{Domain: "home.example.com"})
	single := true
	rec := l.upload(t, ctx, siteID, zipOf(t, [2]string{"index.html", "<h1>2</h1>"}, [2]string{"a/b.css", "x"}), SiteOptions{SinglePage: &single})
	stored, _ := l.svc.GetApp(ctx, siteID)
	svc := stored.App.Services[0]
	if len(svc.Domains) != 1 || svc.Domains[0].Host != "home.example.com" {
		t.Errorf("domains = %+v, want the first upload's kept", svc.Domains)
	}
	if !svc.Site.SinglePage || svc.Site.Files != 2 {
		t.Errorf("site = %+v, want single-page with two files", svc.Site)
	}
	if !strings.Contains(svc.Files[0].Content, "/index.html") {
		t.Errorf("Caddyfile = %q, want the single-page fallback", svc.Files[0].Content)
	}
	if rec.Definition == nil || rec.Definition.Services[0].Site.Archive != svc.Site.Archive {
		t.Errorf("the deployment's recorded definition doesn't pin the new archive")
	}
}

func TestSiteRollbackToAPrunedArchive(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	// The clean-ups that run as each deployment ends keep everything while the versions are uploaded (the grace
	// period). The test then cleans up itself, with what to keep read after the last upload.
	var recs []store.DeploymentRecord
	for _, n := range []string{"one", "two", "three", "four"} {
		recs = append(recs, l.upload(t, ctx, siteID, page(n), SiteOptions{}))
	}
	kept, _, err := l.svc.sitesOf(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.svc.deleteSiteArchives(ctx, siteID, kept, func(destination, sha string) bool { return kept.archives[destination+"/"+sha] }, 0, time.Time{}); err != nil {
		t.Fatal(err)
	}
	// The clean-up keeps the newest three healthy versions.
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 3 {
		t.Fatalf("archives after the clean-up = %v, want the newest three", keys)
	}
	_, err = l.svc.RedeployVersion(ctx, siteID, recs[0].Deployment.ID, app.TriggerManual)
	if !errors.Is(err, ErrSiteArchiveMissing) {
		t.Fatalf("RedeployVersion of the pruned version = %v, want ErrSiteArchiveMissing", err)
	}
	var missing *SiteArchiveMissingError
	if !errors.As(err, &missing) || missing.Destination != "main" || missing.Keep != 3 {
		t.Errorf("error = %#v, want main and 3", err)
	}
	// A version that is still kept deploys again.
	back, err := l.svc.RedeployVersion(ctx, siteID, recs[1].Deployment.ID, app.TriggerManual)
	if err != nil {
		t.Fatalf("RedeployVersion of a kept version = %v", err)
	}
	if final := waitFinal(t, l.store, back.Deployment.ID); final.Status != store.StatusHealthy {
		t.Errorf("rollback = %s (%s)", final.Status, final.Error)
	}
	if got := l.storedSite(t, siteID).Archive; got != recs[1].Definition.Services[0].Site.Archive {
		t.Errorf("stored archive after the rollback = %s, want version two's", got)
	}
}

func TestSitePruneTouchesOnlyArchives(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	// A stored site app and no deployment: nothing else is deleting while this test looks.
	archive, err := site.Normalize(bytes.NewReader(page("one")), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.store.SaveApp(ctx, site.NewApp(siteID, archive, site.Options{Destination: "main"}), nil); err != nil {
		t.Fatal(err)
	}
	folder := "caravana/_sites/" + siteID + "/"
	kept := folder + archive.SHA256 + ".tar.gz"
	other := "caravana/_sites/shop--staging--home2/" + strings.Repeat("a", 64) + ".tar.gz"
	backup := "caravana/sites/web/1700000000.sqlite.gz"
	notes := folder + "notes.txt"
	stale := folder + strings.Repeat("b", 64) + ".tar.gz"
	for _, k := range []string{kept, other, backup, notes, stale} {
		l.s3.Put(k, []byte("x"))
	}

	// A young archive is left alone: its deploy may be about to need it.
	if err := l.svc.pruneSiteArchives(ctx, siteID); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.s3.Object(stale); !ok {
		t.Error("the clean-up deleted an archive younger than the grace period")
	}

	l.svc.siteGrace.Store(0)
	if err := l.svc.pruneSiteArchives(ctx, siteID); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.s3.Object(stale); ok {
		t.Error("an archive nothing keeps survived the clean-up")
	}
	for _, k := range []string{kept, other, backup, notes} {
		if _, ok := l.s3.Object(k); !ok {
			t.Errorf("the clean-up deleted %s", k)
		}
	}
}

func TestSitePromotionCopiesTheArchive(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	stage := l.upload(t, ctx, siteID, page("staging"), SiteOptions{})
	// production is a name only: the promotion defines it.
	if _, err := l.svc.CreateAppOnly(ctx, app.App{ID: siteProdID}); err != nil {
		t.Fatal(err)
	}
	prod, err := l.svc.Promote(ctx, siteID, "production", Condition{}, app.TriggerManual)
	if err != nil {
		t.Fatalf("Promote = %v", err)
	}
	if final := waitFinal(t, l.store, prod.Deployment.ID); final.Status != store.StatusHealthy {
		t.Fatalf("promotion = %s (%s)", final.Status, final.Error)
	}
	want := stage.Definition.Services[0].Site.Archive
	got := l.storedSite(t, siteProdID)
	if got.Archive != want || got.Destination != "main" {
		t.Errorf("production's site = %+v, want archive %s in main", got, want)
	}
	if keys := l.archiveKeys("caravana", siteProdID); len(keys) != 1 || !strings.HasSuffix(keys[0], want+".tar.gz") {
		t.Errorf("production's folder = %v, want the archive copied into it", keys)
	}
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 1 {
		t.Errorf("staging's folder = %v, want its own archive still", keys)
	}
	// production can now be uploaded to as a site, and its next promotion into a site that has another page
	// takes the new archive.
	l.upload(t, ctx, siteProdID, page("production only"), SiteOptions{})
	next := l.upload(t, ctx, siteID, page("staging two"), SiteOptions{})
	p, err := l.svc.PreviewPromotion(ctx, siteID, "production")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p.Services[0].Changed, "site") {
		t.Errorf("the preview says %v changes, want site among them", p.Services[0].Changed)
	}
	if _, err := l.svc.Promote(ctx, siteID, "production", Condition{}, app.TriggerManual); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "production to serve the new page", func() bool {
		return l.storedSite(t, siteProdID).Archive == next.Definition.Services[0].Site.Archive
	})
	if _, ok := l.s3.Object("caravana/_sites/" + siteProdID + "/" + next.Definition.Services[0].Site.Archive + ".tar.gz"); !ok {
		t.Error("the second promotion didn't copy the archive into production's folder")
	}
}

func TestSiteCopyAppCopiesTheArchive(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	stage := l.upload(t, ctx, siteID, page("staging"), SiteOptions{})
	rec, _, err := l.svc.CopyApp(ctx, siteID, "production")
	if err != nil {
		t.Fatalf("CopyApp = %v", err)
	}
	want := stage.Definition.Services[0].Site.Archive
	if rec.App.ID != siteProdID || rec.App.Services[0].Site.Archive != want {
		t.Errorf("copy = %+v", rec.App)
	}
	if keys := l.archiveKeys("caravana", siteProdID); len(keys) != 1 {
		t.Errorf("the copy's folder = %v, want the archive in it", keys)
	}
	// Copying again is refused and puts nothing in the existing app's folder.
	if _, _, err := l.svc.CopyApp(ctx, siteID, "production"); !errors.Is(err, ErrAppExists) {
		t.Errorf("the second CopyApp = %v, want ErrAppExists", err)
	}
}

func TestDeleteAppRemovesItsArchivesOnly(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	// The clean-ups after each upload keep everything (the grace period); deleting the app doesn't wait for it.
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	l.upload(t, ctx, siteProdID, page("elsewhere"), SiteOptions{})
	backup := "caravana/sites/web/1700000000.sqlite.gz"
	l.s3.Put(backup, []byte("x"))
	// Retention was kept above 2, so two archives are in the folder.
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 2 {
		t.Fatalf("archives before the delete = %v", keys)
	}
	l.ageArchives("caravana", siteID)
	if err := l.svc.DeleteApp(ctx, siteID); err != nil {
		t.Fatal(err)
	}
	// The archives go in the background, after the answer.
	waitFor(t, "the archives of the deleted app to be gone", func() bool { return len(l.archiveKeys("caravana", siteID)) == 0 })
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 0 {
		t.Errorf("the app's archives survived its delete: %v", keys)
	}
	if keys := l.archiveKeys("caravana", siteProdID); len(keys) != 1 {
		t.Errorf("another app's archives = %v, want untouched", keys)
	}
	if _, ok := l.s3.Object(backup); !ok {
		t.Error("the delete removed a backup")
	}
	// The site variable goes with the app's other variables (secrets.Provider.Delete; the deploy package's
	// TestDeleteRemovesTheSiteVariable covers the Nomad one: this service runs on an in-memory store).
}

// The archives of a deleted site are deleted in the background: a bucket that answers slower than the delete's
// clean-up budget doesn't hold the answer, the archives are gone once it has answered, and Wait waits for that.
func TestDeleteAppDoesNotWaitForSlowArchives(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 2 {
		t.Fatalf("archives before the delete = %v", keys)
	}
	const cleanup, slow = 100 * time.Millisecond, 400 * time.Millisecond
	l.ageArchives("caravana", siteID)
	l.svc.SetDeleteTimingForTests(time.Second, time.Second, cleanup)
	l.s3.Delay("LIST", slow)
	l.s3.Delay("DELETE", slow)

	start := time.Now()
	if err := l.svc.DeleteApp(ctx, siteID); err != nil {
		t.Fatalf("DeleteApp = %v", err)
	}
	if took := time.Since(start); took > cleanup+slow/2 {
		t.Errorf("the delete took %v, want within its clean-up budget (%v): the buckets are called in the background", took, cleanup)
	}
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 2 {
		t.Errorf("the archives were deleted before the slow bucket answered: %v", keys)
	}

	waitFor(t, "the archives of the deleted app to be gone", func() bool { return len(l.archiveKeys("caravana", siteID)) == 0 })
	// Caravana stops: the goroutine is done, so Wait returns.
	endProcess(l.svc)
	done := make(chan struct{})
	go func() {
		l.svc.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Wait didn't return after the archives were deleted")
	}
}

// The background delete of a deleted site's archives leaves an archive that appeared after the delete: an app
// created again under the same ID uploads its site while the slow bucket is still answering the listing, and the
// goroutine must not take that upload with the old ones. The lab's clock is at the real time (newSiteLab), like the
// fake bucket's stamps, so the moment taken at the delete is comparable with the times the bucket reports.
func TestDeleteAppKeepsAnArchiveUploadedAfterIt(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	old := l.archiveKeys("caravana", siteID)
	if len(old) != 2 {
		t.Fatalf("archives before the delete = %v", old)
	}
	l.ageArchives("caravana", siteID)
	l.s3.Delay("LIST", 500*time.Millisecond)

	if err := l.svc.DeleteApp(ctx, siteID); err != nil {
		t.Fatalf("DeleteApp = %v", err)
	}
	// The listing is still on its way: the new app's archive is put in the folder meanwhile.
	fresh := "caravana/_sites/" + siteID + "/" + strings.Repeat("ab", 32) + ".tar.gz"
	l.s3.Put(fresh, []byte("new app's site"))

	waitFor(t, "the archives of the deleted app to be gone", func() bool { return len(l.archiveKeys("caravana", siteID)) == 1 })
	endProcess(l.svc)
	l.svc.Wait() // the goroutine has finished: nothing more is deleted after this
	if keys := l.archiveKeys("caravana", siteID); !slices.Equal(keys, []string{fresh}) {
		t.Errorf("archives after the background delete = %v, want only the one uploaded after the delete", keys)
	}
}

func TestADestinationASiteUsesCannotBeRemoved(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	secret := l.s3.SecretAccessKey
	if _, err := l.svc.SaveBackupDestination(ctx, "offsite", DestinationInput{Endpoint: l.s3.URL, Region: l.s3.Region,
		Bucket: l.s3.Bucket, Prefix: "offsite", AccessKeyID: l.s3.AccessKeyID, SecretAccessKey: &secret}); err != nil {
		t.Fatal(err)
	}
	l.upload(t, ctx, siteID, page("one"), SiteOptions{Destination: "offsite"})
	if keys := l.archiveKeys("offsite", siteID); len(keys) != 1 {
		t.Fatalf("offsite folder = %v, want the archive", keys)
	}
	err := l.svc.DeleteBackupDestination(ctx, "offsite")
	var inUse *DestinationInUseError
	if !errors.As(err, &inUse) || !strings.Contains(err.Error(), siteID+"/web (static site)") {
		t.Fatalf("DeleteBackupDestination(offsite) = %v, want it refused for the site", err)
	}
	// A later upload keeps the destination the site has, unless another is asked for.
	l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	if got := l.storedSite(t, siteID).Destination; got != "offsite" {
		t.Errorf("destination after another upload = %q, want offsite kept", got)
	}
}

func TestSiteRights(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	member := asPerson(shopMember()) // deploy on staging, view on production

	// A deploy-level person uploads a new version of a stored site.
	res, err := l.svc.DeploySite(member, siteID, bytes.NewReader(page("two")), "", SiteOptions{}, Condition{}, app.TriggerManual)
	if err != nil {
		t.Fatalf("a member's upload to a stored site = %v, want it allowed", err)
	}
	waitFinal(t, l.store, res.Deployment.ID)

	// But not a new app, nor a changed single-page choice, nor another destination.
	_, err = l.svc.DeploySite(member, "shop--staging--other", bytes.NewReader(page("x")), "", SiteOptions{}, Condition{}, app.TriggerManual)
	if !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a member's new site = %v, want ErrNotAllowed", err)
	}
	single := true
	_, err = l.svc.DeploySite(member, siteID, bytes.NewReader(page("three")), "", SiteOptions{SinglePage: &single}, Condition{}, app.TriggerManual)
	if !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a member's single-page change = %v, want ErrNotAllowed", err)
	}
	if got := l.storedSite(t, siteID); got.SinglePage {
		t.Error("a refused change was stored")
	}
	// Production is view for this member.
	if _, err := l.svc.DeploySite(member, siteProdID, bytes.NewReader(page("x")), "", SiteOptions{}, Condition{}, app.TriggerManual); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a member's upload where they may only look = %v, want ErrNotAllowed", err)
	}
}

// An upload's domain (?domain= in the API): checked first, a new site's domain, added to a stored site that lacks it,
// nothing when it has it, and every refusal about it is on the field "domain".
func TestDeploySiteDomain(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	domains := func(id string) []string {
		t.Helper()
		rec, err := l.svc.GetApp(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range rec.App.Services[0].Domains {
			out = append(out, d.Host)
		}
		return out
	}

	// Not a host name: refused before anything is stored or put.
	for _, bad := range []string{"not a host", "-x.example.com", "x..example.com", strings.Repeat("a", 300)} {
		_, err := l.svc.DeploySite(ctx, siteID, bytes.NewReader(page("one")), "", SiteOptions{Domain: bad}, Condition{}, app.TriggerManual)
		if fieldOf(err) != "domain" {
			t.Errorf("DeploySite(domain %q) = %v, want a field error on domain", bad, err)
		}
	}
	if _, err := l.svc.GetApp(ctx, siteID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused domain stored an app: %v", err)
	}
	if keys := l.archiveKeys("caravana", siteID); len(keys) != 0 {
		t.Errorf("a refused domain put %v in the bucket", keys)
	}

	// A new site gets it, lowercased.
	first := l.upload(t, ctx, siteID, page("one"), SiteOptions{Domain: "Home.Example.com"})
	if got := domains(siteID); !slices.Equal(got, []string{"home.example.com"}) {
		t.Errorf("domains = %v, want [home.example.com]", got)
	}
	// One it has, in any case, changes nothing: no new job version.
	again := l.upload(t, ctx, siteID, page("one"), SiteOptions{Domain: "HOME.example.com"})
	if first.JobVersion == nil || again.JobVersion == nil || *again.JobVersion != *first.JobVersion {
		t.Errorf("the same upload with a domain the site has made another job version (%v after %v)", again.JobVersion, first.JobVersion)
	}
	// One it lacks is added beside it.
	l.upload(t, ctx, siteID, page("two"), SiteOptions{Domain: "www.example.com"})
	if got := domains(siteID); !slices.Equal(got, []string{"home.example.com", "www.example.com"}) {
		t.Errorf("domains = %v, want both", got)
	}

	// Another app's domain: domain_taken on the field "domain", nothing saved.
	_, err := l.svc.DeploySite(ctx, "shop--staging--other", bytes.NewReader(page("x")), "", SiteOptions{Domain: "www.example.com"}, Condition{}, app.TriggerManual)
	var taken *DomainTakenError
	if !errors.As(err, &taken) || taken.Field != "domain" || taken.App != siteID {
		t.Errorf("DeploySite(a taken domain) = %v, want a *DomainTakenError on domain naming %s", err, siteID)
	}
	if _, err := l.svc.GetApp(ctx, "shop--staging--other"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused domain stored an app: %v", err)
	}

	// Adding a domain changes the app's setup: a deploy-level person is refused on "domain", but may upload with one
	// the site has.
	member := asPerson(shopMember())
	_, err = l.svc.DeploySite(member, siteID, bytes.NewReader(page("three")), "", SiteOptions{Domain: "new.example.com"}, Condition{}, app.TriggerManual)
	var notAllowed *NotAllowedError
	if !errors.As(err, &notAllowed) || notAllowed.Field != "domain" {
		t.Errorf("a member's new domain = %v, want a *NotAllowedError on domain", err)
	}
	if got := domains(siteID); len(got) != 2 {
		t.Errorf("a refused domain was stored: %v", got)
	}
	res, err := l.svc.DeploySite(member, siteID, bytes.NewReader(page("three")), "", SiteOptions{Domain: "www.example.com"}, Condition{}, app.TriggerManual)
	if err != nil {
		t.Fatalf("a member's upload naming a domain the site has = %v, want it allowed", err)
	}
	waitFinal(t, l.store, res.Deployment.ID)
}

// The destination's secret key is in the destination's Nomad Variable and the task's own: nowhere else.
func TestSiteSentinel(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	var errs []error
	collect := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	rec := l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	l.upload(t, ctx, siteID, page("two"), SiteOptions{})
	bad := zipOf(t, [2]string{"../x", "x"})
	_, err := l.svc.DeploySite(ctx, siteID, bytes.NewReader(bad), "", SiteOptions{}, Condition{}, app.TriggerManual)
	collect(err)
	l.s3.Fail("LIST", 403)
	_, err = l.svc.DeploySite(ctx, siteID, bytes.NewReader(page("three")), "", SiteOptions{}, Condition{}, app.TriggerManual)
	collect(err)
	_, err = l.svc.RedeployVersion(ctx, siteID, rec.Deployment.ID, app.TriggerManual)
	collect(err)
	l.s3.Fail("LIST", 0)
	_, _, err = l.svc.CopyApp(ctx, siteID, "production")
	collect(err)
	collect(l.svc.DeleteApp(ctx, siteID))

	for _, err := range errs {
		if strings.Contains(err.Error(), selfDestinationKey) || strings.Contains(err.Error(), l.s3.URL) {
			t.Errorf("an error holds the key or the address: %v", err)
		}
	}
	if strings.Contains(l.logs.String(), selfDestinationKey) {
		t.Error("the log holds the destination's key")
	}
	for _, id := range []string{siteID, siteProdID} {
		if j := l.nomad.Job(id); j != nil && strings.Contains(mustMarshal(t, j), selfDestinationKey) {
			t.Errorf("job %s holds the key", id)
		}
	}
	if strings.Contains(mustMarshal(t, rec), selfDestinationKey) {
		t.Error("the deployment record holds the key")
	}
	for _, row := range storeRows(t, l.dir) {
		if strings.Contains(row, selfDestinationKey) {
			t.Errorf("a stored row holds the key: %s", row)
		}
	}
	files, _ := filepath.Glob(filepath.Join(l.dir, "caravana.db*"))
	for _, f := range files {
		if b, _ := os.ReadFile(f); bytes.Contains(b, []byte(selfDestinationKey)) {
			t.Errorf("the SQLite file %s holds the key", filepath.Base(f))
		}
	}
}

// A request that is certain to be refused by If-Match puts nothing in the bucket.
func TestDeploySiteIfMatchRefusedBeforeUploading(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	before := l.s3.Keys()

	_, err := l.svc.DeploySite(ctx, siteID, bytes.NewReader(page("two")), "", SiteOptions{}, Condition{IfRevision: "0000000000000000"}, app.TriggerManual)
	if !errors.Is(err, ErrAppChanged) {
		t.Errorf("a stale revision = %v, want ErrAppChanged", err)
	}
	_, err = l.svc.DeploySite(ctx, "shop--staging--missing", bytes.NewReader(page("two")), "", SiteOptions{}, Condition{IfRevision: "0000000000000000"}, app.TriggerManual)
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("If-Match for an app that isn't there = %v, want ErrNotFound", err)
	}
	if after := l.s3.Keys(); !slices.Equal(before, after) {
		t.Errorf("the bucket changed: %v -> %v", before, after)
	}
}

// TestSiteKeyRotationReachesTheSite checks a destination saved with a new key rewrites the site's task variable at
// once (review fix 1): a copy that restarts or moves downloads with the new key, not only after the next deploy.
func TestSiteKeyRotationReachesTheSite(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	path := nomadjob.SiteVariablePath(siteID, "web")
	if got := l.nomad.Variable(path)["RCLONE_CONFIG_SITE_SECRET_ACCESS_KEY"]; got != selfDestinationKey {
		t.Fatalf("the variable's key = %q before the rotation", got)
	}
	rotated := "rotated-key-064"
	if _, err := l.svc.SaveBackupDestination(ctx, "main", DestinationInput{Endpoint: l.s3.URL, Region: l.s3.Region,
		Bucket: l.s3.Bucket, Prefix: "caravana", AccessKeyID: l.s3.AccessKeyID, SecretAccessKey: &rotated}); err != nil {
		t.Fatal(err)
	}
	if got := l.nomad.Variable(path)["RCLONE_CONFIG_SITE_SECRET_ACCESS_KEY"]; got != rotated {
		t.Errorf("the variable's key after the rotation = %q, want the new one", got)
	}
}

// TestDeploySiteNamedArchiveMustBeKept checks a definition deploy (the API's deployApp with a body) that names a
// site archive the app doesn't serve now is checked against the bucket and refused naming the field (review fix
// 2), and that one naming the archive the app serves isn't asked about.
func TestDeploySiteNamedArchiveMustBeKept(t *testing.T) {
	ctx := context.Background()
	l := newSiteLab(t)
	l.upload(t, ctx, siteID, page("one"), SiteOptions{})
	stored, err := l.svc.GetApp(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}

	typo := stored.App
	typo.Services = slices.Clone(stored.App.Services)
	st := *typo.Services[0].Site
	st.Archive = strings.Repeat("f", 64)
	typo.Services[0].Site = &st
	_, err = l.svc.DeployIf(ctx, typo, Condition{IfRevision: stored.Revision}, app.TriggerManual)
	var missing *SiteArchiveMissingError
	if !errors.As(err, &missing) || missing.Field != "services[0].site.archive" || !strings.Contains(err.Error(), "isn't kept in main") {
		t.Fatalf("DeployIf(an archive never uploaded) = %v, want a refusal on services[0].site.archive", err)
	}
	if again, _ := l.svc.GetApp(ctx, siteID); again.Revision != stored.Revision {
		t.Error("the refused deploy saved the app")
	}

	same := stored.App
	same.Services = slices.Clone(stored.App.Services)
	same.Services[0].Env = []app.EnvVar{{Name: "A", Value: "1"}}
	if _, err := l.svc.DeployIf(ctx, same, Condition{IfRevision: stored.Revision}, app.TriggerManual); err != nil {
		t.Errorf("DeployIf(the served archive, another env) = %v, want it deployed", err)
	}
}
