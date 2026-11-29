package store

import (
	"context"
	"reflect"
	"testing"
)

// Markers are written with an update, kept by one that names none, and are nil
// until Nomad accepted the job.
func TestDeploymentMarkers(t *testing.T) {
	ctx := context.Background()
	s := storeWithApp(t)

	rec, err := s.CreateDeployment(ctx, "whoami", newDeployment("d2"), nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Markers != nil {
		t.Fatalf("a new record has markers %v, want nil", rec.Markers)
	}
	if services, known := rec.Replaced(); known || services != nil {
		t.Errorf("Replaced() = %v, %v; want unknown", services, known)
	}

	markers := map[string]string{"web": "d2", "worker": "d1", "db": "d2"}
	upd, err := s.UpdateDeployment(ctx, "d2", DeploymentUpdate{Status: StatusRunning, JobVersion: new(uint64(3)), Markers: markers})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(upd.Markers, markers) {
		t.Errorf("markers after the update = %v, want %v", upd.Markers, markers)
	}
	if services, known := upd.Replaced(); !known || !reflect.DeepEqual(services, []string{"db", "web"}) {
		t.Errorf("Replaced() = %v, %v; want [db web] known", services, known)
	}

	// An update that names no markers keeps them.
	kept, err := s.UpdateDeployment(ctx, "d2", DeploymentUpdate{Status: StatusHealthy})
	if err != nil || !reflect.DeepEqual(kept.Markers, markers) {
		t.Errorf("markers after another update = %v, %v; want %v kept", kept.Markers, err, markers)
	}
	got, err := s.GetDeployment(ctx, "d2")
	if err != nil || !reflect.DeepEqual(got.Markers, markers) {
		t.Errorf("GetDeployment markers = %v, %v", got.Markers, err)
	}
	list, err := s.ListDeployments(ctx, "whoami", 0)
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].Markers, markers) {
		t.Errorf("ListDeployments = %+v, %v; want the markers read in a list too", list, err)
	}
}

// A deployment that replaced nothing: every marker is an earlier deployment's.
func TestDeploymentReplacedNothing(t *testing.T) {
	rec := DeploymentRecord{Markers: map[string]string{"web": "d1", "db": "d1"}}
	rec.Deployment.ID = "d2"
	if services, known := rec.Replaced(); !known || services == nil || len(services) != 0 {
		t.Errorf("Replaced() = %#v, %v; want an empty, known list", services, known)
	}
}

// Migration 0052 adds the column: rows from before read as having no markers.
func TestUpgradeTo0052(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db := testDB(t, dir)
	if _, err := migrate(ctx, db, migrationsUpTo(t, 51)); err != nil {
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
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("Open = %v", err)
	}
	defer st.Close()
	rec, err := st.GetDeployment(ctx, "old-1")
	if err != nil || rec.Markers != nil || rec.Status != StatusHealthy || rec.JobVersion == nil {
		t.Fatalf("an old record = %+v, %v; want it read with no markers", rec, err)
	}
	if _, known := rec.Replaced(); known {
		t.Error("an old record says what it replaced")
	}
}
