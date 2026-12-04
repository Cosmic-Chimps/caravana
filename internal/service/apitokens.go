package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/store"
)

const (
	// apiTokenPrefix marks Caravana API tokens, so secret scanners (and
	// people) recognize a leaked one. Webhook tokens use cvwh_.
	apiTokenPrefix = "cvat_"
	apiTokenBytes  = 32 // 256 bits of randomness
	maxTokenName   = 64
	// touchEvery is how often a token's last-used time is written at most.
	touchEvery = time.Minute
)

// CreatedAPIToken is a new token. Token is shown once: only its hash is
// stored.
type CreatedAPIToken struct {
	Token string
	Info  APITokenInfo
}

// APITokenInfo is what a token listing shows. It never holds the token.
type APITokenInfo struct {
	ID, Name   string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
	State      string // active | expired | revoked
	// Scope is set for a deploy token (feature 020); nil for a full token.
	Scope *TokenScope
}

// TokenScope is what a deploy token is limited to: the apps of project Project, only those in
// Environment when it is set, and only the app named App when it is set. The app need not exist yet.
type TokenScope struct {
	Project     string
	Environment string // "": every environment of the project, previews included
	App         string // "": every app of the project, existing or new
}

// Covers reports whether a request about the app at place is inside the scope: the same project,
// and the environment and the app name when the scope names them.
func (sc TokenScope) Covers(place app.Place) bool {
	return place.Project == sc.Project &&
		(sc.Environment == "" || place.Environment == sc.Environment) &&
		(sc.App == "" || place.Name == sc.App)
}

// Phrase says what the scope reaches: "app web of project shop", "apps of project shop in staging".
// The console shows it as it is, and Describe builds the refusal from it.
func (sc TokenScope) Phrase() string {
	what := "apps"
	if sc.App != "" {
		what = "app " + sc.App
	}
	where := " of project " + sc.Project
	if sc.Environment != "" {
		where += " in " + sc.Environment
	}
	return what + where
}

// Describe is what a deploy token may do, in words, for the refusal of anything else:
// "this token can only deploy app web of project shop".
func (sc TokenScope) Describe() string {
	return "this token can only deploy " + sc.Phrase()
}

// Token states.
const (
	TokenActive  = "active"
	TokenExpired = "expired"
	TokenRevoked = "revoked"
)

// tokenInfo converts a stored token, deriving its state at now.
func tokenInfo(r store.APITokenRecord, now time.Time) APITokenInfo {
	state := TokenActive
	switch {
	case r.RevokedAt != nil:
		state = TokenRevoked
	case r.ExpiresAt != nil && !now.Before(*r.ExpiresAt):
		state = TokenExpired
	}
	return APITokenInfo{
		ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt,
		LastUsedAt: r.LastUsedAt, ExpiresAt: r.ExpiresAt, RevokedAt: r.RevokedAt,
		State: state, Scope: scopeOf(r),
	}
}

// scopeOf is the scope a stored token carries, or nil for a full token.
func scopeOf(r store.APITokenRecord) *TokenScope {
	if r.ScopeProject == "" {
		return nil
	}
	return &TokenScope{Project: r.ScopeProject, Environment: r.ScopeEnvironment, App: r.ScopeApp}
}

// newAPIToken returns a fresh token: the prefix, then 32 random bytes in
// URL-safe base64 without padding (48 characters in all).
func newAPIToken() (string, error) {
	b := make([]byte, apiTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate api token: %w", err)
	}
	return apiTokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// newTokenID returns a token's ID: 26 lowercase base32 characters. It names
// the token in URLs and isn't secret.
func newTokenID() string { return strings.ToLower(rand.Text()) }

// checkTokenName enforces the name rule: 1 to 64 characters from letters,
// digits, ".", "_" and "-", starting with a letter or a digit.
func checkTokenName(name string) error {
	if name == "" || len(name) > maxTokenName {
		return app.NewFieldError("name", "must be 1 to %d characters", maxTokenName)
	}
	for i, c := range name {
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !alnum && (i == 0 || (c != '.' && c != '_' && c != '-')) {
			return app.NewFieldError("name", "may only use letters, digits, '.', '_' and '-', and must start with a letter or digit")
		}
	}
	return nil
}

// CreateAPIToken creates a token named name that acts as the person with that ID, with their
// rights and never more, expiring at expiresAt (nil: never). A person that doesn't exist is
// ErrNoSuchPerson; a bad name or a past expiry is an *app.FieldError; a name an active token of
// the same person already has is ErrTokenNameTaken.
func (a *Auth) CreateAPIToken(ctx context.Context, personID, name string, expiresAt *time.Time) (CreatedAPIToken, error) {
	return a.CreateScopedAPIToken(ctx, personID, name, expiresAt, nil)
}

// CreateScopedAPIToken is CreateAPIToken for a token that may be limited to a project, one of its
// environments and one of its apps (a deploy token, features 020 and 068); a nil scope makes a full
// token. The project must exist, the environment (when named) must exist in it and not be a
// preview, and the app (when named) must be a valid app name, but the app itself need not exist
// yet: the token is made before the app's first deploy. A bad scope is an *app.FieldError naming
// scope.project, scope.environment or scope.app.
func (a *Auth) CreateScopedAPIToken(ctx context.Context, personID, name string, expiresAt *time.Time, scope *TokenScope) (CreatedAPIToken, error) {
	owner, err := a.store.GetPerson(ctx, personID)
	if errors.Is(err, store.ErrNotFound) || err == nil && owner.State != personActive {
		if err := a.anyone(ctx); err != nil {
			return CreatedAPIToken{}, err // nobody exists yet: ErrNoAdmin
		}
		return CreatedAPIToken{}, ErrNoSuchPerson
	} else if err != nil {
		return CreatedAPIToken{}, fmt.Errorf("create api token %q: %w", name, err)
	}
	if err := checkTokenName(name); err != nil {
		return CreatedAPIToken{}, err
	}
	now := a.now().UTC()
	if expiresAt != nil && !expiresAt.After(now) {
		return CreatedAPIToken{}, app.NewFieldError("expiresAt", "must be in the future")
	}
	if scope != nil {
		// The project first, and whether the person may deploy anywhere in it, before the environment
		// is judged: a person without a role there can't learn its environments' names from the
		// refusals.
		if err := a.checkScopeProject(ctx, *scope); err != nil {
			return CreatedAPIToken{}, err
		}
		if err := a.checkMayDeploy(ctx, personID, TokenScope{Project: scope.Project}); err != nil {
			return CreatedAPIToken{}, err
		}
		if scope.Environment != "" {
			if err := a.checkScopeEnvironment(ctx, *scope); err != nil {
				return CreatedAPIToken{}, err
			}
			if err := a.checkMayDeploy(ctx, personID, *scope); err != nil {
				return CreatedAPIToken{}, err
			}
		}
	}

	token, err := newAPIToken()
	if err != nil {
		return CreatedAPIToken{}, err
	}
	rec := store.APITokenRecord{ID: newTokenID(), PersonID: personID, Name: name, Hash: hashToken(token), CreatedAt: now}
	if scope != nil {
		rec.ScopeProject, rec.ScopeEnvironment, rec.ScopeApp = scope.Project, scope.Environment, scope.App
	}
	if expiresAt != nil {
		exp := expiresAt.UTC()
		rec.ExpiresAt = &exp
	}
	if err := a.store.CreateAPIToken(ctx, rec, now); errors.Is(err, store.ErrAlreadyExists) {
		return CreatedAPIToken{}, fmt.Errorf("%w: %q", ErrTokenNameTaken, name)
	} else if err != nil {
		return CreatedAPIToken{}, fmt.Errorf("create api token %q: %w", name, err)
	}
	// The entry says whose token it is, its name, when it ends and, for a deploy token (placed in its
	// project), the app it is for. The token itself never appears.
	view := map[string]any{"name": name, "owner": owner.Email}
	res := audit.Resource{Kind: audit.KindToken, ID: rec.ID, Name: name}
	if rec.ExpiresAt != nil {
		view["expiresAt"] = rec.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if scope != nil {
		a.event("token_created", "tokenName", name, "scopeProject", scope.Project, "scopeEnvironment", scope.Environment, "scopeApp", scope.App)
		view["scope"] = scope.audit()
		res.Project = scope.Project
	} else {
		a.event("token_created", "tokenName", name)
	}
	a.audit(ctx, audit.Entry{Action: audit.ActionCreated, Resource: res, Changes: audit.Diff(nil, view)})
	return CreatedAPIToken{Token: token, Info: tokenInfo(rec, now)}, nil
}

// audit is the scope as the audit entry of its token's creation writes it: shop/web,
// shop/*, shop/staging/web or shop/staging/*.
func (sc TokenScope) audit() string {
	out := sc.Project + "/"
	if sc.Environment != "" {
		out += sc.Environment + "/"
	}
	if sc.App == "" {
		return out + "*"
	}
	return out + sc.App
}

// checkScopeProject validates a deploy token's project and app: the project is a valid name that
// exists, and the app (when named) is a valid app name.
func (a *Auth) checkScopeProject(ctx context.Context, sc TokenScope) error {
	if err := app.ValidName("scope.project", sc.Project); err != nil {
		return err
	}
	if sc.App != "" {
		if err := app.ValidName("scope.app", sc.App); err != nil {
			return err
		}
	}
	if _, err := a.store.GetProject(ctx, sc.Project); errors.Is(err, store.ErrNotFound) {
		return app.NewFieldError("scope.project", "project %q doesn't exist", sc.Project)
	} else if err != nil {
		return fmt.Errorf("check token scope: %w", err)
	}
	return nil
}

// checkScopeEnvironment validates a deploy token's environment: a valid name of an environment of
// the (existing) project that isn't a preview.
func (a *Auth) checkScopeEnvironment(ctx context.Context, sc TokenScope) error {
	if err := app.ValidName("scope.environment", sc.Environment); err != nil {
		return err
	}
	envs, err := a.store.ListEnvironments(ctx, sc.Project)
	if err != nil {
		return fmt.Errorf("check token scope: %w", err)
	}
	if !slices.ContainsFunc(envs, func(e store.EnvironmentRecord) bool { return e.Name == sc.Environment }) {
		return app.NewFieldError("scope.environment", "project %q has no environment %q", sc.Project, sc.Environment)
	}
	if app.IsPreviewEnvironment(sc.Environment) {
		return app.NewFieldError("scope.environment", "a preview environment can't be a token's scope")
	}
	return nil
}

// checkMayDeploy refuses a deploy token for a person who couldn't deploy with it: a member needs
// deploy or more on the scope's environment, or when it names none, on some environment of the
// scoped project (an owner and an admin always may), so a token never gives more than its person
// has (feature 053). The refusal is a *NotAllowedError naming the best level the person has there.
func (a *Auth) checkMayDeploy(ctx context.Context, personID string, sc TokenScope) error {
	person, err := a.person(ctx, personID)
	if err != nil {
		return err
	}
	who, err := a.principalOf(ctx, person, nil, "")
	if err != nil {
		return err
	}
	if who.Admin() {
		return nil
	}
	envs, err := a.store.ListEnvironments(ctx, sc.Project)
	if err != nil {
		return fmt.Errorf("check token scope: %w", err)
	}
	now := a.now().UTC()
	best := LevelNone
	for _, e := range envs {
		if sc.Environment == "" || e.Name == sc.Environment {
			best = max(best, who.LevelAt(sc.Project, e.Name, now))
		}
	}
	if sc.Environment != "" && best == LevelNone {
		// An environment the person can't see is one the project hasn't, for them: the same refusal
		// as for a made-up name, so the token form doesn't tell them it exists (054).
		return app.NewFieldError("scope.environment", "project %q has no environment %q", sc.Project, sc.Environment)
	}
	if best < LevelDeploy {
		return &NotAllowedError{Have: best, Need: LevelDeploy, Project: sc.Project}
	}
	return nil
}

// CheckAPIToken returns who an API token acts as when token is an active API token whose
// person may act (exists, accepted their invite, hasn't passed their end date), else
// ErrNotAuthenticated, whatever the reason. The Principal carries the token's scope (nil for a
// full token) and name. A value without the cvat_ prefix (a webhook token, a typo) is refused
// before any store lookup. It records the token's use at most once a minute. Holding a deploy
// token to its scope is the caller's job (the API's scope middleware).
func (a *Auth) CheckAPIToken(ctx context.Context, token string) (Principal, error) {
	if !strings.HasPrefix(token, apiTokenPrefix) {
		return Principal{}, ErrNotAuthenticated
	}
	rec, err := a.store.GetAPITokenByHash(ctx, hashToken(token))
	if errors.Is(err, store.ErrNotFound) {
		return Principal{}, ErrNotAuthenticated
	} else if err != nil {
		return Principal{}, fmt.Errorf("check api token: %w", err) // the store failed: a 500, not a 401
	}
	now := a.now().UTC()
	if tokenInfo(rec, now).State != TokenActive {
		return Principal{}, ErrNotAuthenticated
	}
	person, err := a.livePerson(ctx, rec.PersonID)
	if err != nil {
		return Principal{}, err
	}
	if rec.LastUsedAt == nil || now.Sub(*rec.LastUsedAt) >= touchEvery {
		// A failed touch must not fail the request that was authorized.
		if err := a.store.TouchAPIToken(ctx, rec.ID, now); err != nil {
			a.log.Warn("could not record api token use", "tokenName", rec.Name, "error", err)
		}
	}
	return a.principalOf(ctx, person, scopeOf(rec), rec.Name)
}

// ListAPITokens returns the person's tokens, newest first, with their state as of now.
// It never returns a token's value: only its hash is stored.
func (a *Auth) ListAPITokens(ctx context.Context, personID string) ([]APITokenInfo, error) {
	recs, err := a.store.ListAPITokens(ctx, personID)
	if err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	now := a.now().UTC()
	out := make([]APITokenInfo, 0, len(recs))
	for _, r := range recs {
		out = append(out, tokenInfo(r, now))
	}
	return out, nil
}

// RevokeAPIToken revokes the person's token with that ID: it is refused from now on
// but stays in the list. An unknown ID, or another person's token, is store.ErrNotFound;
// revoking twice changes nothing.
func (a *Auth) RevokeAPIToken(ctx context.Context, personID, id string) error {
	before, _ := a.store.ListAPITokens(ctx, personID)
	idx := slices.IndexFunc(before, func(t store.APITokenRecord) bool { return t.ID == id })
	name, err := a.store.RevokeAPIToken(ctx, personID, id, a.now().UTC())
	if err != nil {
		return err // already says which token; an unknown one is store.ErrNotFound
	}
	a.event("token_revoked", "tokenName", name)
	if idx >= 0 && before[idx].RevokedAt != nil {
		a.noChange(ctx) // revoked before: nothing changed
		return nil
	}
	res := audit.Resource{Kind: audit.KindToken, ID: id, Name: name}
	if idx >= 0 && before[idx].ScopeProject != "" {
		res.Project = before[idx].ScopeProject
	}
	a.audit(ctx, audit.Entry{Action: audit.ActionRevoked, Resource: res})
	return nil
}

// RevokeAPITokenByName revokes the person's active token with that name (for the host
// CLI). With none, it is store.ErrNotFound.
func (a *Auth) RevokeAPITokenByName(ctx context.Context, personID, name string) error {
	rec, err := a.store.ActiveAPITokenByName(ctx, personID, name, a.now().UTC())
	if err != nil {
		return err
	}
	return a.RevokeAPIToken(ctx, personID, rec.ID)
}
