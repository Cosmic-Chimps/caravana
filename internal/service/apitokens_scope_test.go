package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
)

func TestScopedAPIToken(t *testing.T) {
	ctx := context.Background()
	newEnvWithShop := func(t *testing.T) *authEnv {
		t.Helper()
		e := newAuthEnvWithAdmin(t)
		if _, err := e.store.InsertProject(ctx, "shop", "Shop"); err != nil {
			t.Fatal(err)
		}
		return e
	}
	scope := TokenScope{Project: "shop", App: "web"}

	t.Run("create, check and list", func(t *testing.T) {
		e := newEnvWithShop(t)
		created, err := e.auth.CreateScopedAPIToken(ctx, e.owner, "shop-web-ci", nil, &scope)
		if err != nil {
			t.Fatalf("CreateScopedAPIToken: %v", err)
		}
		if created.Info.Scope == nil || *created.Info.Scope != scope {
			t.Errorf("Info.Scope = %+v, want %+v", created.Info.Scope, scope)
		}
		got, err := e.auth.CheckAPIToken(ctx, created.Token)
		if err != nil || got.Scope == nil || *got.Scope != scope || got.TokenName != "shop-web-ci" || got.PersonID != e.owner || !got.Owner() {
			t.Errorf("CheckAPIToken = %+v, %v; want the owner with scope %+v and the token's name", got, err, scope)
		}
		full, _ := e.auth.CreateAPIToken(ctx, e.owner, "everything", nil)
		if got, err := e.auth.CheckAPIToken(ctx, full.Token); err != nil || got.Scope != nil || got.TokenName != "everything" {
			t.Errorf("CheckAPIToken(full) = %+v, %v; want nil scope", got, err)
		}
		list, err := e.auth.ListAPITokens(ctx, e.owner)
		if err != nil || len(list) != 2 || list[0].Scope != nil || list[1].Scope == nil || list[1].Scope.App != "web" {
			t.Errorf("ListAPITokens = %+v, %v", list, err)
		}
		if got := scope.Describe(); got != "this token can only deploy app web of project shop" {
			t.Errorf("Describe = %q", got)
		}
	})

	t.Run("the app need not exist, the project must", func(t *testing.T) {
		e := newEnvWithShop(t)
		if _, err := e.auth.CreateScopedAPIToken(ctx, e.owner, "ok", nil, &TokenScope{Project: "shop", App: "nothing-yet"}); err != nil {
			t.Errorf("an app that doesn't exist = %v, want ok", err)
		}
		tests := []struct {
			name  string
			scope TokenScope
			field string
		}{
			{"unknown project", TokenScope{Project: "nope", App: "web"}, "scope.project"},
			{"bad project name", TokenScope{Project: "Shop", App: "web"}, "scope.project"},
			{"empty project", TokenScope{App: "web"}, "scope.project"},
			{"bad app name", TokenScope{Project: "shop", App: "a--b"}, "scope.app"},
			{"uppercase app", TokenScope{Project: "shop", App: "Web"}, "scope.app"},
			{"bad environment name", TokenScope{Project: "shop", Environment: "Staging"}, "scope.environment"},
			{"unknown environment", TokenScope{Project: "shop", Environment: "qa"}, "scope.environment"},
			{"preview environment", TokenScope{Project: "shop", Environment: "pr-1"}, "scope.environment"},
		}
		for i, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, err := e.auth.CreateScopedAPIToken(ctx, e.owner, "bad-"+string(rune('a'+i)), nil, &tt.scope)
				var fe *app.FieldError
				if !errors.As(err, &fe) || fe.Field != tt.field {
					t.Errorf("error = %v, want a FieldError on %s", err, tt.field)
				}
			})
		}
		if got, _ := e.store.ListAPITokens(ctx, e.owner); len(got) != 1 {
			t.Errorf("%d tokens stored, want only the one that was fine", len(got))
		}
	})

	t.Run("a project token, with or without an environment", func(t *testing.T) {
		e := newEnvWithShop(t)
		if _, err := e.store.InsertEnvironment(ctx, "shop", "staging"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.InsertEnvironment(ctx, "shop", "pr-1"); err != nil {
			t.Fatal(err)
		}
		for i, sc := range []TokenScope{{Project: "shop"}, {Project: "shop", Environment: "staging"}, {Project: "shop", Environment: "staging", App: "web"}} {
			created, err := e.auth.CreateScopedAPIToken(ctx, e.owner, "tok-"+string(rune('a'+i)), nil, &sc)
			if err != nil {
				t.Fatalf("CreateScopedAPIToken(%+v): %v", sc, err)
			}
			got, err := e.auth.CheckAPIToken(ctx, created.Token)
			if err != nil || got.Scope == nil || *got.Scope != sc {
				t.Errorf("CheckAPIToken = %+v, %v; want scope %+v read back whole", got, err, sc)
			}
		}
		// An environment the project has but that is a preview is refused with its own words.
		_, err := e.auth.CreateScopedAPIToken(ctx, e.owner, "pv", nil, &TokenScope{Project: "shop", Environment: "pr-1"})
		var fe *app.FieldError
		if !errors.As(err, &fe) || fe.Field != "scope.environment" || !strings.Contains(fe.Message, "preview") {
			t.Errorf("preview environment = %v, want a FieldError on scope.environment about previews", err)
		}
		_, err = e.auth.CreateScopedAPIToken(ctx, e.owner, "qa", nil, &TokenScope{Project: "shop", Environment: "qa"})
		if !errors.As(err, &fe) || fe.Message != `project "shop" has no environment "qa"` {
			t.Errorf("unknown environment = %v", err)
		}
	})

	t.Run("the log names the scope, never the token", func(t *testing.T) {
		e := newEnvWithShop(t)
		created, err := e.auth.CreateScopedAPIToken(ctx, e.owner, "shop-web-ci", nil, &scope)
		if err != nil {
			t.Fatal(err)
		}
		logs := e.logs.String()
		if !strings.Contains(logs, `"scopeApp":"web"`) || strings.Contains(logs, created.Token) {
			t.Errorf("log = %s", logs)
		}
	})
}

func TestTokenScopeCoversAndWords(t *testing.T) {
	place := func(project, env, name string) app.Place {
		return app.Place{Project: project, Environment: env, Name: name}
	}
	tests := []struct {
		scope  TokenScope
		phrase string
		covers map[app.Place]bool
	}{
		{TokenScope{Project: "shop", App: "web"}, "app web of project shop", map[app.Place]bool{
			place("shop", "production", "web"): true, place("shop", "staging", "web"): true,
			place("shop", "staging", "db"): false, place("blog", "production", "web"): false,
		}},
		{TokenScope{Project: "shop", Environment: "staging", App: "web"}, "app web of project shop in staging", map[app.Place]bool{
			place("shop", "staging", "web"): true, place("shop", "production", "web"): false, place("shop", "staging", "db"): false,
		}},
		{TokenScope{Project: "shop"}, "apps of project shop", map[app.Place]bool{
			place("shop", "production", "web"): true, place("shop", "pr-1", "db"): true, place("blog", "production", "web"): false,
		}},
		{TokenScope{Project: "shop", Environment: "staging"}, "apps of project shop in staging", map[app.Place]bool{
			place("shop", "staging", "web"): true, place("shop", "staging", "anything"): true,
			place("shop", "production", "web"): false, place("blog", "staging", "web"): false,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.phrase, func(t *testing.T) {
			if got := tt.scope.Phrase(); got != tt.phrase {
				t.Errorf("Phrase = %q, want %q", got, tt.phrase)
			}
			if got, want := tt.scope.Describe(), "this token can only deploy "+tt.phrase; got != want {
				t.Errorf("Describe = %q, want %q", got, want)
			}
			for p, want := range tt.covers {
				if got := tt.scope.Covers(p); got != want {
					t.Errorf("Covers(%+v) = %v, want %v", p, got, want)
				}
			}
		})
	}
}
