package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAPITokens(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC)
	token := func(id, name, hash string, created time.Time) APITokenRecord {
		return APITokenRecord{ID: id, PersonID: "p1", Name: name, Hash: hash, CreatedAt: created}
	}

	t.Run("create and get by hash", func(t *testing.T) {
		s := openTestStoreWithPerson(t)
		exp := t0.Add(24 * time.Hour)
		want := token("id1", "ci", "h1", t0)
		want.ExpiresAt = &exp
		if err := s.CreateAPIToken(ctx, want, t0); err != nil {
			t.Fatalf("CreateAPIToken: %v", err)
		}
		got, err := s.GetAPITokenByHash(ctx, "h1")
		if err != nil || got.ID != "id1" || got.Name != "ci" || got.LastUsedAt != nil || got.RevokedAt != nil ||
			got.ExpiresAt == nil || !got.ExpiresAt.Equal(exp) {
			t.Errorf("GetAPITokenByHash = %+v, %v", got, err)
		}
		if _, err := s.GetAPITokenByHash(ctx, "nope"); !errors.Is(err, ErrNotFound) {
			t.Errorf("GetAPITokenByHash(nope) = %v, want ErrNotFound", err)
		}
	})

	t.Run("the name is unique among active tokens only", func(t *testing.T) {
		s := openTestStoreWithPerson(t)
		exp := t0.Add(time.Hour)
		expiring := token("id1", "ci", "h1", t0)
		expiring.ExpiresAt = &exp
		if err := s.CreateAPIToken(ctx, expiring, t0); err != nil {
			t.Fatal(err)
		}
		// Active: refused.
		if err := s.CreateAPIToken(ctx, token("id2", "ci", "h2", t0), t0); !errors.Is(err, ErrAlreadyExists) {
			t.Fatalf("same name while active = %v, want ErrAlreadyExists", err)
		}
		// Expired by then: allowed.
		after := t0.Add(2 * time.Hour)
		if err := s.CreateAPIToken(ctx, token("id2", "ci", "h2", after), after); err != nil {
			t.Fatalf("same name after expiry: %v", err)
		}
		// The new one is active again; revoke it, and the name is free.
		if err := s.CreateAPIToken(ctx, token("id3", "ci", "h3", after), after); !errors.Is(err, ErrAlreadyExists) {
			t.Fatalf("third active = %v, want ErrAlreadyExists", err)
		}
		if _, err := s.RevokeAPIToken(ctx, "p1", "id2", after); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateAPIToken(ctx, token("id3", "ci", "h3", after), after); err != nil {
			t.Fatalf("same name after revoke: %v", err)
		}
		// A different name was never in the way.
		if err := s.CreateAPIToken(ctx, token("id4", "other", "h4", after), after); err != nil {
			t.Fatalf("different name: %v", err)
		}
	})

	t.Run("the hash is unique", func(t *testing.T) {
		s := openTestStoreWithPerson(t)
		if err := s.CreateAPIToken(ctx, token("id1", "a", "same", t0), t0); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateAPIToken(ctx, token("id2", "b", "same", t0), t0); err == nil {
			t.Error("a second token with the same hash was accepted")
		}
	})

	t.Run("list is newest first", func(t *testing.T) {
		s := openTestStoreWithPerson(t)
		// Same created_at for the last two: rowid breaks the tie.
		for i, r := range []APITokenRecord{
			token("id1", "a", "h1", t0),
			token("id2", "b", "h2", t0.Add(time.Minute)),
			token("id3", "c", "h3", t0.Add(time.Minute)),
		} {
			if err := s.CreateAPIToken(ctx, r, t0); err != nil {
				t.Fatalf("create #%d: %v", i, err)
			}
		}
		got, err := s.ListAPITokens(ctx, "p1")
		if err != nil {
			t.Fatalf("ListAPITokens: %v", err)
		}
		var ids []string
		for _, r := range got {
			ids = append(ids, r.ID)
		}
		if len(ids) != 3 || ids[0] != "id3" || ids[1] != "id2" || ids[2] != "id1" {
			t.Errorf("list order = %v, want [id3 id2 id1]", ids)
		}
	})

	t.Run("revoke twice, and an unknown ID", func(t *testing.T) {
		s := openTestStoreWithPerson(t)
		if err := s.CreateAPIToken(ctx, token("id1", "a", "h1", t0), t0); err != nil {
			t.Fatal(err)
		}
		first := t0.Add(time.Minute)
		if name, err := s.RevokeAPIToken(ctx, "p1", "id1", first); err != nil || name != "a" {
			t.Fatalf("revoke = %q, %v; want the name \"a\"", name, err)
		}
		if _, err := s.RevokeAPIToken(ctx, "p1", "id1", first.Add(time.Hour)); err != nil {
			t.Fatalf("second revoke: %v", err)
		}
		got, _ := s.GetAPITokenByHash(ctx, "h1")
		if got.RevokedAt == nil || !got.RevokedAt.Equal(first) {
			t.Errorf("RevokedAt = %v after two revokes, want the first time %v", got.RevokedAt, first)
		}
		if _, err := s.RevokeAPIToken(ctx, "p1", "nope", first); !errors.Is(err, ErrNotFound) {
			t.Errorf("revoke unknown = %v, want ErrNotFound", err)
		}
	})

	t.Run("touch and find the active token by name", func(t *testing.T) {
		s := openTestStoreWithPerson(t)
		if err := s.CreateAPIToken(ctx, token("id1", "a", "h1", t0), t0); err != nil {
			t.Fatal(err)
		}
		used := t0.Add(time.Minute)
		if err := s.TouchAPIToken(ctx, "id1", used); err != nil {
			t.Fatalf("touch: %v", err)
		}
		got, err := s.ActiveAPITokenByName(ctx, "p1", "a", used)
		if err != nil || got.LastUsedAt == nil || !got.LastUsedAt.Equal(used) {
			t.Fatalf("ActiveAPITokenByName = %+v, %v", got, err)
		}
		if _, err := s.RevokeAPIToken(ctx, "p1", "id1", used); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ActiveAPITokenByName(ctx, "p1", "a", used); !errors.Is(err, ErrNotFound) {
			t.Errorf("ActiveAPITokenByName after revoke = %v, want ErrNotFound", err)
		}
	})
}

// Migration 0057 adds the environment a deploy token may be limited to: a token stored before it
// reads back with none (every environment), and one made after it keeps its environment.
func TestUpgradeTo0057(t *testing.T) {
	ctx := context.Background()
	const at = "2026-12-01T10:00:00.000000000Z"
	db := testDB(t, t.TempDir())
	if _, err := migrate(ctx, db, migrationsUpTo(t, 56)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO people (id, email, org_role, state, created_at) VALUES ('p1', 'you@example.com', 'owner', 'active', '` + at + `')`,
		`INSERT INTO api_tokens (id, person_id, name, token_hash, created_at, scope_project, scope_app) VALUES
			('t1', 'p1', 'full', 'h1', '` + at + `', NULL, NULL), ('t2', 'p1', 'ci', 'h2', '` + at + `', 'default', 'web')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := migrate(ctx, db, testMigrations(t)); err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db, nowFn: time.Now}
	for hash, want := range map[string]APITokenRecord{
		"h1": {ScopeProject: "", ScopeApp: "", ScopeEnvironment: ""},
		"h2": {ScopeProject: "default", ScopeApp: "web", ScopeEnvironment: ""},
	} {
		got, err := s.GetAPITokenByHash(ctx, hash)
		if err != nil || got.ScopeProject != want.ScopeProject || got.ScopeApp != want.ScopeApp || got.ScopeEnvironment != want.ScopeEnvironment {
			t.Errorf("token %s = %+v, %v; want its scope kept and no environment", hash, got, err)
		}
	}

	created := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	rec := APITokenRecord{ID: "t3", PersonID: "p1", Name: "stg", Hash: "h3", CreatedAt: created, ScopeProject: "shop", ScopeEnvironment: "staging"}
	if err := s.CreateAPIToken(ctx, rec, created); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetAPITokenByHash(ctx, "h3")
	if err != nil || got.ScopeProject != "shop" || got.ScopeApp != "" || got.ScopeEnvironment != "staging" {
		t.Errorf("project token = %+v, %v; want shop, no app, staging", got, err)
	}
}
