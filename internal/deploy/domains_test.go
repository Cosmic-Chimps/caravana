package deploy

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestTraefikVariablePath(t *testing.T) {
	if !nomadPath.MatchString(TraefikVariablePath) {
		t.Errorf("%q is not a legal Nomad variable path", TraefikVariablePath)
	}
}

func TestTeamPasswordHash(t *testing.T) {
	const pw = "s3cret-sentinel-023-password"
	h, err := TeamPasswordHash(pw)
	if err != nil {
		t.Fatalf("TeamPasswordHash() = %v", err)
	}
	if strings.Contains(h, pw) {
		t.Error("the hash contains the password")
	}
	if !strings.HasPrefix(h, "$2a$10$") && !strings.HasPrefix(h, "$2b$10$") {
		t.Errorf("hash %q is not bcrypt at cost 10", h)
	}
	if !CheckTeamPassword(h, pw) {
		t.Error("CheckTeamPassword() = false for the right password")
	}
	if CheckTeamPassword(h, pw+"x") || CheckTeamPassword(h, "") || CheckTeamPassword("not a hash", pw) {
		t.Error("CheckTeamPassword() = true for a wrong password or a bad hash")
	}
	h2, _ := TeamPasswordHash(pw)
	if h == h2 {
		t.Error("two hashes of one password are equal; bcrypt must salt")
	}
	if got := TeamLine(h); got != "team:"+h {
		t.Errorf("TeamLine() = %q", got)
	}
}

func TestSyncTeamPasswords(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)

	t.Run("no entries leaves a marker", func(t *testing.T) {
		if err := d.SyncTeamPasswords(ctx, nil); err != nil {
			t.Fatalf("SyncTeamPasswords(nil) = %v", err)
		}
		got := nomad.Variable(TraefikVariablePath)
		if !reflect.DeepEqual(got, map[string]string{"CARAVANA_TEAM": "none"}) {
			t.Errorf("variable = %v, want the marker only", got)
		}
	})

	t.Run("one item per middleware", func(t *testing.T) {
		entries := map[string]string{"shop-web-1a2b3c4d-auth": "team:$2a$10$aaa", "shop-web-5e6f7a8b-auth": "team:$2a$10$bbb"}
		if err := d.SyncTeamPasswords(ctx, entries); err != nil {
			t.Fatal(err)
		}
		if got := nomad.Variable(TraefikVariablePath); !reflect.DeepEqual(got, entries) {
			t.Errorf("variable = %v, want %v", got, entries)
		}
	})

	t.Run("a second sync replaces, it does not merge", func(t *testing.T) {
		want := map[string]string{"shop-web-5e6f7a8b-auth": "team:$2a$10$ccc"}
		if err := d.SyncTeamPasswords(ctx, want); err != nil {
			t.Fatal(err)
		}
		if got := nomad.Variable(TraefikVariablePath); !reflect.DeepEqual(got, want) {
			t.Errorf("variable = %v, want %v", got, want)
		}
		if err := d.SyncTeamPasswords(ctx, nil); err != nil {
			t.Fatal(err)
		}
		if got := nomad.Variable(TraefikVariablePath); len(got) != 1 || got["CARAVANA_TEAM"] == "" {
			t.Errorf("variable = %v, want the marker again", got)
		}
	})

	t.Run("a Nomad refusal is an error", func(t *testing.T) {
		nomad.FailVariables(403)
		defer nomad.FailVariables(0)
		if err := d.SyncTeamPasswords(ctx, map[string]string{"x-auth": "team:y"}); err == nil {
			t.Error("SyncTeamPasswords() = nil with variables refused")
		}
	})
}

func TestOrderCertificates(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)

	t.Run("makes the variable when there is none", func(t *testing.T) {
		if err := d.OrderCertificates(ctx); err != nil {
			t.Fatal(err)
		}
		got := nomad.Variable(TraefikVariablePath)
		if !strings.HasPrefix(got[OrderItem], "order:$2") || len(got) != 1 {
			t.Errorf("variable = %v, want one htpasswd line", got)
		}
	})

	t.Run("a new value every time, the other items kept", func(t *testing.T) {
		nomad.SetVariable(TraefikVariablePath, map[string]string{"shop-web-1a2b3c4d-auth": "team:$2a$10$aaa"})
		if err := d.OrderCertificates(ctx); err != nil {
			t.Fatal(err)
		}
		first := nomad.Variable(TraefikVariablePath)
		if first["shop-web-1a2b3c4d-auth"] != "team:$2a$10$aaa" || first[OrderItem] == "" {
			t.Fatalf("variable = %v", first)
		}
		if err := d.OrderCertificates(ctx); err != nil {
			t.Fatal(err)
		}
		second := nomad.Variable(TraefikVariablePath)
		if second[OrderItem] == first[OrderItem] || second["shop-web-1a2b3c4d-auth"] != first["shop-web-1a2b3c4d-auth"] {
			t.Errorf("second = %v, first = %v", second, first)
		}
	})

	t.Run("a Team-only sync keeps the item", func(t *testing.T) {
		before := nomad.Variable(TraefikVariablePath)[OrderItem]
		want := map[string]string{"shop-web-5e6f7a8b-auth": "team:$2a$10$ccc"}
		if err := d.SyncTeamPasswords(ctx, want); err != nil {
			t.Fatal(err)
		}
		got := nomad.Variable(TraefikVariablePath)
		if got[OrderItem] != before || got["shop-web-5e6f7a8b-auth"] != "team:$2a$10$ccc" || got["shop-web-1a2b3c4d-auth"] != "" {
			t.Errorf("variable = %v", got)
		}
		if err := d.SyncTeamPasswords(ctx, nil); err != nil {
			t.Fatal(err)
		}
		if got := nomad.Variable(TraefikVariablePath); got[OrderItem] != before || len(got) != 1 {
			t.Errorf("variable = %v, want the order item alone", got)
		}
	})

	t.Run("a Nomad refusal is an error", func(t *testing.T) {
		nomad.FailVariables(403)
		defer nomad.FailVariables(0)
		if err := d.OrderCertificates(ctx); err == nil {
			t.Error("OrderCertificates() = nil with variables refused")
		}
	})
}
