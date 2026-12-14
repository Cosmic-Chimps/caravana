package ui

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// maxNewAppName is the longest name the New app form accepts. The form makes
// one service named like the app, and Nomad's service name <app>-<service>
// may have 63 characters at most, so the name can have 31.
const maxNewAppName = 31

// formField is one input of a form: what it holds, and what is wrong with it.
type formField struct {
	ID    string // the input's element ID, which the error's ID derives from
	Value string
	Error sentence // empty when nothing is wrong
	Alert bool     // the first error of the form is announced; the others only show
}

// newAppForm is the New app form with what was typed. Notice is an error that
// isn't about one field (Nomad is down, say). SavedID is set when the app was
// saved but its first deploy didn't start: the name is taken now, so the form
// points at the app's own Deployments tab, which can try again. Focus names
// the input that gets the cursor: the first one with an error.
type newAppForm struct {
	Name, Image, Port, Domain, Health formField
	// Place is the project and environment the app goes in (feature 019). Only
	// its Value is set until the page is drawn, which lists the options.
	Place   placeChoice
	Notice  sentence
	SavedID string
	Focus   string
	// GitHub makes this the "From a GitHub repository" form (feature 020): it
	// posts to /apps/new/github, asks for an image on ghcr.io and has one button.
	GitHub bool
	// Git makes this the "Build from Git" form (feature 050): it posts to /apps/new/git and
	// asks for a repository to build, with the Repository, Branch, Folder, Dockerfile and
	// Access inputs besides the image to push to. Access holds "public", "deploy-key" or "token".
	Git                                            bool
	Repository, Branch, Folder, Dockerfile, Access formField
	// Site makes this the "Static site" form (feature 064): it posts multipart to /apps/new/site, asks for
	// the file to upload and a domain, and has one button. SiteFile holds the file input's error (the
	// browser never keeps the chosen file, so it has no value) and Kept the "Kept in" select's.
	Site          bool
	SiteFile      formField
	Kept          formField
	SinglePage    bool
	Destinations  []selectOption // drawn only with more than one
	DefaultKept   string         // the destination the project or installation would use: posted back, so a changed place keeps the rule
	NoDestination bool           // no backup destination exists: the tab says so and has no form
	CanAddKept    bool           // the viewer may add one (an admin)
	// FileAgain says the form came back for another field than the file: the hint asks for it again.
	FileAgain bool
}

// newForm is an empty form: every input has its ID, and the health check
// path starts at "/".
func newForm() newAppForm {
	return newAppForm{Name: formField{ID: "name"}, Image: formField{ID: "image"}, Port: formField{ID: "port"},
		Domain: formField{ID: "domain"}, Health: formField{ID: "healthPath", Value: "/"},
		Repository: formField{ID: "repository"}, Branch: formField{ID: "branch"}, Folder: formField{ID: "folder"},
		Dockerfile: formField{ID: "dockerfile"}, Access: formField{ID: "access", Value: app.BuildAccessPublic},
		SiteFile: formField{ID: "site"}, Kept: formField{ID: "destination"}}
}

// fields lists the inputs in the order they show, with the names of their form values.
func (f *newAppForm) fields() []struct {
	Name  string
	Field *formField
} {
	return []struct {
		Name  string
		Field *formField
	}{{"name", &f.Name}, {"site", &f.SiteFile}, {"repository", &f.Repository}, {"branch", &f.Branch}, {"folder", &f.Folder},
		{"dockerfile", &f.Dockerfile}, {"access", &f.Access}, {"image", &f.Image}, {"port", &f.Port},
		{"domain", &f.Domain}, {"healthPath", &f.Health}, {"destination", &f.Kept}}
}

// markFirstError chooses which error is announced and which field is focused.
func (f *newAppForm) markFirstError() {
	for _, in := range f.fields() {
		if len(in.Field.Error) > 0 {
			in.Field.Alert, f.Focus = true, in.Name
			return
		}
	}
}

// fieldFor is the input an error about the app's field path belongs to, or
// nil for a path the form has no input for (data-model, "Validation rules
// added"). The form makes one service, services[0].
func (f *newAppForm) fieldFor(path string) *formField {
	switch {
	case path == "id", path == "services[0].name":
		return &f.Name
	case path == "services[0].image":
		return &f.Image
	case strings.HasPrefix(path, "services[0].ports["):
		return &f.Port
	case strings.HasPrefix(path, "services[0].domains["), path == "domain": // "domain": a static site's, named by DeploySite
		return &f.Domain
	case strings.HasPrefix(path, "services[0].health"):
		return &f.Health
	case path == "services[0].build.repository":
		return &f.Repository
	case path == "services[0].build.branch":
		return &f.Branch
	case path == "services[0].build.path":
		return &f.Folder
	case path == "services[0].build.dockerfile":
		return &f.Dockerfile
	case path == "services[0].build.access":
		return &f.Access
	case path == "destination":
		return &f.Kept
	case strings.HasPrefix(path, "services[0].site"):
		return &f.SiteFile
	}
	return nil
}

// newAppPage is the whole New app page.
type newAppPage struct {
	pageData
	Form    newAppForm
	Compose *composeView  // set on the Compose file tab
	Result  *githubResult // set on the answer to a created GitHub app: the token and the workflow
	// Templates is the "From a template" tab (feature 035).
	Templates *templateGrid
}

// query is what the tabs add to their links so the chosen environment stays
// chosen: "" for Default's production.
func (p newAppPage) query() string {
	if p.Templates != nil {
		return placeValues(p.Templates.Place).Encode()
	}
	if p.Compose != nil {
		return p.Compose.Place.Query()
	}
	return p.Form.Place.Query()
}

// ImageHref and ComposeHref are the tabs' addresses. Each is one string, so the
// template escapes it as an address and leaves its query alone.
func (p newAppPage) ImageHref() string {
	if q := p.query(); q != "" {
		return "/apps/new?" + q
	}
	return "/apps/new"
}

func (p newAppPage) ComposeHref() string {
	if q := p.query(); q != "" {
		return "/apps/new?from=compose&" + q
	}
	return "/apps/new?from=compose"
}

func (p newAppPage) GitHubHref() string {
	if q := p.query(); q != "" {
		return "/apps/new?from=github&" + q
	}
	return "/apps/new?from=github"
}

// GitHref is the address of the "Build from Git" tab (feature 050).
func (p newAppPage) GitHref() string {
	if q := p.query(); q != "" {
		return "/apps/new?from=git&" + q
	}
	return "/apps/new?from=git"
}

// SiteHref is the address of the "Static site" tab (feature 064).
func (p newAppPage) SiteHref() string {
	if q := p.query(); q != "" {
		return "/apps/new?from=site&" + q
	}
	return "/apps/new?from=site"
}

// TemplatesHref is the address of the "From a template" tab.
func (p newAppPage) TemplatesHref() string {
	if q := p.query(); q != "" {
		return "/apps/new?from=template&" + q
	}
	return "/apps/new?from=template"
}

// showNewApp answers GET /apps/new.
func (s *server) showNewApp(w http.ResponseWriter, r *http.Request, session string) {
	// A person who can't make an app anywhere has nothing to do here (feature 053).
	if who, ok := service.PrincipalFrom(r.Context()); ok && !s.mayCreateApps(r.Context(), who) {
		s.message(w, r, http.StatusForbidden, "Not allowed", "You can't do this here", "Making an app needs the maintain role in a project. Ask an owner or an admin.")
		return
	}
	asked := placeAsked(r.URL.Query())
	if r.URL.Query().Get("from") == "compose" {
		v := newComposeView("")
		v.Place.Value = asked
		s.drawCompose(w, r, http.StatusOK, v)
		return
	}
	if r.URL.Query().Get("from") == "template" {
		s.showTemplateGrid(w, r)
		return
	}
	form := newForm()
	form.Place.Value = asked
	form.GitHub = r.URL.Query().Get("from") == "github"
	form.Site = r.URL.Query().Get("from") == "site"
	if form.Git = r.URL.Query().Get("from") == "git"; form.Git {
		form.Branch.Value = app.DefaultBuildBranch
	}
	s.renderNewApp(w, r, http.StatusOK, form)
}

// renderNewApp draws the page, or, for an htmx request, just the form: htmx
// swaps it in place of the old one, so errors appear where the form was.
func (s *server) renderNewApp(w http.ResponseWriter, r *http.Request, status int, form newAppForm) {
	pl, err := s.loadPlaces(r.Context())
	if err != nil {
		s.serverError(w, r, "list projects", err)
		return
	}
	refusal := form.Place.Error
	form.Place = pl.choice(form.Place.Value)
	form.Place.Error = refusal
	if form.Site {
		if err := s.fillSiteForm(r.Context(), &form); err != nil {
			s.serverError(w, r, "list backup destinations", err)
			return
		}
	}
	if r.Header.Get("HX-Request") == "true" {
		var buf bytes.Buffer
		if err := s.pages["newapp"].ExecuteTemplate(&buf, "newapp-form", form); err != nil {
			s.serverError(w, r, "render new app form", err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_, _ = w.Write(buf.Bytes())
		return
	}
	head, err := s.shellPage(r, "New app", navHome, crumb{Label: "New app"})
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	s.render(w, status, "newapp", newAppPage{pageData: head, Form: form})
}

// Which button of New app was pressed: "Create and deploy" (the default) or
// "Create without deploying" (feature 019.5). Each is a submit button named
// "action", so both work without script.
const (
	actionDeploy = "deploy"
	actionCreate = "create"
)

// createApp answers POST /apps: it builds the app of data-model.md's
// "Validation rules added" from the form and creates it, with trigger
// console. Success goes to the new app's Deployments tab; any problem draws
// the form again with what was typed and the errors under their fields.
// With action=create the app is only saved (CreateAppOnly), with what was
// filled in, or with nothing but its name, and the page it lands on says
// nothing is deployed yet.
func (s *server) createApp(w http.ResponseWriter, r *http.Request, session string) {
	if err := r.ParseForm(); err != nil {
		s.message(w, r, http.StatusBadRequest, "Bad request", "That form couldn't be read.", "Go back and try again.")
		return
	}
	val := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	form := newForm()
	form.Name.Value, form.Image.Value = val("name"), val("image")
	form.Port.Value, form.Domain.Value, form.Health.Value = val("port"), val("domain"), val("healthPath")

	form.Place.Value = val("place")

	deployNow := r.PostForm.Get("action") != actionCreate
	a, ok := buildNewApp(&form, deployNow)
	pl, err := s.loadPlaces(r.Context())
	if err != nil {
		s.serverError(w, r, "list projects", err)
		return
	}
	place, refusal, placed := pl.placeFor(form.Place.Value, form.Name.Value)
	if !placed {
		form.Place.Error, ok = refusal, false
	}
	if !ok {
		form.markFirstError()
		s.renderNewApp(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	a.ID = place.ID()

	if deployNow {
		_, err = s.svc.CreateApp(r.Context(), a, app.TriggerConsole)
	} else {
		_, err = s.svc.CreateAppOnly(r.Context(), a)
	}
	if err == nil {
		to := "/apps/" + a.ID + "/deployments"
		if !deployNow {
			to = "/apps/" + a.ID + "?created=1"
		}
		if r.Header.Get("HX-Request") == "true" {
			// htmx would follow a redirect inside the form's place; this makes the browser go there.
			w.Header().Set("HX-Redirect", to)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}

	status, ok := refuseNewApp(&form, a.ID, err)
	if !ok {
		s.serverError(w, r, "create app from the console", err)
		return
	}
	form.markFirstError()
	s.renderNewApp(w, r, status, form)
}

// buildNewApp turns what was typed into the app: one service named like the
// app. Without a port it is a worker, and the domain and health path are not
// part of it. It reports the problems only the form can see (empty or
// misspelled values, a domain with no port) on their fields, and ok is false
// then; the app's own rules are checked by the service.
//
// An image is needed to deploy. When the app is only being created
// (deployNow false) it may be left out, and the app is then only its name; a
// port or a domain without an image to belong to is refused rather than
// dropped.
func buildNewApp(f *newAppForm, deployNow bool) (a app.App, ok bool) {
	ok = true
	if f.Image.Value == "" {
		switch {
		case deployNow:
			f.Image.Error, ok = sentence{plain("Add an image to deploy now, or create the app without deploying.")}, false
		case f.Port.Value != "" || f.Domain.Value != "":
			f.Image.Error, ok = sentence{plain("Add the image the port and domain belong to, or clear them to create the app by name only.")}, false
		}
	}
	port, named := f.checkNamePort()
	if !ok || !named {
		return app.App{}, false
	}

	if f.Image.Value == "" {
		// Only a name: the app has no services until a deploy brings them.
		return app.App{ID: f.Name.Value, Source: app.Source{Kind: app.SourceImage}, Services: []app.Service{}}, true
	}

	svc := app.Service{Name: f.Name.Value, Image: f.Image.Value}
	f.addPort(&svc, port)
	return app.App{ID: f.Name.Value, Source: app.Source{Kind: app.SourceImage}, Services: []app.Service{svc}}, true
}

// checkName checks the name, which every tab of New app asks the same way. A problem is put on the
// field and ok is false.
func (f *newAppForm) checkName() (ok bool) {
	switch name := f.Name.Value; {
	case name == "":
		f.Name.Error = sentence{plain("Enter a name for the app.")}
	case len(name) > maxNewAppName:
		f.Name.Error = sentence{plain("Use at most " + strconv.Itoa(maxNewAppName) + " characters: the service takes the same name, and Nomad allows 63 for the two together.")}
	}
	return len(f.Name.Error) == 0
}

// checkNamePort checks what every tab of New app asks the same way: the name, the port, and that a
// domain has a port to go to. A problem is put on its field and ok is false. port is 0 for none.
func (f *newAppForm) checkNamePort() (port int, ok bool) {
	ok = f.checkName()
	refuse := func(field *formField, text string) {
		field.Error, ok = sentence{plain(text)}, false
	}
	if f.Port.Value != "" {
		n, err := strconv.Atoi(f.Port.Value)
		if err != nil || n < 1 || n > 65535 {
			refuse(&f.Port, "Enter a number from 1 to 65535.")
		} else {
			port = n
		}
	}
	if f.Domain.Value != "" && f.Port.Value == "" {
		refuse(&f.Domain, "A domain needs a port to send traffic to.")
	}
	return port, ok
}

// addPort gives svc the port, domain and health check the form describes. Without a port the service
// is a worker: the domain and the health path are not part of it.
func (f *newAppForm) addPort(svc *app.Service, port int) {
	if port == 0 {
		return
	}
	svc.Ports = []app.Port{{Name: "http", ContainerPort: port}}
	if f.Domain.Value != "" {
		svc.Domains = []app.Domain{{Host: f.Domain.Value, Port: "http"}}
	}
	// A service with a port needs a health check; an empty path is a TCP check.
	svc.Health = &app.HealthCheck{Path: f.Health.Value}
}

// refuseNewApp says what a failed create looks like on the form: errors on
// the fields they are about, or a sentence for the form, and the HTTP status.
// ok is false for errors the form has no words for.
func refuseNewApp(f *newAppForm, id string, err error) (status int, ok bool) {
	var fieldErr *app.FieldError
	var imageErr *deploy.ImageError
	var deployErr *service.DeployError

	// Once the app is saved, the name is taken: the form points at the
	// Deployments tab, where the failed attempt is recorded and a new try is a Deploy.
	if errors.As(err, &deployErr) {
		f.SavedID = id
	}
	onField := func(path, message string) bool {
		field := f.fieldFor(path)
		if field == nil {
			return false
		}
		field.Error = sentence{plain(message)}
		return true
	}

	var refusal *service.RefusalError
	switch {
	case errors.Is(err, service.ErrAppExists):
		f.Name.Error = takenSentence(id)
		return http.StatusUnprocessableEntity, true
	case buildRefused(err):
		// A built service's refusals (feature 050): at the image or the access when the form has them.
		status, words, field, _ := buildRefusal(err)
		if !errors.As(err, &refusal) || !f.fieldFor(field).setError(words) {
			f.Notice = words
		}
		return status, true
	case errors.Is(err, service.ErrProjectNotFound), errors.Is(err, service.ErrEnvironmentNotFound):
		// The environment was deleted after the form was drawn.
		f.Place.Error = sentence{plain("That environment doesn't exist any more. Choose another.")}
		return http.StatusUnprocessableEntity, true
	case errors.As(err, &fieldErr):
		if !onField(fieldErr.Field, fieldMessage(fieldErr.Field, fieldErr.Message)) {
			f.Notice = sentence{plain("caravana can't deploy this app: "), mono(fieldErr.Field), plain(" " + fieldErr.Message)}
		}
		return http.StatusUnprocessableEntity, true
	case errors.As(err, &imageErr):
		status = http.StatusUnprocessableEntity
		if !errors.Is(err, deploy.ErrImageNotFound) && !errors.Is(err, deploy.ErrRegistryAuth) {
			status = http.StatusBadGateway // the registry couldn't answer: not the typed value's fault
		}
		if !onField(imageErr.Field, imageErr.Error()) {
			f.Notice = sentence{plain(imageErr.Error())}
		}
		return status, true
	case errors.Is(err, deploy.ErrJobConflict):
		if foreignJob(err.Error()) {
			f.Notice = sentence{plain("A job with this name already exists in Nomad and caravana didn't create it, so nothing was deployed. Stop that job in Nomad, or use another name.")}
		} else {
			f.Notice = sentence{plain("The Nomad job changed while deploying. Nothing was lost; try again.")}
		}
		return http.StatusConflict, true
	case errors.Is(err, deploy.ErrNomadRejected):
		f.Notice = sentence{plain("Nomad rejected the job: " + strings.TrimPrefix(err.Error(), "nomad rejected the job: "))}
		return http.StatusBadGateway, true
	case errors.Is(err, deploy.ErrNomadUnavailable):
		if service.NomadTimedOut(err.Error()) {
			f.Notice = sentence{plain(service.NomadTimedOutWords + ", so the deploy didn't start.")}
		} else {
			f.Notice = sentence{plain("Nomad couldn't be reached right now, so nothing was deployed.")}
		}
		return http.StatusBadGateway, true
	}
	return 0, false
}

// fieldMessage is a validation message as a sentence about its field. Most of
// the app's messages are a predicate ("is required", "must not contain
// spaces") that needs its subject; the ones that start with the quoted value
// already have one.
func fieldMessage(path, message string) string {
	if strings.HasPrefix(message, `"`) {
		return message
	}
	if strings.Contains(path, ".build.") && strings.HasPrefix(message, "the ") {
		return capitalize(message) // the repository's "the scheme ... is not supported" already has its subject
	}
	subject := "This value"
	switch {
	case strings.HasSuffix(path, ".build.repository"):
		subject = "The repository address"
	case strings.HasSuffix(path, ".build.branch"):
		subject = "The branch"
	case strings.HasSuffix(path, ".build.path"):
		subject = "The folder"
	case strings.HasSuffix(path, ".build.dockerfile"):
		subject = "The Dockerfile"
	case strings.HasSuffix(path, ".build.access"):
		subject = "The access"
	case strings.HasSuffix(path, ".build.hostKey"):
		subject = "The host key"
	case strings.HasSuffix(path, "image"):
		subject = "The image"
	case path == "id" || strings.HasSuffix(path, ".name"):
		subject = "The name"
	case strings.Contains(path, ".ports["):
		subject = "The port"
	case strings.Contains(path, ".domains["):
		subject = "The domain"
	case strings.HasSuffix(path, ".health.interval"):
		subject = "The check interval"
	case strings.HasSuffix(path, ".health.timeout"):
		subject = "The check timeout"
	case strings.HasSuffix(path, ".health.startPeriod"):
		subject = "The start-up time"
	case strings.Contains(path, ".health"):
		subject = "The health check path"
	case strings.Contains(path, ".env["):
		subject = "The variable name"
	case strings.HasSuffix(path, ".replicas"):
		subject = "The number of copies"
	case strings.HasSuffix(path, ".resources.cpuMHz"):
		subject = "The CPU"
	case strings.HasSuffix(path, ".resources.memoryMB"):
		subject = "The memory reservation"
	case strings.HasSuffix(path, ".resources.memoryMaxMB"):
		subject = "The memory ceiling"
	}
	return subject + " " + message
}
