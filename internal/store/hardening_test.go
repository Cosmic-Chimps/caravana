package store

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/cosmic-chimps/caravana/internal/app/apptest"
)

func TestAppHardening(t *testing.T) {
	ctx := context.Background()
	s := storeWithApp(t)

	t.Run("a new app is hardened", func(t *testing.T) {
		if on, err := s.AppHardened(ctx, "whoami"); err != nil || !on {
			t.Errorf("AppHardened(whoami) = %v, %v; want true", on, err)
		}
		// An app that doesn't exist yet reads as hardened: a first deploy asks before the app is stored.
		if on, err := s.AppHardened(ctx, "ghost"); err != nil || !on {
			t.Errorf("AppHardened(ghost) = %v, %v; want true", on, err)
		}
	})

	t.Run("turn it off and on", func(t *testing.T) {
		if changed, err := s.SetAppHardened(ctx, "whoami", true); err != nil || changed {
			t.Errorf("turning on a hardened app = %v, %v; want unchanged", changed, err)
		}
		if changed, err := s.SetAppHardened(ctx, "whoami", false); err != nil || !changed {
			t.Errorf("turning off = %v, %v; want changed", changed, err)
		}
		if on, _ := s.AppHardened(ctx, "whoami"); on {
			t.Error("AppHardened after turning off = true")
		}
		if changed, err := s.SetAppHardened(ctx, "whoami", false); err != nil || changed {
			t.Errorf("turning off again = %v, %v; want unchanged", changed, err)
		}
		if changed, err := s.SetAppHardened(ctx, "whoami", true); err != nil || !changed {
			t.Errorf("turning on = %v, %v; want changed", changed, err)
		}
		if on, _ := s.AppHardened(ctx, "whoami"); !on {
			t.Error("AppHardened after turning on = false")
		}
	})

	t.Run("an app that doesn't exist is ErrNotFound", func(t *testing.T) {
		for _, on := range []bool{true, false} {
			if _, err := s.SetAppHardened(ctx, "ghost", on); !errors.Is(err, ErrNotFound) {
				t.Errorf("SetAppHardened(ghost, %v) = %v, want ErrNotFound", on, err)
			}
		}
	})

	t.Run("deleting the app deletes its row", func(t *testing.T) {
		if _, err := s.SetAppHardened(ctx, "whoami", false); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteApp(ctx, "whoami"); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM app_docker_defaults`).Scan(&n); err != nil || n != 0 {
			t.Errorf("rows left after the delete = %d, %v; want 0", n, err)
		}
		// Made again, the app is hardened: the earlier setting went with it.
		if _, err := s.SaveApp(ctx, apptest.Whoami().App, nil); err != nil {
			t.Fatal(err)
		}
		if on, err := s.AppHardened(ctx, "whoami"); err != nil || !on {
			t.Errorf("AppHardened after making it again = %v, %v; want true", on, err)
		}
	})
}

// A store from before feature 067: the apps that exist when 0056 runs keep Docker's defaults, and an app made
// after it is hardened.
func TestMigration0056OnAStoreWith0055Data(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	old := fstest.MapFS{}
	all := testMigrations(t)
	files, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasPrefix(f, "0056_") {
			continue
		}
		b, err := fs.ReadFile(all, f)
		if err != nil {
			t.Fatal(err)
		}
		old[f] = &fstest.MapFile{Data: b}
	}
	db, err := openDB(filepath.Join(dir, dbFile))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := migrate(ctx, db, old); err != nil || n != len(old) {
		t.Fatalf("migrate to 0055 = %d, %v; want %d", n, err, len(old))
	}
	for _, id := range []string{"blog", "shop"} {
		a := apptest.Whoami().App
		a.ID = id
		doc, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO apps (id, schema_version, document, created_at, updated_at, app_name)
			VALUES (?, ?, ?, '2026-10-01T09:00:00Z', '2026-10-01T09:00:00Z', ?)`, id, appSchemaVersion, string(doc), id); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("Open on a 0055 store: %v", err)
	}
	defer s.Close()
	if s.MigrationsApplied() != 1 {
		t.Errorf("MigrationsApplied = %d, want only 0056", s.MigrationsApplied())
	}
	for _, id := range []string{"blog", "shop"} {
		if on, err := s.AppHardened(ctx, id); err != nil || on {
			t.Errorf("AppHardened(%s) = %v, %v; want false: it existed before hardening", id, on, err)
		}
	}
	if _, err := s.SaveApp(ctx, apptest.Whoami().App, nil); err != nil {
		t.Fatal(err)
	}
	if on, err := s.AppHardened(ctx, "whoami"); err != nil || !on {
		t.Errorf("AppHardened(whoami) = %v, %v; want true: it was made after hardening", on, err)
	}
	if changed, err := s.SetAppHardened(ctx, "blog", true); err != nil || !changed {
		t.Errorf("turning blog on = %v, %v; want changed", changed, err)
	}
}

// A deployment says whether it ran hardened, and the translator, the export and a schedule's run read it back.
func TestDeploymentRecordsHardened(t *testing.T) {
	ctx := context.Background()
	s := storeWithApp(t)
	for id, hardened := range map[string]bool{"d-hardened": true, "d-docker": false} {
		d := newDeployment(id)
		d.Hardened = hardened
		rec, err := s.CreateDeployment(ctx, "whoami", d, nil, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if rec.Deployment.Hardened != hardened {
			t.Errorf("%s: created with Hardened %v, read %v", id, hardened, rec.Deployment.Hardened)
		}
		if got, err := s.GetDeployment(ctx, id); err != nil || got.Deployment.Hardened != hardened {
			t.Errorf("%s: GetDeployment Hardened = %v, %v; want %v", id, got.Deployment.Hardened, err, hardened)
		}
	}
	list, err := s.ListDeployments(ctx, "whoami", 0)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListDeployments = %d, %v", len(list), err)
	}
	for _, rec := range list {
		if want := rec.Deployment.ID == "d-hardened"; rec.Deployment.Hardened != want {
			t.Errorf("%s listed with Hardened %v", rec.Deployment.ID, rec.Deployment.Hardened)
		}
	}
}
