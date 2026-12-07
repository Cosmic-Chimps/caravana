package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/httpx"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Settings (feature 006, and 021 page 3): one page per entry under a grouped
// nav. Account is /settings; Registries, Backup storage, Notifications and API
// tokens have their own addresses. Every form posts to the path it always had
// and a success answers 303 to its entry's page, where the notice is drawn from
// a query flag. A shown-once secret (a new token, a new signing secret) is never
// in a redirect or an address: the post answers 200 with the entry's page and the
// secret drawn once, so a reload or a visit later doesn't have it.

// fieldError is a sentence about one form field, shown under it.
type fieldError struct{ Text string }

// tokenRow is one API token in the table. Never the token's value.
type tokenRow struct {
	ID       string
	Name     string
	State    string // active | expired | revoked
	Mark     string // healthy, warning or idle: tokensState's, the same the nav counts
	Made     when
	LastUsed when
	// Expiry is the Expiry cell's words ("expires in 80 days", "never expires",
	// "expired 3 days ago", "revoked 3 days ago"); ExpiryWarn says it is drawn in
	// the warning hue (a full token that never expires).
	Expiry     string
	ExpiryWarn bool
	Exact      string // the exact time behind Expiry, for a tooltip
	// CanDo is "Everything" for a full token, or "Deploy · " and the scope's Phrase: "Deploy · apps of
	// project shop in staging".
	CanDo string
	// Notes are the sentences under a row marked with a warning (tokenNotes).
	Notes []tokenNote
}

// newToken is the token just created, shown once. ExamplePath is the path the
// curl example reads: the app of an app token, the project's apps for a project
// token, and the token list for a full one.
type newToken struct {
	Name        string
	Value       string
	ExamplePath string
}

// scopeForm is the deploy-only part of the new-token form: what was typed, and
// what is wrong with it. Kind is "deploy" or "all" ("" is "all"); To is the
// select's value, "shop" for every environment of a project or "shop/staging".
// Projects lists what the select offers.
type scopeForm struct {
	Kind     string
	To       string
	App      string
	Projects []scopeProject
	AppErr   *fieldError
	ToErr    *fieldError
}

// scopeProject is one project in the select: an optgroup.
type scopeProject struct {
	Label   string
	Options []scopeOption
}

// scopeOption is one choice of the select: a project's every environment, or one
// of its environments (never a preview).
type scopeOption struct {
	Value, Label string
	Selected     bool
}

// scopeProjects builds the select's groups from the projects. The first option of
// each is "Every environment". Each option's label names its project ("Shop · staging"), since a
// closed select shows only the option's label; the one whose value is selected is marked.
func scopeProjects(projects []service.Project, selected string) []scopeProject {
	// A posted environment that is no option (a bad name, or one deleted since the page was drawn)
	// selects its project's "Every environment", beside the sentence that names that project, not
	// whatever option comes first.
	if project, env, ok := strings.Cut(selected, "/"); ok && !offers(projects, project, env) {
		selected = project
	}
	out := make([]scopeProject, 0, len(projects))
	for _, pr := range projects {
		g := scopeProject{Label: pr.DisplayName, Options: []scopeOption{{Value: pr.ID, Label: pr.DisplayName + " · Every environment", Selected: pr.ID == selected}}}
		for _, e := range pr.Environments {
			if app.IsPreviewEnvironment(e.Name) {
				continue
			}
			value := pr.ID + "/" + e.Name
			g.Options = append(g.Options, scopeOption{Value: value, Label: pr.DisplayName + " · " + e.Name, Selected: value == selected})
		}
		out = append(out, g)
	}
	return out
}

// offers reports whether the select has an option for environment env of project project.
func offers(projects []service.Project, project, env string) bool {
	for _, pr := range projects {
		if pr.ID != project {
			continue
		}
		for _, e := range pr.Environments {
			if e.Name == env && !app.IsPreviewEnvironment(e.Name) {
				return true
			}
		}
	}
	return false
}

// examplePlaceholder stands for the environment in an app token's curl example when the token names
// none and the project's environments are not known: not an environment Caravana made up.
const examplePlaceholder = "<environment>"

// exampleOf is the curl example path of a new token: what its scope may read. An app token's
// example names the environment the token names, or else the first of the project's environments that
// isn't a preview (projects is what the console knows), or examplePlaceholder when there is none.
func exampleOf(sc *service.TokenScope, projects []service.Project) string {
	switch {
	case sc == nil:
		return "/v1/tokens"
	case sc.App != "":
		env := cmp.Or(sc.Environment, firstEnvironment(projects, sc.Project), examplePlaceholder)
		return "/v1/apps/" + app.Place{Project: sc.Project, Environment: env, Name: sc.App}.ID()
	case sc.Environment != "":
		return "/v1/apps?project=" + url.QueryEscape(sc.Project) + "&environment=" + url.QueryEscape(sc.Environment)
	}
	return "/v1/apps?project=" + url.QueryEscape(sc.Project)
}

// firstEnvironment is the name of the first environment of project that isn't a preview, "" if none.
func firstEnvironment(projects []service.Project, project string) string {
	for _, pr := range projects {
		if pr.ID != project {
			continue
		}
		for _, e := range pr.Environments {
			if !app.IsPreviewEnvironment(e.Name) {
				return e.Name
			}
		}
	}
	return ""
}

// settingsData is every Settings page: Entry says which, and the fields of the
// other entries stay empty. The handler of a refused form sets the fields of
// its own entry; renderSettings fills in the rest.
type settingsData struct {
	pageData
	Entry           string
	Nav             []settingsNavGroup
	Email           string
	Origin          string // scheme://host, for the curl example
	PasswordChanged bool
	CurrentErr      *fieldError
	NewErr          *fieldError
	Tokens          []tokenRow
	OlderHidden     int    // expired or revoked tokens left out of the table, until "Show older"
	ShowOlder       bool   // ?older=1: every expired and revoked token is listed
	TokenName       string // kept after a refused create
	TokenExpires    string
	NameErr         *fieldError
	ExpiresErr      *fieldError
	Scope           scopeForm
	NewToken        *newToken
	Dest            destData
	Registries      registriesData
	Providers       providersData
	DNS             dnsData
	Notifications   notificationsData
	Certificates    certificatesData
	Builds          buildsData
	Appearance      appearanceForm
	SignIn          signInView
	People          peopleData
	Audit           auditData
	// Status, when not 0, is the HTTP status of the response (a refused form draws its page at 4xx).
	Status int
}

// appearanceForm is the Appearance page: the theme this browser keeps. Choice is
// "system", "light" or "dark", read from the cookie on every render (a refused
// post changes nothing, so it shows the choice that still holds).
type appearanceForm struct {
	Choice string
	Saved  bool
	Err    *fieldError
}

// setRow is the label and hint of a setting row, and the input the label is for
// ("" when it labels no single input).
type setRow struct {
	Label, Hint, For, Class string
	// Hints are sentences drawn instead of Hint, each with its own class and an id suffix (Key).
	Hints []urlHint
}

// srowFor is the template function {{srow "Label" "Hint" "input-id"}}, with an
// optional class for the row ({{srow "Label" "Hint" "input-id" "cv-nf-email"}}).
func srowFor(label, hint, forID string, class ...string) setRow {
	return setRow{Label: label, Hint: hint, For: forID, Class: strings.Join(class, " ")}
}

// srowHintsFor is {{srowHints "Label" "input-id" "class" hints}}: a row with several hints, of
// which the stylesheet shows the one that fits (the add form's URL row).
func srowHintsFor(label, forID, class string, hints []urlHint) setRow {
	return setRow{Label: label, For: forID, Class: class, Hints: hints}
}

// showSettings answers GET /settings: Account.
func (s *server) showSettings(w http.ResponseWriter, r *http.Request, session string) {
	s.renderSettings(w, r, entryAccount, settingsData{PasswordChanged: r.URL.Query().Get("password") == "changed"})
}

// showTokens answers GET /settings/tokens. ?older=1 lists every expired and revoked token.
func (s *server) showTokens(w http.ResponseWriter, r *http.Request, session string) {
	s.renderSettings(w, r, entryTokens, settingsData{ShowOlder: r.URL.Query().Get("older") == "1"})
}

// showAppearance answers GET /settings/appearance.
func (s *server) showAppearance(w http.ResponseWriter, r *http.Request, session string) {
	s.renderSettings(w, r, entryAppearance, settingsData{Appearance: appearanceForm{Saved: r.URL.Query().Get("saved") == "1"}})
}

// saveAppearance answers POST /settings/appearance. "light" and "dark" force
// that theme in this browser with a cookie, "system" deletes the cookie so the
// browser's own choice decides again; anything else draws the page again
// (422) and leaves the cookie as it was.
func (s *server) saveAppearance(w http.ResponseWriter, r *http.Request, session string) {
	if !s.readForm(w, r) {
		return
	}
	switch theme := r.PostFormValue("theme"); theme {
	case "system":
		httpx.SetThemeCookie(w, "", s.proxies.HTTPS(r))
	case httpx.ThemeLight, httpx.ThemeDark:
		httpx.SetThemeCookie(w, theme, s.proxies.HTTPS(r))
	default:
		s.renderSettings(w, r, entryAppearance, settingsData{Appearance: appearanceForm{Err: &fieldError{Text: "Choose one of the three."}}})
		return
	}
	http.Redirect(w, r, "/settings/appearance?saved=1", http.StatusSeeOther)
}

// settingsFacts reads what the nav and the pages are decided from. Some tests
// serve the account pages without a deploy service: then only the tokens are known.
func (s *server) settingsFacts(ctx context.Context) (settingsFacts, error) {
	var f settingsFacts
	var err error
	if f.Tokens, err = s.auth.ListAPITokens(ctx, callerID(ctx)); err != nil {
		return f, fmt.Errorf("list API tokens: %w", err)
	}
	// What is the installation's is read for an owner or an admin only: a member's Settings is their own.
	if who, _ := service.PrincipalFrom(ctx); s.svc == nil || (!who.Admin() && who.PersonID != "") {
		return f, nil
	}
	if people, err := s.svc.People(ctx); err == nil {
		f.People = len(people)
	}
	if f.Registries, err = s.svc.Registries(ctx); err != nil {
		return f, fmt.Errorf("list registries: %w", err)
	}
	if f.SecretProviders, err = s.svc.SecretProviders(ctx); err != nil {
		return f, fmt.Errorf("list secret providers: %w", err)
	}
	if f.DNSZones, err = s.svc.DNSZones(ctx); err != nil {
		return f, fmt.Errorf("list DNS zones: %w", err)
	}
	if f.Channels, err = s.svc.NotificationChannels(ctx); err != nil {
		return f, fmt.Errorf("list notification channels: %w", err)
	}
	f.Deliveries = map[string][]store.Delivery{}
	for _, c := range f.Channels {
		if f.Deliveries[c.ID], err = s.svc.NotificationDeliveries(ctx, c.ID); err != nil {
			return f, fmt.Errorf("list deliveries of channel %q: %w", c.ID, err)
		}
	}
	if f.Certs, err = s.svc.Certificates(ctx); err != nil {
		return f, fmt.Errorf("list certificates: %w", err)
	}
	switch d, err := s.svc.GetBackupDestination(ctx); {
	case err == nil:
		f.Dest = &d
	case !errors.Is(err, store.ErrNotFound):
		return f, fmt.Errorf("read the backup destination: %w", err)
	}
	if f.Dests, err = s.svc.ListBackupDestinations(ctx); err != nil {
		return f, fmt.Errorf("list the backup destinations: %w", err)
	}
	if f.LastBackup, f.FailingBackup, err = s.svc.BackupOutcome(ctx); err != nil {
		return f, fmt.Errorf("read the last backup outcome: %w", err)
	}
	if f.Apps, err = s.svc.StoredApps(ctx); err != nil {
		return f, fmt.Errorf("list apps: %w", err)
	}
	return f, nil
}

// renderSettings fills in what every Settings response shows (who, the nav with
// its counts and marks, and the entry's own rows) and writes the page of entry
// inside the shell, with Settings marked current.
func (s *server) renderSettings(w http.ResponseWriter, r *http.Request, entry string, data settingsData) {
	facts, err := s.settingsFacts(r.Context())
	if err != nil {
		s.serverError(w, r, "read settings", err)
		return
	}
	now := s.now()
	label := settingsLabel(entry)
	head, err := s.shellPage(r, "Settings · "+label, navSettings, crumb{Label: "Settings", Href: "/settings"}, crumb{Label: label})
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	states := facts.states(now)
	data.pageData = head
	data.Entry = entry
	who, _ := service.PrincipalFrom(r.Context())
	data.Nav = settingsNav(entry, states, who.Admin() || who.PersonID == "")
	data.Email = head.Shell.Email
	data.Origin = s.origin(r)

	status := http.StatusOK
	switch entry {
	case entryRegistries:
		data.Registries = registriesSection(now, facts, states[entryRegistries], data.Registries)
	case entrySecretProviders:
		data.Providers = providersSection(now, facts, states[entrySecretProviders], data.Providers)
	case entryDNS:
		data.DNS = dnsSection(now, facts, states[entryDNS], data.DNS)
	case entryBuilds:
		builds, err := s.buildsSection(r.Context(), data.Builds)
		if err != nil {
			s.serverError(w, r, "read the build settings", err)
			return
		}
		data.Builds = builds
		if len(builds.Errors) > 0 {
			status = http.StatusUnprocessableEntity
		}
	case entryBackupStorage:
		data.Dest = destinationSection(now, facts, states[entryBackupStorage], data.Dest)
	case entryNotifications:
		data.Notifications = notificationsSection(now, facts, states[entryNotifications], data.Notifications)
		load, err := s.loadAlertsSection(r.Context(), data.Notifications.Load)
		if err != nil {
			s.serverError(w, r, "read the server load settings", err)
			return
		}
		data.Notifications.Load = load
		if len(load.Errors) > 0 {
			status = http.StatusUnprocessableEntity
		}
	case entryCertificates:
		cert, err := s.certificatesSection(r.Context(), now, facts, data.Certificates)
		if err != nil {
			s.serverError(w, r, "read certificate settings", err)
			return
		}
		data.Certificates = cert
		if cert.Drop != nil && cert.Drop.Open {
			data.Refresh = certDropRefreshSeconds
		}
	case entryPeople:
		data.People.Errors = cmpMap(data.People.Errors)
		people, err := s.peopleSection(r, data.People)
		if err != nil {
			s.serverError(w, r, "read people", err)
			return
		}
		data.People = people
	case entryAudit:
		// The handler read the log; nothing else here.
	case entryAppearance:
		// The cookie is what holds, whatever was just posted.
		data.Appearance.Choice = "system"
		if theme := httpx.ThemeCookie(r); theme != "" {
			data.Appearance.Choice = theme
		}
		if data.Appearance.Err != nil {
			status = http.StatusUnprocessableEntity
		}
	case entryTokens:
		data.Tokens, data.OlderHidden = tokenRows(now, facts.Tokens, states[entryTokens], data.ShowOlder)
		if s.svc != nil {
			pl, err := s.loadPlaces(r.Context())
			if err != nil {
				s.serverError(w, r, "list projects", err)
				return
			}
			data.Scope.Projects = scopeProjects(pl.Projects, data.Scope.To)
		}
	}
	if data.Status != 0 {
		status = data.Status
	}
	s.render(w, status, "settings", data)
}

// olderTokensShown is how many expired or revoked tokens the table lists before "Show older".
const olderTokensShown = 5

// tokenRows builds the token table from the tokens (newest first) and
// tokensState: active ones first, those with a problem at the top of them, then
// expired, then revoked. Of the expired and revoked ones only the last
// olderTokensShown (by when they ended) are listed unless all is set; hidden says
// how many were left out.
func tokenRows(now time.Time, tokens []service.APITokenInfo, st entryState, all bool) (rows []tokenRow, hidden int) {
	type ended struct {
		row tokenRow
		at  time.Time
	}
	var inactive []ended
	for i, t := range tokens {
		row := tokenRow{
			ID: t.ID, Name: t.Name, State: t.State, Mark: st.Rows[i],
			Made:     whenOf(now, &t.CreatedAt, ""),
			LastUsed: whenOf(now, t.LastUsedAt, "never"),
			CanDo:    "Everything",
			Notes:    tokenNotes(now, t),
		}
		if t.Scope != nil {
			row.CanDo = "Deploy · " + t.Scope.Phrase()
		}
		var at time.Time
		switch t.State {
		case service.TokenRevoked:
			w := whenOf(now, t.RevokedAt, "")
			row.Expiry, row.Exact, at = "revoked "+w.Text, w.Exact, *t.RevokedAt
		case service.TokenExpired:
			w := whenOf(now, t.ExpiresAt, "")
			row.Expiry, row.Exact, at = "expired "+w.Text, w.Exact, *t.ExpiresAt
		case service.TokenActive:
			if t.ExpiresAt == nil {
				row.Expiry = "never expires"
				// The warning hue is for the token the note is about.
				row.ExpiryWarn = t.Scope == nil
			} else {
				w := whenOf(now, t.ExpiresAt, "")
				row.Expiry, row.Exact = "expires "+w.Text, w.Exact
			}
		}
		if t.State == service.TokenActive {
			rows = append(rows, row)
		} else {
			inactive = append(inactive, ended{row, at})
		}
	}
	// The most recently ended first; the cut keeps those, and the table keeps its order.
	slices.SortStableFunc(inactive, func(a, b ended) int { return b.at.Compare(a.at) })
	if !all && len(inactive) > olderTokensShown {
		hidden, inactive = len(inactive)-olderTokensShown, inactive[:olderTokensShown]
	}
	for _, in := range inactive {
		rows = append(rows, in.row)
	}
	rank := func(r tokenRow) int {
		switch {
		case r.State == service.TokenActive && r.Mark == "warning":
			return 0
		case r.State == service.TokenActive:
			return 1
		case r.State == service.TokenExpired:
			return 2
		}
		return 3
	}
	sortStable(rows, rank)
	return rows, hidden
}

// changePassword answers POST /settings/password. Success goes back to the
// page with a confirmation (post/redirect/get); a refusal shows the page with
// a sentence under the field at fault.
func (s *server) changePassword(w http.ResponseWriter, r *http.Request, session string) {
	if !s.readForm(w, r) {
		return
	}
	err := s.auth.ChangePassword(r.Context(), callerID(r.Context()), r.PostFormValue("currentPassword"), r.PostFormValue("newPassword"), session)
	var fieldErr *app.FieldError
	switch {
	case err == nil:
		http.Redirect(w, r, "/settings?password=changed", http.StatusSeeOther)
	case errors.Is(err, service.ErrWrongPassword):
		s.renderSettings(w, r, entryAccount, settingsData{CurrentErr: &fieldError{Text: "That isn't the current password."}})
	case errors.As(err, &fieldErr) && fieldErr.Field == "newPassword":
		s.renderSettings(w, r, entryAccount, settingsData{NewErr: &fieldError{Text: "The new password " + fieldErr.Message + "."}})
	default:
		s.serverError(w, r, "change password", err)
	}
}

// createToken answers POST /settings/tokens. The new token is shown once, in
// this very response: a redirect would lose it (research R12).
func (s *server) createToken(w http.ResponseWriter, r *http.Request, session string) {
	if !s.readForm(w, r) {
		return
	}
	name, expires := strings.TrimSpace(r.PostFormValue("name")), r.PostFormValue("expires")
	data := settingsData{TokenName: name, TokenExpires: expires}
	// "Deploy only" makes a deploy token for the chosen project, optionally one environment and one
	// app (Default's project when the form had no select). The other choice is a full token, whatever
	// the deploy fields hold.
	var scope *service.TokenScope
	data.Scope = scopeForm{Kind: r.PostFormValue("tokenKind"), To: r.PostFormValue("scopeTo"), App: strings.TrimSpace(r.PostFormValue("scopeApp"))}
	if data.Scope.Kind == "deploy" {
		project, environment, _ := strings.Cut(data.Scope.To, "/")
		scope = &service.TokenScope{Project: cmp.Or(project, app.DefaultProject), Environment: environment, App: data.Scope.App}
	}

	expiresAt, ok := tokenExpiry(expires)
	if !ok {
		data.ExpiresErr = &fieldError{Text: "The expiry must be a date."}
		s.renderSettings(w, r, entryTokens, data)
		return
	}

	created, err := s.auth.CreateScopedAPIToken(r.Context(), callerID(r.Context()), name, expiresAt, scope)
	if err == nil {
		// The token exists and is shown once, so a failure to list the projects only costs the example its
		// environment (a placeholder), never the page.
		var projects []service.Project
		if scope != nil && scope.App != "" && scope.Environment == "" && s.svc != nil {
			if pl, err := s.loadPlaces(r.Context()); err == nil {
				projects = pl.Projects
			}
		}
		nt := &newToken{Name: created.Info.Name, Value: created.Token, ExamplePath: exampleOf(scope, projects)}
		s.renderSettings(w, r, entryTokens, settingsData{NewToken: nt})
		return
	}
	field, text, refused := tokenRefusal(err, scope)
	if !refused {
		s.serverError(w, r, "create api token", err)
		return
	}
	refusal := &fieldError{Text: text}
	switch field {
	case tokenFieldName:
		data.NameErr = refusal
	case tokenFieldExpires:
		data.ExpiresErr = refusal
	case tokenFieldProject, tokenFieldEnvironment:
		data.Scope.ToErr = refusal
	case tokenFieldApp:
		data.Scope.AppErr = refusal
	}
	s.renderSettings(w, r, entryTokens, data)
}

// tokenExpiry reads the Expires field of a token form: a date, taken as the end of that day in UTC, or
// nil for none. ok is false when what was typed isn't a date.
func tokenExpiry(typed string) (expiresAt *time.Time, ok bool) {
	if typed == "" {
		return nil, true
	}
	day, err := time.Parse("2006-01-02", typed)
	if err != nil {
		return nil, false
	}
	return new(day.Add(24*time.Hour - time.Second)), true
}

// The field of a token form that a refusal of CreateScopedAPIToken is about.
const (
	tokenFieldName        = "name"
	tokenFieldExpires     = "expires"
	tokenFieldProject     = "project"
	tokenFieldEnvironment = "environment"
	tokenFieldApp         = "app"
)

// tokenRefusal is what the service's refusal of a token says in the console's words and which field it
// belongs under: Settings › API tokens and a project's Deploy token section ask for tokens the same way,
// so their refusals read the same. refused is false for an error that isn't a refusal of what was typed
// (a person's missing role, a failing store), which the caller handles.
func tokenRefusal(err error, scope *service.TokenScope) (field, text string, refused bool) {
	var fe *app.FieldError
	switch {
	case errors.Is(err, service.ErrTokenNameTaken):
		return tokenFieldName, "An active token already has that name.", true
	case !errors.As(err, &fe):
		return "", "", false
	}
	switch fe.Field {
	case "name":
		return tokenFieldName, "The name " + fe.Message + ".", true
	case "expiresAt":
		return tokenFieldExpires, "The expiry " + fe.Message + ".", true
	case "scope.project":
		return tokenFieldProject, "The project " + strings.TrimPrefix(fe.Message, "project ") + ".", true
	case "scope.environment":
		return tokenFieldEnvironment, environmentRefusal(scope, fe), true
	case "scope.app":
		return tokenFieldApp, "The app name " + strings.TrimPrefix(fe.Message, `"`+scope.App+`" `) + ".", true
	}
	return "", "", false
}

// environmentRefusal is the sentence under the select for a refused environment: one the project
// hasn't ("The environment staging isn't in project shop."), or a preview.
func environmentRefusal(sc *service.TokenScope, fe *app.FieldError) string {
	switch {
	case strings.HasPrefix(fe.Message, "project "):
		return "The environment " + sc.Environment + " isn't in project " + sc.Project + "."
	case strings.HasPrefix(fe.Message, "a preview environment"):
		return "A preview environment can't be a token's scope."
	}
	return "The environment " + strings.TrimPrefix(fe.Message, `"`+sc.Environment+`" `) + "." // not a valid name
}

// revokeToken answers POST /settings/tokens/{tokenId}/revoke. The page asks
// for a confirmation first (a <details>, research R16); this is the post it
// sends. Revoking can't touch deployed apps, and a new token replaces it.
func (s *server) revokeToken(w http.ResponseWriter, r *http.Request, session string) {
	err := s.auth.RevokeAPIToken(r.Context(), callerID(r.Context()), r.PathValue("tokenId"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.serverError(w, r, "revoke api token", err)
		return
	}
	http.Redirect(w, r, "/settings/tokens", http.StatusSeeOther)
}

// readForm parses a posted form with a size limit. It answers 400 itself and
// returns false when the form can't be read.
func (s *server) readForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		s.message(w, r, http.StatusBadRequest, "Bad request", "That form couldn't be read.", "Go back and try again.")
		return false
	}
	return true
}

// showAccount answers GET /account, the address 006 had: it is Settings now. A
// permanent redirect, so bookmarks and old links move over. It needs no
// session; /settings asks for one.
func (s *server) showAccount(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/settings", http.StatusMovedPermanently)
}

// showSettingsAccount answers GET /settings/account, the address Account had
// for a moment in 021: it is /settings, the first entry. Permanent, no session.
func (s *server) showSettingsAccount(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/settings", http.StatusMovedPermanently)
}

// cmpMap is m, or an empty map when it is nil, so a page can read a field's sentence without a check.
func cmpMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
