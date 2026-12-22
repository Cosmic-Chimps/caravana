package ui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// This file is the console's projects (feature 019): New project, a project's
// settings page with its environments, and what changes them. Every form is a
// plain post that answers with a redirect, or with the page again and the
// reason. A project's own page (feature 027.5) is in projectpage.go.

// newProjectForm is the New project form with what was typed.
type newProjectForm struct {
	Name, DisplayName formField
	Notice            sentence
}

func newProjectFormOf(name, displayName string) newProjectForm {
	return newProjectForm{Name: formField{ID: "name", Value: name}, DisplayName: formField{ID: "displayName", Value: displayName}}
}

// projectApp is an app in a list of a project's settings page.
type projectApp struct {
	Name string
	Href string
}

// envView is one environment on a project's settings page. Delete is offered unless the
// environment is Default's production; Reason, when set, says why the button is
// off (the apps are the ones to move or delete first).
type envView struct {
	Name   string
	Apps   []projectApp
	Action string // where its Delete posts
	Offer  bool   // the page has a Delete button for it
	// Preview is set for a preview environment (pr-<n>): when it expires, and Close preview.
	Preview *previewRow
	Reason  string // why the button is disabled; "" when it works
	Note    string // for the environment that can't be deleted at all
}

// projectDelete is the Delete project section.
type projectDelete struct {
	Offered bool
	Open    bool // the confirmation opens by itself after a refusal
	Action  string
	ID      string
	Error   sentence // under the name field
	Notice  sentence // a refusal that isn't about the field
	Apps    []projectApp
}

// projectView is a project's settings page (/projects/{project}/settings).
type projectView struct {
	ID, Display string
	Notice      sentence // a calm fact: saved
	Alert       sentence // a refusal of an environment's delete
	Name        formField
	Envs        []envView
	AddEnv      formField
	Previews    *previewsSummary
	// Backups is the "Backups go to" section (feature 052); nil while there is nothing to choose
	// between (one destination or none, and the project has no default of its own).
	Backups *projectBackups
	// DeployToken is the "Deploy token" section (task kptz); nil for a person who deploys nowhere in the
	// project, and for a viewer.
	DeployToken *projectDeployToken
	Delete      projectDelete
	// ReadOnly says the person's role in the project is below maintain: they see its settings and change
	// none of them (feature 053).
	ReadOnly bool
}

// projectDeployToken is the "Deploy token" section of a project's settings: a form that makes a deploy token
// for the whole project or one of its environments, with the same service call as Settings › API tokens.
// Form is set for a person who maintains the project; below that the section only says where to make one.
type projectDeployToken struct {
	ID            string // the project
	Form          bool
	Name, Expires formField
	To            formField // the select: "" is Every environment
	Envs          []string  // the select's other options: where the person deploys, in the project's order
	Made          *deployTokenView
	MadeIn        string // the environment of the token just made, "" for every environment
	URL           string // the console's address, for the example
	// ToGone says the posted environment is no longer one the select offers (it went, or the person no longer
	// deploys there): the select then asks for a choice again instead of falling back to Every environment,
	// so a second press can't make a wider token than the one asked for.
	ToGone bool
}

// deployableEnvironments are the names of a project's environments, in its order, that a token can be
// scoped to and where who deploys or more at now: no preview, none the person can only read.
func deployableEnvironments(who service.Principal, p service.Project, now time.Time) []string {
	var names []string
	for _, e := range p.Environments {
		if !app.IsPreviewEnvironment(e.Name) && who.LevelAt(p.ID, e.Name, now) >= service.LevelDeploy {
			names = append(names, e.Name)
		}
	}
	return names
}

// principalOr is the signed-in person, or an owner when the context carries none (the console of an
// installation with no sign-in has no roles to apply).
func principalOr(ctx context.Context) service.Principal {
	if who, ok := service.PrincipalFrom(ctx); ok {
		return who
	}
	return service.Principal{OrgRole: service.OrgOwner}
}

// projectBackups is the "Backups go to" section of a project's settings: the default destination of the
// project's backups, as a select. Selected is "" for the installation's default.
type projectBackups struct {
	Selected string
	Options  []projectDestOption
	Field    formField // the select's id and its refusal
}

// projectDestOption is one choice of that select: "" is the installation's default.
type projectDestOption struct {
	Value, Label string
	Selected     bool
}

// projectRow is one project on the Projects page: where it leads, its
// environments as pills, and how many apps are in them.
type projectRow struct {
	Name string // the display name
	Href string
	Envs []string
	Apps string // "3 apps"
}

// projectsIndex is the Projects page (GET /projects): every project, one row each.
type projectsIndex struct {
	Rows []projectRow
}

// projectsPage is the Projects page, the New project page, a project's page
// (Screen), a project's settings (Project), or the sentence that there is no
// such project (only one is set).
type projectsPage struct {
	pageData
	Index   *projectsIndex
	New     *newProjectForm
	Screen  *projectScreen
	Project *projectView
	Close   *previewClose
	Gone    sentence
}

// labelName matches a project or environment name; only that is echoed from a
// query.
var labelName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// reservedProject is a name the console can't give a page: /projects/new is the
// form.
const reservedProject = "new"

// ---- Projects -----------------------------------------------------------------------

// showProjects answers GET /projects: the sidebar's Projects, a row for each
// project that leads to its page.
func (s *server) showProjects(w http.ResponseWriter, r *http.Request, session string) {
	projects, err := s.svc.Projects(r.Context())
	if err != nil {
		s.serverError(w, r, "list projects", err)
		return
	}
	idx := &projectsIndex{Rows: make([]projectRow, 0, len(projects))}
	for _, p := range projects {
		row := projectRow{Name: p.DisplayName, Href: "/projects/" + url.PathEscape(p.ID)}
		apps := 0
		for _, e := range p.Environments {
			row.Envs = append(row.Envs, e.Name)
			apps += e.Apps
		}
		row.Apps = appCount(apps)
		idx.Rows = append(idx.Rows, row)
	}
	head, err := s.shellPage(r, "Projects", navProjects, crumb{Label: "Projects"})
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	s.render(w, http.StatusOK, "projects", projectsPage{pageData: head, Index: idx})
}

// ---- New project --------------------------------------------------------------------

// showNewProject answers GET /projects/new.
func (s *server) showNewProject(w http.ResponseWriter, r *http.Request, session string) {
	s.renderNewProject(w, r, http.StatusOK, newProjectFormOf("", ""))
}

func (s *server) renderNewProject(w http.ResponseWriter, r *http.Request, status int, form newProjectForm) {
	head, err := s.shellPage(r, "New project", navProjects, crumb{Label: "Projects", Href: "/projects"}, crumb{Label: "New project"})
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	s.render(w, status, "projects", projectsPage{pageData: head, New: &form})
}

// createProject answers POST /projects: a project with its production
// environment, then its page. A refusal draws the form again, with the reason
// under the field it is about.
func (s *server) createProject(w http.ResponseWriter, r *http.Request, session string) {
	if !s.readForm(w, r) {
		return
	}
	form := newProjectFormOf(strings.TrimSpace(r.PostForm.Get("name")), strings.TrimSpace(r.PostForm.Get("displayName")))
	refuse := func(status int, field *formField, text sentence) {
		field.Error, field.Alert = text, true
		s.renderNewProject(w, r, status, form)
	}
	switch form.Name.Value {
	case "":
		refuse(http.StatusUnprocessableEntity, &form.Name, sentence{plain("Enter a name for the project.")})
		return
	case reservedProject:
		refuse(http.StatusUnprocessableEntity, &form.Name, sentence{plain("Choose another name: the console uses "), mono("/projects/new"), plain(" for this form.")})
		return
	}

	p, err := s.svc.CreateProject(r.Context(), form.Name.Value, form.DisplayName.Value)
	var fieldErr *app.FieldError
	switch {
	case err == nil:
		http.Redirect(w, r, "/projects/"+url.PathEscape(p.ID)+"?created=1", http.StatusSeeOther)
	case errors.Is(err, service.ErrProjectExists):
		refuse(http.StatusConflict, &form.Name, sentence{plain("A project called "), mono(form.Name.Value), plain(" already exists.")})
	case errors.As(err, &fieldErr) && fieldErr.Field == "displayName":
		refuse(http.StatusUnprocessableEntity, &form.DisplayName, sentence{plain("The display name " + fieldErr.Message + ".")})
	case errors.As(err, &fieldErr):
		refuse(http.StatusUnprocessableEntity, &form.Name, sentence{plain("The name " + strings.TrimPrefix(fieldErr.Message, `"`+form.Name.Value+`" `) + ".")})
	default:
		s.serverError(w, r, "create project", err)
	}
}

// ---- A project's settings ------------------------------------------------------------

// projectExtras is what a response adds to the stored facts on a project's settings page:
// what was typed in a refused form, and the sentences about what happened.
type projectExtras struct {
	Notice, Alert sentence
	Name          *formField // the display name form, as typed
	AddEnv        *formField
	Backups       *formField     // the "Backups go to" select's refusal and the choice that was posted
	Delete        *projectDelete // the Delete project section, with its refusal
	Token         *projectTokenPost
}

// projectTokenPost is what the Deploy token form posted and what came of it: the fields as typed with the
// refusal under the one at fault, or the token that was made (shown once).
type projectTokenPost struct {
	Name, Expires, To formField
	Made              *deployTokenView
	MadeIn            string // the environment of the token made, "" for every environment
}

// settingsPage draws a project's settings page with the given status. An unknown
// project is the not-found sentence inside the shell (404).
func (s *server) settingsPage(w http.ResponseWriter, r *http.Request, status int, id string, extra projectExtras) {
	ctx := r.Context()
	p, err := s.svc.Project(ctx, id)
	if errors.Is(err, service.ErrProjectNotFound) {
		s.projectGone(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read project", err)
		return
	}
	sums, err := s.svc.ListAppsIn(ctx, id, "")
	if err != nil {
		s.serverError(w, r, "list apps of project", err)
		return
	}
	pv, err := s.svc.Previews(ctx, id)
	if err != nil {
		s.serverError(w, r, "read the previews of a project", err)
		return
	}
	byEnv := map[string][]projectApp{}
	for _, sum := range sums {
		link := projectApp{Name: cmpName(sum), Href: "/apps/" + url.PathEscape(sum.App.ID)}
		byEnv[sum.Place.Environment] = append(byEnv[sum.Place.Environment], link)
	}

	base := "/projects/" + url.PathEscape(id)
	v := &projectView{ID: id, Display: p.DisplayName, Notice: extra.Notice, Alert: extra.Alert,
		Name:     formField{ID: "displayName", Value: p.DisplayName},
		AddEnv:   formField{ID: "environment"},
		Previews: previewsSummaryOf(id, pv.Settings),
		Delete:   projectDelete{Offered: id != app.DefaultProject, Action: base + "/delete", ID: id}}
	if extra.Name != nil {
		v.Name = *extra.Name
	}
	if extra.AddEnv != nil {
		v.AddEnv = *extra.AddEnv
	}
	dests, err := s.svc.ListBackupDestinations(ctx)
	if err != nil {
		s.serverError(w, r, "list backup destinations", err)
		return
	}
	v.Backups = projectBackupsOf(dests, p.BackupDestination, extra.Backups)
	who := principalOr(ctx)
	level := who.ProjectLevel(id, s.now())
	if _, ok := service.PrincipalFrom(ctx); ok {
		v.Delete.Offered = v.Delete.Offered && who.Admin()
	}
	if v.ReadOnly = level < service.LevelMaintain; v.ReadOnly {
		v.Backups = nil
	}
	v.DeployToken = s.deployTokenOf(r, p, who, level, extra.Token)
	if extra.Delete != nil {
		v.Delete.Open, v.Delete.Error, v.Delete.Notice, v.Delete.Apps = extra.Delete.Open, extra.Delete.Error, extra.Delete.Notice, extra.Delete.Apps
	}
	for _, e := range p.Environments {
		ev := envView{Name: e.Name, Apps: byEnv[e.Name], Action: base + "/environments/" + url.PathEscape(e.Name) + "/delete"}
		if e.Preview != nil {
			ev.Preview = &previewRow{Expires: clockOf(s.now(), e.Preview.ExpiresAt), CloseHref: base + "/previews/" + url.PathEscape(e.Name) + "/close"}
		}
		switch {
		case id == app.DefaultProject && e.Name == app.DefaultEnvironment:
			ev.Note = "Apps that existed before projects live here, so it can't be deleted."
		case len(ev.Apps) > 0:
			ev.Offer, ev.Reason = true, "Move or delete its "+appCount(len(ev.Apps))+" first."
		default:
			ev.Offer = true
		}
		if ev.Offer && level < projectLevelFor(e.Name) { // a preview is closed at deploy, an environment at maintain
			ev.Offer = false
		}
		v.Envs = append(v.Envs, ev)
	}

	head, err := s.shellPage(r, p.DisplayName+" settings", navProjects, crumb{Label: p.DisplayName, Href: base}, crumb{Label: "Settings"})
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	s.render(w, status, "projects", projectsPage{pageData: head, Project: v})
}

// deployTokenOf is the Deploy token section for who, whose level in the project is level: nil when they
// deploy in none of its environments (or only look at it), the form for a maintainer, a sentence about where
// to make one below that. post is the form as posted, nil on a plain visit; its refusal is drawn even when the
// person has since lost the right to deploy anywhere.
func (s *server) deployTokenOf(r *http.Request, p service.Project, who service.Principal, level service.Level, post *projectTokenPost) *projectDeployToken {
	envs := deployableEnvironments(who, p, s.now())
	if len(envs) == 0 && post == nil {
		return nil // a refusal is still drawn for a person whose page was stale: it says why
	}
	t := &projectDeployToken{ID: p.ID, Form: level >= service.LevelMaintain, Envs: envs, URL: s.consoleURL(r),
		Name: formField{ID: "token-name"}, Expires: formField{ID: "token-expires"}, To: formField{ID: "token-environment"}}
	if post != nil {
		t.Name, t.Expires, t.To, t.Made, t.MadeIn = post.Name, post.Expires, post.To, post.Made, post.MadeIn
		t.ToGone = t.To.Value != "" && !slices.Contains(envs, t.To.Value)
	}
	return t
}

// mayMakeProjectToken says whether the person can make a deploy token for a whole project from its
// settings: they maintain it and deploy in at least one of its environments.
func (s *server) mayMakeProjectToken(ctx context.Context, project string) bool {
	who := principalOr(ctx)
	if who.ProjectLevel(project, s.now()) < service.LevelMaintain {
		return false
	}
	p, err := s.svc.Project(ctx, project)
	return err == nil && len(deployableEnvironments(who, p, s.now())) > 0
}

// projectBackupsOf is the "Backups go to" section: nil with fewer than two destinations unless the project
// already has a default of its own (a project must be able to go back to the installation's). chosen is the
// posted select after a refusal, nil otherwise.
func projectBackupsOf(dests []service.DestinationView, current string, posted *formField) *projectBackups {
	if len(dests) < 2 && current == "" {
		return nil
	}
	selected := current
	field := formField{ID: "backupDestination"}
	if posted != nil {
		selected, field = posted.Value, *posted
	}
	installDefault := ""
	for _, d := range dests {
		if d.IsDefault {
			installDefault = d.Name
		}
	}
	label := "The installation's default"
	if installDefault != "" {
		label += " (" + installDefault + ")"
	}
	b := &projectBackups{Selected: selected, Field: field, Options: []projectDestOption{{Value: "", Label: label, Selected: selected == ""}}}
	for _, d := range dests {
		b.Options = append(b.Options, projectDestOption{Value: d.Name, Label: d.Name, Selected: d.Name == selected})
	}
	return b
}

// cmpName is the name an app goes by in its environment.
func cmpName(sum service.AppSummary) string {
	if sum.Place.Name != "" {
		return sum.Place.Name
	}
	return sum.App.ID
}

// projectGone is the shell with "There's no project called x." (404).
func (s *server) projectGone(w http.ResponseWriter, r *http.Request, id string) {
	head, err := s.shellPage(r, id, navProjects, crumb{Label: "Projects", Href: "/projects"}, crumb{Label: id})
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	s.render(w, http.StatusNotFound, "projects", projectsPage{pageData: head,
		Gone: sentence{plain("There's no project called "), mono(id), plain(".")}})
}

// showProjectSettings answers GET /projects/{project}/settings. ?saved=1 is the calm
// sentence after the display name's post redirects here.
func (s *server) showProjectSettings(w http.ResponseWriter, r *http.Request, session string) {
	var extra projectExtras
	switch q := r.URL.Query(); {
	case q.Get("saved") == "1":
		extra.Notice = sentence{plain("Display name saved.")}
	case q.Get("saved") == "previews":
		extra.Notice = sentence{plain("Preview settings saved.")}
	case q.Get("saved") == "backups":
		extra.Notice = sentence{plain("Where this project's backups go is saved. Their jobs use it from the next run.")}
	case labelName.MatchString(q.Get("closed")):
		extra.Notice = sentence{plain("Closed "), mono(q.Get("closed")), plain(": its apps and the environment are deleted.")}
	}
	s.settingsPage(w, r, http.StatusOK, r.PathValue("project"), extra)
}

// updateProject answers POST /projects/{project}: the display name. The name
// itself never changes, since it is part of each app's ID.
func (s *server) updateProject(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("project")
	if !s.readForm(w, r) {
		return
	}
	typed := strings.TrimSpace(r.PostForm.Get("displayName"))
	_, err := s.svc.SetProjectDisplayName(r.Context(), id, typed)
	var fieldErr *app.FieldError
	switch {
	case err == nil:
		http.Redirect(w, r, "/projects/"+url.PathEscape(id)+"/settings?saved=1", http.StatusSeeOther)
	case errors.Is(err, service.ErrProjectNotFound):
		s.projectGone(w, r, id)
	case errors.As(err, &fieldErr):
		f := formField{ID: "displayName", Value: typed, Alert: true, Error: sentence{plain("The display name " + fieldErr.Message + ".")}}
		s.settingsPage(w, r, http.StatusUnprocessableEntity, id, projectExtras{Name: &f})
	default:
		s.serverError(w, r, "set project display name", err)
	}
}

// updateProjectBackups answers POST /projects/{project}/backups (feature 052): the destination the project's
// backups go to when a policy names none, "" for the installation's default. It changes no app and deploys
// nothing; the backup jobs are pointed at it at once and use it from their next run.
func (s *server) updateProjectBackups(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("project")
	if !s.readForm(w, r) {
		return
	}
	typed := strings.TrimSpace(r.PostForm.Get("backupDestination"))
	_, err := s.svc.UpdateProject(r.Context(), id, service.ProjectChanges{BackupDestination: &typed})
	var fieldErr *app.FieldError
	switch {
	case err == nil:
		http.Redirect(w, r, "/projects/"+url.PathEscape(id)+"/settings?saved=backups", http.StatusSeeOther)
	case errors.Is(err, service.ErrProjectNotFound):
		s.projectGone(w, r, id)
	case errors.As(err, &fieldErr):
		f := formField{ID: "backupDestination", Value: typed, Alert: true, Error: sentence{plain(capital(fieldErr.Message) + ".")}}
		s.settingsPage(w, r, http.StatusUnprocessableEntity, id, projectExtras{Backups: &f})
	case strings.HasPrefix(err.Error(), "saved, but"):
		s.log.Warn("project backup destination saved, jobs not repointed", "project", id, "error", err)
		s.settingsPage(w, r, http.StatusBadGateway, id, projectExtras{Alert: sentence{plain(repointWords(err, "Save again to finish."))}})
	default:
		s.serverError(w, r, "set the project's backup destination", err)
	}
}

// createProjectDeployToken answers POST /projects/{project}/deploy-token (task kptz): a deploy token for
// the project, or for one of its environments, made as Settings › API tokens makes one with Deploy only and
// no app name. It answers the settings page itself, status 200, with the token: it is shown once, so a
// redirect would lose it. A refusal draws the page again under the field it is about, as Settings' words.
func (s *server) createProjectDeployToken(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("project")
	if !s.readForm(w, r) {
		return
	}
	name, expires, environment := strings.TrimSpace(r.PostFormValue("name")), r.PostFormValue("expires"), strings.TrimSpace(r.PostFormValue("environment"))
	post := &projectTokenPost{
		Name: formField{ID: "token-name", Value: name}, Expires: formField{ID: "token-expires", Value: expires},
		To: formField{ID: "token-environment", Value: environment}}
	refuse := func(field *formField, text string) {
		field.Error, field.Alert = sentence{plain(text)}, true
		s.settingsPage(w, r, http.StatusUnprocessableEntity, id, projectExtras{Token: post})
	}

	expiresAt, ok := tokenExpiry(expires)
	if !ok {
		refuse(&post.Expires, "The expiry must be a date.")
		return
	}
	scope := &service.TokenScope{Project: id, Environment: environment}
	created, err := s.auth.CreateScopedAPIToken(r.Context(), callerID(r.Context()), name, expiresAt, scope)
	var notAllowed *service.NotAllowedError
	if err == nil {
		// The form comes back empty: what was typed is now a token.
		made := &projectTokenPost{Made: &deployTokenView{Name: created.Info.Name, Value: created.Token}, MadeIn: environment,
			Name: formField{ID: post.Name.ID}, Expires: formField{ID: post.Expires.ID}, To: formField{ID: post.To.ID}}
		s.settingsPage(w, r, http.StatusOK, id, projectExtras{Token: made})
		return
	}
	if errors.As(err, &notAllowed) {
		// A stale page: the person's role has changed since it was drawn.
		if environment != "" {
			refuse(&post.To, "You don't deploy in "+environment+", so a token can't either.")
		} else {
			refuse(&post.To, "You don't deploy in any environment of "+id+", so a token can't either.")
		}
		return
	}
	field, text, refused := tokenRefusal(err, scope)
	switch {
	case refused && field == tokenFieldProject:
		s.projectGone(w, r, id)
	case refused && field == tokenFieldName:
		refuse(&post.Name, text)
	case refused && field == tokenFieldExpires:
		refuse(&post.Expires, text)
	case refused && field == tokenFieldEnvironment:
		refuse(&post.To, text)
	default:
		s.serverError(w, r, "create project deploy token", err)
	}
}

// addEnvironment answers POST /projects/{project}/environments.
func (s *server) addEnvironment(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("project")
	if !s.readForm(w, r) {
		return
	}
	typed := strings.TrimSpace(r.PostForm.Get("environment"))
	refuse := func(status int, text sentence) {
		f := formField{ID: "environment", Value: typed, Alert: true, Error: text}
		s.settingsPage(w, r, status, id, projectExtras{AddEnv: &f})
	}
	if typed == "" {
		refuse(http.StatusUnprocessableEntity, sentence{plain("Enter a name for the environment.")})
		return
	}
	env, err := s.svc.CreateEnvironment(r.Context(), id, typed)
	var fieldErr *app.FieldError
	var limitErr *service.PreviewLimitError
	switch {
	case err == nil:
		// The project's page, with the new environment's tab current.
		http.Redirect(w, r, "/projects/"+url.PathEscape(id)+"?env="+url.QueryEscape(env.Name), http.StatusSeeOther)
	case errors.Is(err, service.ErrProjectNotFound):
		s.projectGone(w, r, id)
	case errors.Is(err, service.ErrEnvironmentExists):
		refuse(http.StatusConflict, sentence{plain("This project already has an environment called "), mono(typed), plain(".")})
	case errors.As(err, &limitErr):
		// A name of the form pr-<n> is a preview, and the project is at its limit (feature 049).
		refuse(http.StatusConflict, sentence{plain(upperFirst(limitErr.Error()) + ".")})
	case errors.As(err, &fieldErr):
		msg := "The name " + strings.TrimPrefix(fieldErr.Message, `"`+typed+`" `)
		if !strings.HasPrefix(fieldErr.Message, `"`+typed+`" `) {
			msg = upperFirst(fieldErr.Message) // the reserved pr- prefix's message names no value
		}
		refuse(http.StatusUnprocessableEntity, sentence{plain(msg + ".")})
	default:
		s.serverError(w, r, "add environment", err)
	}
}

// deleteEnvironment answers POST /projects/{project}/environments/{environment}/delete.
// An environment that is already gone is what was asked for.
func (s *server) deleteEnvironment(w http.ResponseWriter, r *http.Request, session string) {
	id, name := r.PathValue("project"), r.PathValue("environment")
	err := s.svc.DeleteEnvironment(r.Context(), id, name)
	switch {
	case err == nil, errors.Is(err, service.ErrEnvironmentNotFound):
		http.Redirect(w, r, "/projects/"+url.PathEscape(id)+"/settings", http.StatusSeeOther)
	case errors.Is(err, service.ErrProjectNotFound):
		s.projectGone(w, r, id)
	case errors.Is(err, service.ErrNotEmpty):
		s.settingsPage(w, r, http.StatusConflict, id, projectExtras{Alert: refusedWithApps(sentence{plain("Can't delete "), mono(name), plain(": ")}, err)})
	case errors.Is(err, service.ErrProtected):
		s.settingsPage(w, r, http.StatusConflict, id, projectExtras{Alert: sentence{plain("Can't delete "), mono(name),
			plain(": apps that existed before projects live there, and their IDs depend on it.")}})
	default:
		s.serverError(w, r, "delete environment", err)
	}
}

// refusedWithApps is lead followed by the apps a *service.NotEmptyError names.
func refusedWithApps(lead sentence, err error) sentence {
	out := join(lead, plainS("it still has "))
	var ne *service.NotEmptyError
	if !errors.As(err, &ne) {
		return join(out, plainS("apps."))
	}
	out = join(out, plainS(appCount(len(ne.AppIDs))+": "))
	for i, id := range ne.AppIDs {
		if i > 0 {
			out = append(out, plain(", "))
		}
		out = append(out, mono(id))
	}
	return append(out, plain(". Move or delete them first."))
}

// deleteProject answers POST /projects/{project}/delete. The form must carry the
// project's name as "confirm", exactly, as deleting an app does; the script only
// keeps the button off until it matches. Success goes to Apps, which says so.
func (s *server) deleteProject(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("project")
	if !s.readForm(w, r) {
		return
	}
	if r.PostForm.Get("confirm") != id {
		s.settingsPage(w, r, http.StatusUnprocessableEntity, id, projectExtras{Delete: &projectDelete{Open: true,
			Error: sentence{plain("Type "), mono(id), plain(" to confirm.")}}})
		return
	}
	err := s.svc.DeleteProject(r.Context(), id)
	switch {
	case err == nil, errors.Is(err, service.ErrProjectNotFound):
		http.Redirect(w, r, "/apps?projectDeleted="+url.QueryEscape(id), http.StatusSeeOther)
	case errors.Is(err, service.ErrNotEmpty):
		var ne *service.NotEmptyError
		del := projectDelete{Open: true, Notice: sentence{plain("This project still has apps, so nothing was deleted. Move or delete them first.")}}
		if errors.As(err, &ne) {
			for _, appID := range ne.AppIDs {
				del.Apps = append(del.Apps, projectApp{Name: appID, Href: "/apps/" + url.PathEscape(appID)})
			}
		}
		s.settingsPage(w, r, http.StatusConflict, id, projectExtras{Delete: &del})
	case errors.Is(err, service.ErrProtected):
		s.settingsPage(w, r, http.StatusConflict, id, projectExtras{Delete: &projectDelete{Open: true,
			Notice: sentence{plain("This project can't be deleted: apps that existed before projects live in it.")}}})
	default:
		s.serverError(w, r, "delete project", err)
	}
}
