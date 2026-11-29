package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/site"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Static sites in the console (feature 064, specs/064-static-sites/contracts/console.md): New app › Static
// site, and the upload form on a site app's Deployments tab. Both post multipart/form-data: the file is read
// whole (at most app.MaxSiteBytes), handed to Service.DeploySite, and never kept by the console.

const (
	// siteFormOverhead is what a multipart body may hold besides the file: its boundaries and the other fields.
	siteFormOverhead = 1 << 20
	// siteReadDeadline replaces the server's read timeout for these two routes: a 50 MB upload may be slow.
	siteReadDeadline = 10 * time.Minute
	// siteWriteDeadline is what the answer gets after the body is read: the deploy's own checks.
	siteWriteDeadline = 2 * time.Minute
	// siteFieldBytes bounds each text field of the form.
	siteFieldBytes = 4 << 10
)

// siteTooLarge is the sentence of an upload over the limit, said at the Site field.
func siteTooLarge() sentence {
	return plainS(fmt.Sprintf("The upload is more than %d MB.", app.MaxSiteBytes>>20))
}

// siteUpload is a posted site form: its text fields, and the file the form carried.
type siteUpload struct {
	fields      url.Values
	file        []byte
	contentType string
	// tooBig says the file is over the limit (its bytes were not all read).
	tooBig bool
	// placeAfterFile says the place field came after the file, which a browser's form never does: the
	// access rule reads the place before the file, so the post is refused.
	placeAfterFile bool
}

// readSiteUpload reads a multipart site form. It lifts the server's read deadline for the request and
// limits the body to the file's limit plus the form's overhead. A body that isn't a multipart form, or
// can't be read, is an error; a file over the limit is tooBig with what was read.
func readSiteUpload(w http.ResponseWriter, r *http.Request) (siteUpload, error) {
	rc := http.NewResponseController(w)
	// Best effort, as the API's upload does: a writer that can't change deadlines keeps the server's.
	_ = rc.SetReadDeadline(time.Now().Add(siteReadDeadline))
	_ = rc.SetWriteDeadline(time.Now().Add(siteReadDeadline + siteWriteDeadline))

	up := siteUpload{fields: url.Values{}}
	r.Body = http.MaxBytesReader(w, r.Body, app.MaxSiteBytes+siteFormOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		return up, err
	}
	sawFile := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return up, nil
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				up.tooBig = true
				return up, nil
			}
			return up, err
		}
		name := part.FormName()
		if name == "site" {
			sawFile = true
			data, err := io.ReadAll(io.LimitReader(part, app.MaxSiteBytes+1))
			var tooLarge *http.MaxBytesError
			switch {
			case errors.As(err, &tooLarge):
				up.tooBig = true
				return up, nil
			case err != nil:
				return up, err
			case len(data) > app.MaxSiteBytes:
				up.tooBig = true
				return up, nil
			}
			up.file, up.contentType = data, part.Header.Get("Content-Type")
			continue
		}
		value, err := readSiteField(part)
		if err != nil {
			return up, err
		}
		if name == "place" && sawFile {
			up.placeAfterFile = true
		}
		up.fields.Add(name, value)
	}
}

// readSiteField reads one text field of the form.
func readSiteField(part *multipart.Part) (string, error) {
	b, err := io.ReadAll(io.LimitReader(part, siteFieldBytes+1))
	if err != nil {
		return "", err
	}
	if len(b) > siteFieldBytes {
		return "", errors.New("a field of the form is too long")
	}
	return string(b), nil
}

// siteFormUnreadable draws the page a post that isn't a site form gets.
func (s *server) siteFormUnreadable(w http.ResponseWriter, r *http.Request) {
	s.message(w, r, http.StatusBadRequest, "Bad request", "That form couldn't be read.", "Go back and try again.")
}

// siteOf is the Site of the app's site service, and whether the app has one.
func siteOf(a app.App) (*app.Site, bool) {
	for _, svc := range a.Services {
		if svc.Site != nil {
			return svc.Site, true
		}
	}
	return nil, false
}

// siteShort is the first 8 hex digits of a site's archive: the console's name for the version.
func siteShort(st *app.Site) string {
	if len(st.Archive) > 8 {
		return st.Archive[:8]
	}
	return st.Archive
}

// siteFacts is "176 KB · 12 files", the size of the archive and how many files it holds.
func siteFacts(st *app.Site) string {
	files := "1 file"
	if st.Files != 1 {
		files = fmt.Sprintf("%d files", st.Files)
	}
	return humanBytes(st.Size) + " · " + files
}

// siteLine is the line of a history entry that deployed a site, in place of the image digest line.
type siteLine struct {
	Text string // "site a1b2c3d4 · 176 KB · 12 files"
	Full string // the whole SHA-256, for the title
}

// siteLineOf is the site a recorded definition served; nil for a deployment of anything else.
func siteLineOf(rec store.DeploymentRecord) *siteLine {
	if rec.Definition == nil {
		return nil
	}
	st, ok := siteOf(*rec.Definition)
	if !ok {
		return nil
	}
	return &siteLine{Text: "site " + siteShort(st) + " · " + siteFacts(st), Full: st.Archive}
}

// ---- New app › Static site -------------------------------------------------------------

// fillSiteForm gives the Static site form what it needs from the service: the backup destinations. With
// none the tab says so and draws no form. With several the "Kept in" select is drawn, on the one the
// project or the installation would use unless the post chose another.
func (s *server) fillSiteForm(ctx context.Context, f *newAppForm) error {
	// A refusal at the file says to choose it; the hint that asks for it again is for the other refusals.
	if len(f.SiteFile.Error) > 0 {
		f.FileAgain = false
	}
	list, err := s.svc.ListBackupDestinations(ctx)
	if err != nil {
		return err
	}
	who, known := service.PrincipalFrom(ctx)
	f.CanAddKept = !known || who.Admin()
	if len(list) == 0 {
		f.NoDestination = true
		return nil
	}
	// The place the page is drawn for decides the project's own default; a later change of the select
	// doesn't redraw the page, so the post sends what was preselected and a choice that is still it
	// is resolved again at the place the app goes in.
	probe := app.Place{Project: app.DefaultProject, Environment: app.DefaultEnvironment, Name: "site"}
	if project, environment, ok := strings.Cut(f.Place.Value, "/"); ok && f.Place.Value != homeValue {
		probe.Project, probe.Environment = project, environment
	}
	preselected, _, err := s.svc.BackupPlaces(ctx, probe.ID(), app.Backup{})
	if err != nil {
		return err
	}
	f.DefaultKept = preselected
	if len(list) < 2 {
		return nil
	}
	chosen := f.Kept.Value
	if !slices.ContainsFunc(list, func(d service.DestinationView) bool { return d.Name == chosen }) {
		chosen = preselected
	}
	for _, d := range list {
		label := d.Name
		if d.IsDefault {
			label += " (default)"
		}
		f.Destinations = append(f.Destinations, selectOption{Value: d.Name, Label: label, Selected: d.Name == chosen})
	}
	return nil
}

// createFromSite answers POST /apps/new/site: the file, a name, a domain and the single-page choice make
// a static site app, deployed at once. Success goes to the app's Deployments tab; a refusal draws the form
// again with what was typed (not the file: the browser keeps no file) and the message at its field.
func (s *server) createFromSite(w http.ResponseWriter, r *http.Request, session string) {
	up, err := readSiteUpload(w, r)
	if err != nil || up.placeAfterFile {
		s.siteFormUnreadable(w, r)
		return
	}
	val := func(name string) string { return strings.TrimSpace(up.fields.Get(name)) }
	form := newForm()
	form.Site = true
	form.Name.Value, form.Domain.Value = val("name"), val("domain")
	form.Place.Value = val("place")
	form.SinglePage = up.fields.Get("singlePage") != ""
	form.Kept.Value = val("destination")
	form.FileAgain = true

	ok := form.checkName()
	switch {
	case up.tooBig:
		form.SiteFile.Error, ok = siteTooLarge(), false
	case len(up.file) == 0:
		form.SiteFile.Error, ok = sentence{plain("Choose the site to upload: one HTML file, or a .zip or .tar.gz of the folder.")}, false
	}
	if form.Domain.Value == "" {
		form.Domain.Error, ok = sentence{plain("Enter the domain the site is served at.")}, false
	}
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
		status := http.StatusUnprocessableEntity
		if up.tooBig {
			status = http.StatusRequestEntityTooLarge
		}
		s.renderNewApp(w, r, status, form)
		return
	}

	id := place.ID()
	// A destination left on what the page preselected is resolved again at the place the app goes in.
	destination := form.Kept.Value
	if destination == up.fields.Get("destinationDefault") {
		destination = ""
	}
	single := form.SinglePage
	_, err = s.svc.DeploySite(r.Context(), id, bytes.NewReader(up.file), mediaTypeOf(up.contentType),
		service.SiteOptions{SinglePage: &single, Destination: destination, Domain: form.Domain.Value},
		service.Condition{IfNew: true}, app.TriggerConsole)
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/deployments", http.StatusSeeOther)
		return
	}

	status, known := refuseNewSite(&form, id, err)
	if !known {
		s.serverError(w, r, "create a static site from the console", err)
		return
	}
	form.markFirstError()
	s.renderNewApp(w, r, status, form)
}

// mediaTypeOf is the media type of a part's Content-Type header, without its parameters. It is only a
// hint: the bytes decide what the upload is.
func mediaTypeOf(header string) string {
	t, _, _ := strings.Cut(header, ";")
	return strings.TrimSpace(t)
}

// refuseNewSite says what a failed site create looks like on the form: the message at its field, or a
// sentence for the form, and the HTTP status. ok is false for an error the form has no words for.
func refuseNewSite(f *newAppForm, id string, err error) (status int, ok bool) {
	if status, words, field, known := siteRefusal(err); known {
		switch {
		case field == "site":
			f.SiteFile.Error = words
		case errors.Is(err, service.ErrNoBackupDestination):
			f.NoDestination = true
		default:
			f.Notice = words
		}
		return status, true
	}
	if status, ok := refuseNewApp(f, id, err); ok {
		return status, true
	}
	// A refusal every deploy can give (a DNS record that exists, a stopped app): said as the form's notice.
	if status, notice, ok := refuseDeploy(&deployForm{}, err); ok && len(notice) > 0 {
		f.Notice = notice
		return status, true
	}
	return 0, false
}

// siteRefusal words what refusing an upload looks like: the HTTP status, a sentence, and the field it is
// about ("site" for the file; "" for the form as a whole). ok is false for any other error.
func siteRefusal(err error) (status int, words sentence, field string, ok bool) {
	var refused *site.Error
	var tooLarge *http.MaxBytesError
	var stored *service.SiteStoreError
	var noDestination service.NoSiteDestinationError
	switch {
	case errors.As(err, &tooLarge):
		return http.StatusRequestEntityTooLarge, siteTooLarge(), "site", true
	case errors.As(err, &refused):
		if refused.Entry == "" {
			return http.StatusUnprocessableEntity, plainS(refused.Reason), "site", true
		}
		return http.StatusUnprocessableEntity, sentence{mono(refused.Entry), plain(" " + refused.Reason)}, "site", true
	case errors.As(err, &stored):
		return http.StatusBadGateway, plainS(stored.Error() + " Nothing was deployed."), "", true
	case errors.As(err, &noDestination), errors.Is(err, service.ErrNoBackupDestination):
		return http.StatusConflict, plainS(noDestination.Error()), "", true
	case errors.Is(err, service.ErrNotASite):
		return http.StatusConflict, plainS("This app isn't a static site, so there is no site to upload to it."), "", true
	}
	return 0, nil, "", false
}

// ---- a site app's Deployments tab ------------------------------------------------------

// siteDeploy is the Deploy section of a site app's Deployments tab: the upload form, in place of the
// image fields.
type siteDeploy struct {
	Action   string
	Revision string
	// LiveSHA, LiveShort and LiveFacts are the site that runs now ("Live: site a1b2c3d4 · 176 KB · 12
	// files."): its full SHA-256, the first 8 digits and its size and file count. Empty when nothing runs.
	LiveSHA, LiveShort, LiveFacts string
	SinglePage                    bool
	Error                         sentence // at the Site field
	FileAgain                     bool     // the form came back for another reason than the file: the hint asks for it again
}

// siteDeployOf makes the form of a site app: what is live, and the single-page choice it has now.
func siteDeployOf(a app.App) *siteDeploy {
	st, ok := siteOf(a)
	if !ok {
		return nil
	}
	return &siteDeploy{Action: "/apps/" + a.ID + "/site", SinglePage: st.SinglePage}
}

// setLive sets the first line of the form: the site that runs now, or that nothing does.
func (d *siteDeploy) setLive(a app.App, live bool) {
	st, _ := siteOf(a)
	if !live || st == nil {
		return
	}
	d.LiveSHA, d.LiveShort, d.LiveFacts = st.Archive, siteShort(st), siteFacts(st)
}

// deploySite answers POST /apps/{id}/site: the file replaces the site, as a deploy on the revision the
// page was drawn from. The single-page checkbox is the form's: it is always posted by a browser, so an
// unchecked box turns it off. Success goes to the deployment's entry; a refusal draws the Deployments
// tab again with the message at the Site field.
func (s *server) deploySite(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	up, err := readSiteUpload(w, r)
	if err != nil {
		s.siteFormUnreadable(w, r)
		return
	}
	revision := strings.TrimSpace(up.fields.Get("revision"))
	if revision == "" {
		s.message(w, r, http.StatusBadRequest, "Bad request", "That form has no revision.", "Open the page again and upload from there.")
		return
	}
	sum, err := s.svc.AppSummary(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	form := deployFormOf(sum.App)
	if form.Site == nil {
		form.Notice = plainS("This app isn't a static site, so there is no site to upload to it.")
		s.deploymentsPage(w, r, http.StatusConflict, sum, form, nil)
		return
	}
	form.Site.SinglePage = up.fields.Get("singlePage") != ""
	form.Site.FileAgain = true

	refuse := func(status int, words sentence, atFile bool) {
		if atFile {
			form.Site.Error, form.Site.FileAgain = words, false
		} else {
			form.Notice = words
		}
		s.deploymentsPage(w, r, status, sum, form, nil)
	}
	switch {
	case up.tooBig:
		refuse(http.StatusRequestEntityTooLarge, siteTooLarge(), true)
		return
	case len(up.file) == 0:
		refuse(http.StatusUnprocessableEntity, plainS("Choose the site to upload: one HTML file, or a .zip or .tar.gz of the folder."), true)
		return
	}

	single := form.Site.SinglePage
	res, err := s.svc.DeploySite(ctx, id, bytes.NewReader(up.file), mediaTypeOf(up.contentType),
		service.SiteOptions{SinglePage: &single}, service.Condition{IfRevision: revision}, app.TriggerConsole)
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/deployments#deployment-"+res.Deployment.ID, http.StatusSeeOther)
		return
	}

	// Whatever happened, draw the tab from the app as it is stored now: a deploy that failed after saving, or
	// a stale upload, both left a newer one.
	if fresh, getErr := s.svc.AppSummary(ctx, id); getErr == nil {
		sum = fresh
	}
	if status, words, field, known := siteRefusal(err); known {
		refuse(status, words, field == "site")
		return
	}
	if errors.Is(err, service.ErrAppChanged) {
		refuse(http.StatusConflict, plainS(changedSincePage), false)
		return
	}
	var fieldErr *app.FieldError
	if errors.As(err, &fieldErr) && fieldErr.Field == "destination" {
		refuse(http.StatusUnprocessableEntity, plainS(fieldErr.Message), false)
		return
	}
	status, notice, known := refuseDeploy(&deployForm{}, err)
	if !known {
		if errors.Is(err, store.ErrNotFound) {
			s.appNotFound(w, r, id)
			return
		}
		s.serverError(w, r, "deploy a site from the console", err)
		return
	}
	refuse(status, notice, false)
}

// ---- Configure -------------------------------------------------------------------------

// siteConfig is what Configure › Source shows of a static site app (feature 064): the site, how big it is,
// where it is kept and what an unknown path does. It is read-only; a new version is an upload on the
// Deployments tab.
type siteConfig struct {
	Short, Full string // the first 8 hex digits of the archive, and all 64
	Facts       string // "176 KB · 12 files"
	Destination string
	// DestinationHref is Settings › Backup storage, for an admin; "" for anyone else, who reads the name.
	DestinationHref string
	SinglePage      bool
	// UploadHref is the Deployments tab's upload form; CanUpload says the person may use it.
	UploadHref string
	CanUpload  bool
}

// siteConfigOf is the site of the app, nil for any other app.
func (s *server) siteConfigOf(ctx context.Context, a app.App) *siteConfig {
	st, ok := siteOf(a)
	if !ok {
		return nil
	}
	c := &siteConfig{Short: siteShort(st), Full: st.Archive, Facts: siteFacts(st), Destination: st.Destination,
		SinglePage: st.SinglePage, UploadHref: "/apps/" + a.ID + "/deployments#deploy", CanUpload: s.can(ctx, "deploy", a.ID)}
	if who, known := service.PrincipalFrom(ctx); !known || who.Admin() {
		c.DestinationHref = "/settings/backup-storage"
	}
	return c
}
