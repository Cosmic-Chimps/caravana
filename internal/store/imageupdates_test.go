package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/vulns"
)

func TestImageUpdateSettings(t *testing.T) {
	ctx := context.Background()
	s := storeWithApp(t)

	t.Run("defaults when none was saved", func(t *testing.T) {
		got, err := s.GetImageUpdateSettings(ctx, "whoami")
		want := ImageUpdateSettings{AppID: "whoami", Auto: ImageAutoOff, Versions: map[string]string{}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("GetImageUpdateSettings() = %+v, %v; want %+v", got, err, want)
		}
		// The defaults of an app that doesn't exist are the same: the reader doesn't check.
		if got, err := s.GetImageUpdateSettings(ctx, "ghost"); err != nil || got.Auto != ImageAutoOff {
			t.Errorf("GetImageUpdateSettings(ghost) = %+v, %v", got, err)
		}
	})

	t.Run("save and read back, then replace", func(t *testing.T) {
		in := ImageUpdateSettings{AppID: "whoami", Auto: ImageAutoPatch, Hour: new(3),
			Versions: map[string]string{"web": ImageKindPatch, "db": ImageKindMinor}}
		if err := s.SaveImageUpdateSettings(ctx, in); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetImageUpdateSettings(ctx, "whoami")
		if err != nil || !reflect.DeepEqual(got, in) {
			t.Fatalf("read back %+v, %v; want %+v", got, err, in)
		}
		if err := s.SaveImageUpdateSettings(ctx, ImageUpdateSettings{AppID: "whoami", Auto: ImageAutoTag}); err != nil {
			t.Fatal(err)
		}
		got, err = s.GetImageUpdateSettings(ctx, "whoami")
		want := ImageUpdateSettings{AppID: "whoami", Auto: ImageAutoTag, Versions: map[string]string{}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("after replacing: %+v, %v; want %+v (any hour, no versions)", got, err, want)
		}
	})

	t.Run("invalid values are refused", func(t *testing.T) {
		for name, in := range map[string]ImageUpdateSettings{
			"auto":     {AppID: "whoami", Auto: "always"},
			"empty":    {AppID: "whoami"},
			"hour":     {AppID: "whoami", Auto: ImageAutoOff, Hour: new(24)},
			"negative": {AppID: "whoami", Auto: ImageAutoOff, Hour: new(-1)},
			"version":  {AppID: "whoami", Auto: ImageAutoOff, Versions: map[string]string{"web": "major"}},
		} {
			if err := s.SaveImageUpdateSettings(ctx, in); err == nil {
				t.Errorf("%s: saved %+v, want an error", name, in)
			}
		}
	})

	t.Run("an app that doesn't exist is ErrNotFound", func(t *testing.T) {
		if err := s.SaveImageUpdateSettings(ctx, ImageUpdateSettings{AppID: "ghost", Auto: ImageAutoTag}); !errors.Is(err, ErrNotFound) {
			t.Errorf("SaveImageUpdateSettings(ghost) = %v, want ErrNotFound", err)
		}
	})

	t.Run("deleted with the app", func(t *testing.T) {
		if err := s.SaveImageUpdateSettings(ctx, ImageUpdateSettings{AppID: "whoami", Auto: ImageAutoTag, Hour: new(5)}); err != nil {
			t.Fatal(err)
		}
		if err := s.UpsertImageCandidate(ctx, ImageCandidate{AppID: "whoami", Service: "web", Kind: ImageKindTag,
			Current: "a@sha256:1", Ref: "a:1", Image: "a@sha256:2"}); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteApp(ctx, "whoami"); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetImageUpdateSettings(ctx, "whoami"); got.Auto != ImageAutoOff || got.Hour != nil {
			t.Errorf("settings after DeleteApp = %+v, want the defaults", got)
		}
		if list, err := s.ListImageCandidates(ctx, ""); err != nil || len(list) != 0 {
			t.Errorf("candidates after DeleteApp = %+v, %v", list, err)
		}
	})
}

func TestImageCandidates(t *testing.T) {
	ctx := context.Background()
	s := storeWithApps(t)
	t1 := time.Date(2026, 12, 1, 4, 0, 0, 123456789, time.UTC)
	t2 := t1.Add(24 * time.Hour)

	mk := func(appID, service, image string, found time.Time) ImageCandidate {
		return ImageCandidate{AppID: appID, Service: service, Kind: ImageKindTag, Current: "r/x@sha256:live",
			Ref: "r/x:1", Image: image, FoundAt: found}
	}

	if err := s.UpsertImageCandidate(ctx, mk("shop", "web", "r/x@sha256:aaa", t1)); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertImageCandidate(ctx, mk("blog", "web", "r/x@sha256:bbb", t1)); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertImageCandidate(ctx, mk("shop", "db", "r/y@sha256:ccc", t1)); err != nil {
		t.Fatal(err)
	}

	t.Run("list one app or all, in order", func(t *testing.T) {
		all, err := s.ListImageCandidates(ctx, "")
		if err != nil || len(all) != 3 || all[0].AppID != "blog" || all[1].Service != "db" || all[2].Service != "web" {
			t.Fatalf("ListImageCandidates(all) = %+v, %v", all, err)
		}
		list, err := s.ListImageCandidates(ctx, "shop")
		if err != nil || len(list) != 2 {
			t.Fatalf("ListImageCandidates(shop) = %+v, %v", list, err)
		}
		got := list[1]
		want := ImageCandidate{AppID: "shop", Service: "web", Kind: ImageKindTag, Current: "r/x@sha256:live", Ref: "r/x:1",
			Image: "r/x@sha256:aaa", FoundAt: t1}
		if !got.FoundAt.Equal(t1) {
			t.Errorf("FoundAt = %v, want %v (nine fraction digits kept)", got.FoundAt, t1)
		}
		got.FoundAt, want.FoundAt = time.Time{}, time.Time{}
		if got != want {
			t.Errorf("candidate = %+v, want %+v", got, want)
		}
	})

	t.Run("the same image keeps found_at, a new one moves it", func(t *testing.T) {
		c := mk("shop", "web", "r/x@sha256:aaa", t2)
		c.Kind, c.Ref = ImageKindPatch, "r/x:1.0.1"
		if err := s.UpsertImageCandidate(ctx, c); err != nil {
			t.Fatal(err)
		}
		got := candidateOf(t, s, "shop", "web")
		if !got.FoundAt.Equal(t1) || got.Kind != ImageKindPatch || got.Ref != "r/x:1.0.1" {
			t.Errorf("same image: %+v, want found_at %v kept and the kind and ref updated", got, t1)
		}
		if err := s.UpsertImageCandidate(ctx, mk("shop", "web", "r/x@sha256:ddd", t2)); err != nil {
			t.Fatal(err)
		}
		if got := candidateOf(t, s, "shop", "web"); !got.FoundAt.Equal(t2) || got.Image != "r/x@sha256:ddd" {
			t.Errorf("new image: %+v, want found_at %v", got, t2)
		}
	})

	t.Run("a zero FoundAt is the store's clock", func(t *testing.T) {
		if err := s.UpsertImageCandidate(ctx, mk("blog", "worker", "r/w@sha256:eee", time.Time{})); err != nil {
			t.Fatal(err)
		}
		if got := candidateOf(t, s, "blog", "worker"); got.FoundAt.IsZero() {
			t.Errorf("FoundAt is zero: %+v", got)
		}
	})

	t.Run("a failed image is kept across a new image, and marking needs the same image", func(t *testing.T) {
		failedAt := t2.Add(time.Hour)
		// The candidate is sha256:ddd now. A failure of another image changes nothing.
		if err := s.MarkImageCandidateFailed(ctx, "shop", "web", "r/x@sha256:old", failedAt); err != nil {
			t.Fatal(err)
		}
		if got := candidateOf(t, s, "shop", "web"); got.FailedImage != "" {
			t.Errorf("marking an image that isn't the candidate set %+v", got)
		}
		if err := s.MarkImageCandidateFailed(ctx, "shop", "web", "r/x@sha256:ddd", failedAt); err != nil {
			t.Fatal(err)
		}
		got := candidateOf(t, s, "shop", "web")
		if got.FailedImage != "r/x@sha256:ddd" || !got.FailedAt.Equal(failedAt) {
			t.Fatalf("after marking: %+v", got)
		}
		// The tag moves again: the failure stands, found_at moves.
		t3 := t2.Add(24 * time.Hour)
		if err := s.UpsertImageCandidate(ctx, mk("shop", "web", "r/x@sha256:fff", t3)); err != nil {
			t.Fatal(err)
		}
		got = candidateOf(t, s, "shop", "web")
		if got.Image != "r/x@sha256:fff" || got.FailedImage != "r/x@sha256:ddd" || !got.FailedAt.Equal(failedAt) || !got.FoundAt.Equal(t3) {
			t.Errorf("after a new image: %+v, want the failure kept", got)
		}
		// The caller's own FailedImage is ignored.
		c := mk("shop", "web", "r/x@sha256:fff", t3)
		c.FailedImage = "r/x@sha256:zzz"
		if err := s.UpsertImageCandidate(ctx, c); err != nil {
			t.Fatal(err)
		}
		if got := candidateOf(t, s, "shop", "web"); got.FailedImage != "r/x@sha256:ddd" {
			t.Errorf("an upsert changed the failed image: %+v", got)
		}
		if err := s.MarkImageCandidateFailed(ctx, "shop", "nothing", "x", failedAt); !errors.Is(err, ErrNotFound) {
			t.Errorf("marking a service with no candidate = %v, want ErrNotFound", err)
		}
	})

	t.Run("delete is idempotent", func(t *testing.T) {
		if err := s.DeleteImageCandidate(ctx, "shop", "db"); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteImageCandidate(ctx, "shop", "db"); err != nil {
			t.Errorf("deleting twice: %v", err)
		}
		if list, _ := s.ListImageCandidates(ctx, "shop"); len(list) != 1 {
			t.Errorf("candidates of shop = %+v, want one left", list)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		if err := s.UpsertImageCandidate(ctx, mk("ghost", "web", "r/x@sha256:1", t1)); !errors.Is(err, ErrNotFound) {
			t.Errorf("an app that doesn't exist = %v, want ErrNotFound", err)
		}
		bad := mk("shop", "web", "r/x@sha256:1", t1)
		bad.Kind = "major"
		if err := s.UpsertImageCandidate(ctx, bad); err == nil {
			t.Error("a kind that isn't tag, patch or minor was stored")
		}
	})
}

func candidateOf(t *testing.T, s *Store, appID, service string) ImageCandidate {
	t.Helper()
	list, err := s.ListImageCandidates(context.Background(), appID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Service == service {
			return c
		}
	}
	t.Fatalf("no candidate for %s/%s in %+v", appID, service, list)
	return ImageCandidate{}
}

func TestImageHints(t *testing.T) {
	ctx := context.Background()
	s := storeWithApps(t)
	t1 := time.Date(2026, 12, 2, 4, 0, 0, 123456789, time.UTC)

	for _, h := range []ImageHint{
		{AppID: "shop", Service: "web", Ref: "acme/web:2.5.12", Patch: "2.5.13", Minor: "2.6.1", CheckedAt: t1},
		{AppID: "blog", Service: "web", Ref: "acme/web:1.0.0", Minor: "1.1.0", CheckedAt: t1},
		{AppID: "shop", Service: "db", Ref: "acme/web:16.1.0", Patch: "16.1.2"},
	} {
		if err := s.UpsertImageHint(ctx, h); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("list one app or all, in order", func(t *testing.T) {
		all, err := s.ListImageHints(ctx, "")
		if err != nil || len(all) != 3 || all[0].AppID != "blog" || all[1].Service != "db" || all[2].Service != "web" {
			t.Fatalf("ListImageHints(all) = %+v, %v", all, err)
		}
		list, err := s.ListImageHints(ctx, "shop")
		if err != nil || len(list) != 2 {
			t.Fatalf("ListImageHints(shop) = %+v, %v", list, err)
		}
		got := list[1]
		want := ImageHint{AppID: "shop", Service: "web", Ref: "acme/web:2.5.12", Patch: "2.5.13", Minor: "2.6.1", CheckedAt: t1}
		if !got.CheckedAt.Equal(t1) {
			t.Errorf("CheckedAt = %v, want %v", got.CheckedAt, t1)
		}
		got.CheckedAt, want.CheckedAt = time.Time{}, time.Time{}
		if got != want {
			t.Errorf("hint = %+v, want %+v", got, want)
		}
		if db := list[0]; db.CheckedAt.IsZero() {
			t.Errorf("a zero CheckedAt should have become the store's clock, got %v", db.CheckedAt)
		}
	})

	t.Run("upsert replaces the hint of a service", func(t *testing.T) {
		if err := s.UpsertImageHint(ctx, ImageHint{AppID: "shop", Service: "web", Ref: "acme/web:2.5.13", Minor: "2.6.1", CheckedAt: t1}); err != nil {
			t.Fatal(err)
		}
		list, _ := s.ListImageHints(ctx, "shop")
		if len(list) != 2 || list[1].Ref != "acme/web:2.5.13" || list[1].Patch != "" || list[1].Minor != "2.6.1" {
			t.Errorf("hints = %+v, want web replaced", list)
		}
	})

	t.Run("an app that doesn't exist is ErrNotFound", func(t *testing.T) {
		if err := s.UpsertImageHint(ctx, ImageHint{AppID: "ghost", Service: "web", Ref: "acme/web:1.0.0", Patch: "1.0.1"}); !errors.Is(err, ErrNotFound) {
			t.Errorf("UpsertImageHint(ghost) = %v, want ErrNotFound", err)
		}
	})

	t.Run("delete, and deleting what isn't there", func(t *testing.T) {
		if err := s.DeleteImageHint(ctx, "shop", "db"); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteImageHint(ctx, "shop", "db"); err != nil {
			t.Errorf("second delete = %v, want nil", err)
		}
		if list, _ := s.ListImageHints(ctx, "shop"); len(list) != 1 {
			t.Errorf("hints of shop = %+v, want one", list)
		}
	})

	t.Run("deleted with the app", func(t *testing.T) {
		if err := s.DeleteApp(ctx, "blog"); err != nil {
			t.Fatal(err)
		}
		if list, err := s.ListImageHints(ctx, "blog"); err != nil || len(list) != 0 {
			t.Errorf("hints after DeleteApp = %+v, %v", list, err)
		}
	})
}

func TestDeploymentImageUpdate(t *testing.T) {
	ctx := context.Background()
	s := storeWithApp(t)
	rec, err := s.CreateDeployment(ctx, "whoami", newDeployment("d9"), nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.ImageUpdate != nil {
		t.Fatalf("a new record has an image update %+v", rec.ImageUpdate)
	}
	update := &app.ImageUpdate{Services: []app.ImageUpdateService{
		{Service: "web", From: "r/x@sha256:1", To: "r/x@sha256:2", Ref: "r/x:1.0.1", Kind: ImageKindPatch, FixesCritical: 2, FixesHigh: 1},
		{Service: "db", From: "r/y@sha256:3", To: "r/y@sha256:4", Ref: "r/y:17", Kind: ImageKindTag},
	}}
	if err := s.SetDeploymentImageUpdate(ctx, "d9", update); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetDeployment(ctx, "d9")
	if err != nil || !reflect.DeepEqual(got.ImageUpdate, update) {
		t.Fatalf("GetDeployment image update = %+v, %v; want %+v", got.ImageUpdate, err, update)
	}
	if list, err := s.ListDeployments(ctx, "whoami", 0); err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].ImageUpdate, update) {
		t.Errorf("ListDeployments = %+v, %v; want the image update read in a list too", list, err)
	}
	// An update of the deployment's status keeps it.
	if upd, err := s.UpdateDeployment(ctx, "d9", DeploymentUpdate{Status: StatusRunning, JobVersion: new(uint64(1))}); err != nil || !reflect.DeepEqual(upd.ImageUpdate, update) {
		t.Errorf("after a status update: %+v, %v; want it kept", upd.ImageUpdate, err)
	}
	if err := s.SetDeploymentImageUpdate(ctx, "d9", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetDeployment(ctx, "d9"); got.ImageUpdate != nil {
		t.Errorf("after clearing: %+v", got.ImageUpdate)
	}
	if err := s.SetDeploymentImageUpdate(ctx, "nope", update); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deployment that doesn't exist = %v, want ErrNotFound", err)
	}
}

// Migration 0053 adds the tables and the column, and widens scan_runs' trigger
// without losing a run, its indexes or the rows' content.
func TestUpgradeTo0053(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db := testDB(t, dir)
	if _, err := migrate(ctx, db, migrationsUpTo(t, 52)); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const at = "2026-11-01T10:00:00.000000000Z"
	exec(`INSERT INTO apps (id, schema_version, document, created_at, updated_at, app_name) VALUES ('shop', 1, '{}', ?, ?, 'shop')`, at, at)
	exec(`INSERT INTO deployments (id, app_id, trigger, digests, status, job_version, warnings, error, created_at, updated_at)
	      VALUES ('old-1', 'shop', 'manual', '{}', 'healthy', 0, '[]', '', ?, ?)`, at, at)
	exec(`INSERT INTO scan_runs (id, image, trigger, source, status, reason, scanner, db_built, created_at, started_at, ended_at)
	      VALUES ('r1', 'a@sha256:1', 'daily', 'registry', 'ok', 'fine', '0.117.0', ?, ?, ?, ?)`, at, at, at, at)
	exec(`INSERT INTO scan_runs (id, image, trigger, source, status, created_at) VALUES ('r2', '', 'install', 'database', 'failed', ?)`, at)
	if _, err := db.ExecContext(ctx, `INSERT INTO scan_runs (id, image, trigger, source, status, created_at) VALUES ('rx', 'b', 'candidate', 'registry', 'queued', ?)`, at); err == nil {
		t.Fatal("scan_runs accepted the trigger 'candidate' before 0053")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("Open (upgrade): %v", err)
	}
	t.Cleanup(func() { s.Close() })

	runs, err := s.ListScanRuns(ctx, 0)
	if err != nil || len(runs) != 2 {
		t.Fatalf("scan runs after the upgrade = %+v, %v; want both", runs, err)
	}
	r1, err := s.GetScanRun(ctx, "r1")
	if err != nil || r1.Image != "a@sha256:1" || r1.Trigger != "daily" || r1.Status != ScanOK || r1.Reason != "fine" || r1.Scanner != "0.117.0" || r1.EndedAt.IsZero() {
		t.Errorf("run r1 = %+v, %v", r1, err)
	}
	queued, created, err := s.QueueScanRun(ctx, ScanRun{ID: "r3", Image: "c@sha256:3", Trigger: ScanTriggerCandidate, Source: ScanSourceRegistry})
	if err != nil || !created || queued.Trigger != ScanTriggerCandidate {
		t.Fatalf("QueueScanRun(candidate) = %+v, %v, %v", queued, created, err)
	}
	var names []string
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'scan_runs' AND name LIKE 'scan_runs_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if !reflect.DeepEqual(names, []string{"scan_runs_image", "scan_runs_status"}) {
		t.Errorf("scan_runs indexes = %v, want both put back", names)
	}

	old, err := s.GetDeployment(ctx, "old-1")
	if err != nil || old.ImageUpdate != nil {
		t.Errorf("an old deployment = %+v, %v; want no image update", old.ImageUpdate, err)
	}
	if err := s.SaveImageUpdateSettings(ctx, ImageUpdateSettings{AppID: "shop", Auto: ImageAutoTag}); err != nil {
		t.Errorf("settings after the upgrade: %v", err)
	}
	if err := s.UpsertImageCandidate(ctx, ImageCandidate{AppID: "shop", Service: "web", Kind: ImageKindTag, Current: "a@sha256:1", Ref: "a:1", Image: "a@sha256:2"}); err != nil {
		t.Errorf("candidate after the upgrade: %v", err)
	}
}

func TestSevereFindings(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	at := time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)
	if err := s.SaveScanResult(ctx, scanImageA, mkResult(
		mkFinding("0001", "zlib", vulns.Critical, "1.2.12-r2"),
		mkFinding("0002", "busybox", vulns.High),
		mkFinding("0003", "openssl", vulns.Medium, "3.0.8"),
		mkFinding("0004", "curl", vulns.Low)), true, at); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveScanResult(ctx, scanImageB, mkResult(mkFinding("0005", "bash", vulns.Medium)), true, at); err != nil {
		t.Fatal(err)
	}
	got, err := s.SevereFindings(ctx, []string{scanImageA, scanImageB, "never@sha256:scanned"})
	if err != nil {
		t.Fatal(err)
	}
	var pkgs []string
	for _, f := range got[scanImageA] {
		pkgs = append(pkgs, f.Package)
	}
	if !reflect.DeepEqual(pkgs, []string{"zlib", "busybox"}) {
		t.Errorf("severe findings of A = %v, want zlib (critical, fixable) then busybox (high, not fixable)", pkgs)
	}
	if _, ok := got[scanImageB]; ok || len(got) != 1 {
		t.Errorf("only images with a critical or high finding are present: %v", got)
	}
	if empty, err := s.SevereFindings(ctx, nil); err != nil || len(empty) != 0 {
		t.Errorf("SevereFindings(nil) = %v, %v", empty, err)
	}
}
