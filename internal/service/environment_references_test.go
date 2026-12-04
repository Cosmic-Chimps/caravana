package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// envRefsEnv is project shop with a production web that references PROD_ONLY, and a staging web
// that references DATABASE_URL (a from) and API_KEY (inside a template), all of provider bella-prod.
func envRefsEnv(t *testing.T) *env {
	t.Helper()
	e, src := refEnv(t)
	src.Set("PROD_ONLY", "p1")
	if _, err := e.svc.CreateEnvironment(context.Background(), "shop", "staging"); err != nil {
		t.Fatal(err)
	}
	prod := withSecrets(fromBella("DB", "PROD_ONLY"))
	prod.ID = productionID
	prod.Services[0].Domains = nil
	deployHealthy(t, e, prod)
	staging := withSecrets(fromBella("DB", "DATABASE_URL"),
		templated("CONN", "key=${k}", map[string]string{"k": "API_KEY"}))
	staging.ID = stagingID
	staging.Services[0].Domains = nil
	deployHealthy(t, e, staging)
	return e
}

func stagingApp(id string, list ...app.Secret) app.App {
	a := withSecrets(list...)
	a.ID = id
	a.Services[0].Domains = nil
	return a
}

// A deploy token limited to one environment may define or change an app only with the secret
// references the apps of that environment already have (feature 068).
func TestEnvironmentTokenSecretReferences(t *testing.T) {
	e := envRefsEnv(t)
	scoped := func(env string) *TokenScope { return &TokenScope{Project: "shop", Environment: env} }
	// A token made by an owner, one made by a maintainer, a project-wide token, a staging token.
	stagingToken := Principal{PersonID: "own", Email: "own@example.com", OrgRole: OrgOwner, TokenName: "ci", Scope: scoped("staging")}
	maintainerToken := Principal{PersonID: "mo", Email: "mo@example.com", OrgRole: OrgMember, TokenName: "ci",
		Roles: []ProjectRole{{Project: "shop", Role: RoleMaintain}}, Scope: scoped("staging")}
	projectToken := Principal{PersonID: "mo", Email: "mo@example.com", OrgRole: OrgMember, TokenName: "ci",
		Roles: []ProjectRole{{Project: "shop", Role: RoleMaintain}}, Scope: scoped("")}
	maintainer := Principal{PersonID: "mo", Email: "mo@example.com", OrgRole: OrgMember,
		Roles: []ProjectRole{{Project: "shop", Role: RoleMaintain}}}

	web := "shop--staging--web"
	same := stagingApp(web, fromBella("DB", "DATABASE_URL"), templated("CONN", "key=${k}", map[string]string{"k": "API_KEY"}))
	newApp := "shop--staging--worker"
	productionPath := stagingApp(newApp, app.Secret{Name: "DB", From: ref("bella-prod", "PROD_ONLY")})
	productionTemplate := stagingApp(web, templated("CONN", "key=${k}", map[string]string{"k": "PROD_ONLY"}))

	cases := []struct {
		name      string
		who       *Principal
		a         app.App
		wantField string // "" means allowed
	}{
		{"a reference staging already has", &stagingToken, same, ""},
		{"a reference staging has, in a new app", &stagingToken, stagingApp(newApp, fromBella("DB", "API_KEY")), ""},
		{"a new app with no references", &stagingToken, stagingApp(newApp, set("TYPED", "t")), ""},
		{"no secrets at all", &stagingToken, stagingApp(newApp), ""},
		{"a production path in a new app", &stagingToken, productionPath, "services[0].secrets[0].from"},
		{"a production path through a template", &stagingToken, productionTemplate, "services[0].secrets[0].refs.k"},
		{"the same path of another provider", &stagingToken,
			stagingApp(newApp, app.Secret{Name: "DB", From: ref("bella-staging", "DATABASE_URL")}), "services[0].secrets[0].from"},
		{"a maintainer's token is held to it", &maintainerToken, productionPath, "services[0].secrets[0].from"},
		{"a maintainer's token with a reference staging has", &maintainerToken, same, ""},
		{"a token for the whole project keeps today's rule", &projectToken, productionPath, ""},
		{"a maintainer signed in is not held", &maintainer, productionPath, ""},
		{"Caravana itself", nil, productionPath, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			if c.who != nil {
				ctx = WithPrincipal(ctx, *c.who)
			}
			err := e.svc.allowReferences(ctx, c.a)
			if c.wantField == "" {
				if err != nil {
					t.Fatalf("allowReferences = %v, want allowed", err)
				}
				return
			}
			var na *NotAllowedError
			if !errors.As(err, &na) || !errors.Is(err, ErrNotAllowed) {
				t.Fatalf("allowReferences = %v, want a *NotAllowedError", err)
			}
			if na.Field != c.wantField || na.Reason != environmentReferencesReason || na.Need != LevelMaintain ||
				na.Project != "shop" || na.Environment != "staging" {
				t.Errorf("refusal = %+v, want maintain at shop › staging on %s with the reason", *na, c.wantField)
			}
			if !strings.Contains(na.Error(), "one environment may only use the secret references") || !strings.Contains(na.Error(), c.wantField) {
				t.Errorf("message = %q, want the sentence and the field", na.Error())
			}
		})
	}

	t.Run("a preview keeps its own rule, not this one", func(t *testing.T) {
		if _, err := e.svc.CreateEnvironment(context.Background(), "shop", "pr-1"); err != nil {
			t.Fatal(err)
		}
		a := stagingApp("shop--pr-1--web", fromBella("DB", "NOT_IN_ANY_BASE"))
		// A person with deploy and no scope in a preview: the preview rule refuses, with its own reason.
		deployer := Principal{PersonID: "ci", Email: "ci@example.com", OrgRole: OrgMember,
			Roles: []ProjectRole{{Project: "shop", Role: RoleDeploy}}}
		err := e.svc.allowReferences(WithPrincipal(context.Background(), deployer), a)
		var na *NotAllowedError
		if !errors.As(err, &na) || na.Reason != previewReferencesReason {
			t.Errorf("allowReferences in a preview = %v, want the preview's refusal", err)
		}
		// A token for the whole project in a preview is held to the preview rule as before.
		err = e.svc.allowReferences(WithPrincipal(context.Background(), projectToken), a)
		if !errors.As(err, &na) || na.Reason != previewReferencesReason {
			t.Errorf("a project token in a preview = %v, want the preview's refusal", err)
		}
	})
}

// The rule is asked wherever a token saves an app: Deploy, CreateApp, CreateAppOnly and Promote.
func TestEnvironmentTokenSecretReferencesThroughTheEntryPoints(t *testing.T) {
	ctx := context.Background()
	e := envRefsEnv(t)
	token := WithPrincipal(ctx, Principal{PersonID: "own", Email: "own@example.com", OrgRole: OrgOwner, TokenName: "ci",
		Scope: &TokenScope{Project: "shop", Environment: "staging"}})
	bad := stagingApp("shop--staging--worker", app.Secret{Name: "DB", From: ref("bella-prod", "PROD_ONLY")})

	if _, err := e.svc.Deploy(token, bad, app.TriggerManual); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("Deploy of a new app with a production reference = %v, want not allowed", err)
	}
	if _, err := e.svc.CreateApp(token, bad, app.TriggerManual); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("CreateApp = %v, want not allowed", err)
	}
	if _, err := e.svc.CreateAppOnly(token, bad); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("CreateAppOnly = %v, want not allowed", err)
	}
	if _, err := e.svc.GetApp(ctx, bad.ID); err == nil {
		t.Error("a refused app was stored")
	}
	// Changing an existing app to one: refused, and the stored app stays.
	changed := stagingApp("shop--staging--web", fromBella("DB", "DATABASE_URL"), fromBella("EXTRA", "PROD_ONLY"))
	before, err := e.svc.GetApp(ctx, changed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Deploy(token, changed, app.TriggerManual); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("Deploy that adds a production reference = %v, want not allowed", err)
	}
	if after, _ := e.svc.GetApp(ctx, changed.ID); after.Revision != before.Revision {
		t.Error("the refused deploy changed the stored app")
	}
	// A promotion into staging brings a service only production has, with production's reference:
	// refused, and the staging app stays as it was.
	prod := withSecrets(fromBella("DB", "PROD_ONLY"))
	prod.ID = productionID
	prod.Services[0].Domains = nil
	worker := prod.Services[0]
	worker.Name = "worker"
	prod.Services = append(prod.Services, worker)
	deployHealthy(t, e, prod)
	beforePromote, err := e.svc.GetApp(ctx, stagingID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Promote(token, productionID, "staging", Condition{}, app.TriggerManual)
	var na *NotAllowedError
	if !errors.As(err, &na) || na.Reason != environmentReferencesReason || !strings.HasSuffix(na.Field, ".from") {
		t.Errorf("Promote of a production-only service into staging = %v, want the environment refusal on a from", err)
	}
	// Its preview says the same.
	if refusal := refusedAlike(t, token, e.svc, productionID, "staging"); refusal.Reason != environmentReferencesReason {
		t.Errorf("preview refusal reason = %q, want the environment's", refusal.Reason)
	}
	if after, _ := e.svc.GetApp(ctx, stagingID); after.Revision != beforePromote.Revision {
		t.Error("the refused promotion changed the staging app")
	}
	// The same definition again is what CI sends: allowed.
	good := stagingApp("shop--staging--web", fromBella("DB", "DATABASE_URL"), templated("CONN", "key=${k}", map[string]string{"k": "API_KEY"}))
	if _, err := e.svc.Deploy(token, good, app.TriggerManual); err != nil {
		t.Errorf("Deploy of the app's own references = %v, want allowed", err)
	}
}
