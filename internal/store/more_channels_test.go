package store

import (
	"context"
	"testing"
	"time"
)

// Migration 0050 lets a channel be of kind teams, mattermost, gotify or pushover. It rebuilds the
// channels table with foreign keys off, so the deliveries that reference it (ON DELETE CASCADE) are
// not touched, not even one whose channel is gone, which a store from before foreign keys were
// enforced may hold.
func TestUpgradeTo0050(t *testing.T) {
	ctx := context.Background()
	db := testDB(t, t.TempDir())
	if _, err := migrate(ctx, db, migrationsUpTo(t, 49)); err != nil {
		t.Fatal(err)
	}
	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	const at = "2026-11-01T10:00:00.000000000Z"
	for _, c := range []struct{ id, kind, settings string }{
		{"nch_a", "ntfy", "{}"},
		{"nch_b", "telegram", `{"telegram":{"chatId":"-100"}}`},
	} {
		mustExec(`INSERT INTO notification_channels (id, kind, name, address, events, paused, created_at, updated_at, settings)
			VALUES (?, ?, ?, 'x', '["problems"]', 1, ?, ?, ?)`, c.id, c.kind, "channel "+c.id, at, at, c.settings)
		for _, d := range []string{"1", "2"} {
			mustExec(`INSERT INTO notification_deliveries (id, channel_id, event_type, title, payload, status, attempts, next_at, error, created_at, finished_at)
				VALUES (?, ?, 'test', 'Test', '{}', 'failed', 3, ?, 'boom', ?, ?)`, "ndl_"+c.id+d, c.id, at, at, at)
		}
	}
	// A delivery whose channel was deleted before foreign keys were enforced.
	mustExec("PRAGMA foreign_keys = OFF")
	mustExec(`INSERT INTO notification_deliveries (id, channel_id, event_type, title, payload, status, attempts, next_at, error, created_at, finished_at)
		VALUES ('ndl_orphan', 'nch_gone', 'test', 'Test', '{}', 'failed', 3, ?, 'boom', ?, ?)`, at, at, at)
	mustExec("PRAGMA foreign_keys = ON")

	if _, err := migrate(ctx, db, testMigrations(t)); err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db, nowFn: time.Now}

	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM notification_deliveries").Scan(&n); err != nil || n != 5 {
		t.Fatalf("deliveries after the migration = %d, %v; want all 5, the orphan too", n, err)
	}
	c, err := s.GetNotificationChannel(ctx, "nch_b")
	if err != nil || c.Kind != "telegram" || c.Name != "channel nch_b" || !c.Paused || string(c.Settings) != `{"telegram":{"chatId":"-100"}}` || len(c.Events) != 1 {
		t.Errorf("channel = %+v, %v; want every column kept, settings too", c, err)
	}
	// The deliveries still reference the channels table by name.
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_foreign_key_list('notification_deliveries') WHERE "table" = 'notification_channels'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("deliveries' reference to notification_channels = %d, %v; want 1", n, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name LIKE 'notification_channels_new%'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("leftover tables = %d, %v; want none", n, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name IN ('deliveries_due', 'deliveries_by_channel')`).Scan(&n); err != nil || n != 2 {
		t.Errorf("indexes = %d, %v; want both kept", n, err)
	}

	// The new kinds are allowed, with settings that read back.
	now := time.Now().UTC()
	for _, kind := range []string{"teams", "mattermost", "gotify", "pushover"} {
		row := NotificationChannel{ID: "nch_" + kind, Kind: kind, Name: kind, Address: "x", Events: []string{"problems"},
			Settings: []byte(`{"k":"v"}`), CreatedAt: now, UpdatedAt: now}
		if err := s.SaveNotificationChannel(ctx, row); err != nil {
			t.Fatalf("save a %s channel: %v", kind, err)
		}
		if got, err := s.GetNotificationChannel(ctx, row.ID); err != nil || string(got.Settings) != `{"k":"v"}` {
			t.Errorf("%s channel = %+v, %v; want its settings back", kind, got, err)
		}
	}
	if err := s.SaveNotificationChannel(ctx, NotificationChannel{ID: "nch_x", Kind: "carrier-pigeon", Name: "x", Address: "x", Events: []string{"problems"}, CreatedAt: now, UpdatedAt: now}); err == nil {
		t.Error("an unknown kind was saved")
	}
	// Deleting a channel still takes its deliveries, and only its own.
	if err := s.DeleteNotificationChannel(ctx, "nch_a"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM notification_deliveries").Scan(&n); err != nil || n != 3 {
		t.Errorf("deliveries after deleting a channel = %d, %v; want its 2 gone and the other 3 kept", n, err)
	}
}
