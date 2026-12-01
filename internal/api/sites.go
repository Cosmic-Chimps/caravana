package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/site"
)

// Static sites (feature 064, specs/064-static-sites/plan.md D10): PUT /v1/apps/{id}/site takes the file itself,
// not JSON, so it doesn't go through decodeJSON.

// The codes only static sites give.
const (
	codeSiteRefused        = "site_refused"
	codeSiteTooLarge       = "site_too_large"
	codeSiteStoreUnavail   = "site_store_unavailable"
	codeSiteArchiveMissing = "site_archive_missing"
	codeNotASite           = "not_a_site"
)

const (
	// siteReadDeadline replaces the server's 30 s read timeout for an upload, which may be 50 MB over a slow link.
	siteReadDeadline = 10 * time.Minute
	// siteWriteDeadline is what the answer gets after the body is read: the deploy's own checks.
	siteWriteDeadline = 2 * time.Minute
	siteMediaTypeList = "text/html, application/zip, application/gzip, application/x-gzip, application/x-tar+gzip or application/octet-stream"
)

// siteMediaTypes are the Content-Types of an upload. The bytes decide what the upload is; the type only has to be one
// a client sending a page or an archive would plausibly send.
var siteMediaTypes = map[string]bool{
	"text/html":                true,
	"application/zip":          true,
	"application/gzip":         true,
	"application/x-gzip":       true,
	"application/x-tar+gzip":   true,
	"application/octet-stream": true,
}

// trackedBody remembers the first error its reader gave other than the end of the body, so a failed upload (a
// client that went away, a read that timed out) can be told from one the site's own checks refused.
type trackedBody struct {
	r   io.Reader
	err error
}

func (b *trackedBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil && err != io.EOF && b.err == nil {
		b.err = err
	}
	return n, err
}

// siteOptions reads the optional ?singlePage=, ?destination= and ?domain= of an upload. The domain's host is the
// service's to check (DeploySite), so the console's field and this parameter refuse the same hosts.
func siteOptions(r *http.Request) (service.SiteOptions, error) {
	var o service.SiteOptions
	q := r.URL.Query()
	if v, present := q["singlePage"]; present {
		if len(v) != 1 || (v[0] != "true" && v[0] != "false") {
			return o, &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: "singlePage",
				Message: `must be "true" or "false"`}
		}
		single := v[0] == "true"
		o.SinglePage = &single
	}
	if v := q["destination"]; len(v) > 1 {
		return o, &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: "destination", Message: "send one destination name"}
	} else if len(v) == 1 {
		o.Destination = v[0]
	}
	if v, present := q["domain"]; present {
		if len(v) != 1 || v[0] == "" {
			return o, &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: "domain", Message: "send one host name"}
		}
		o.Domain = v[0]
	}
	return o, nil
}

// deploySite answers PUT /v1/apps/{id}/site: the body is one HTML file, a zip or a tar.gz, which becomes the app's
// static site and is deployed like deployApp does, answering 202 with the deployment. If-Match makes it an edit of the
// app at that revision (412 app_changed otherwise); If-None-Match: * makes it a create (409 app_exists when the ID is
// taken). Not both.
func (s *server) deploySite(w http.ResponseWriter, r *http.Request) error {
	rc := http.NewResponseController(w)
	// An upload may be 50 MB over a slow link: the server's 30 s read timeout is for requests with small bodies.
	// Best effort, as with deployWriteDeadline: a writer that can't change deadlines keeps the server's.
	_ = rc.SetReadDeadline(time.Now().Add(siteReadDeadline))
	_ = rc.SetWriteDeadline(time.Now().Add(siteReadDeadline + siteWriteDeadline))

	ctx, err := withOrigin(r)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	cond, err := ifMatch(r)
	if err != nil {
		return err
	}
	ifNew, err := ifNoneMatch(r)
	if err != nil {
		return err
	}
	if ifNew && cond.IfRevision != "" {
		return &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: "If-None-Match",
			Message: "can't be sent with If-Match: one says the app exists, the other that it doesn't"}
	}
	cond.IfNew = ifNew
	opts, err := siteOptions(r)
	if err != nil {
		return err
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !siteMediaTypes[mediaType] {
		return &Error{Status: http.StatusUnsupportedMediaType, Code: codeUnsupportedMediaType,
			Message: "request body must be " + siteMediaTypeList}
	}
	if r.ContentLength > app.MaxSiteBytes {
		return siteTooLarge()
	}

	body := &trackedBody{r: http.MaxBytesReader(w, r.Body, app.MaxSiteBytes)}
	res, err := s.svc.DeploySite(ctx, id, body, mediaType, opts, cond, app.TriggerManual)
	if err != nil {
		if body.err != nil && errors.Is(err, body.err) {
			var tooLarge *http.MaxBytesError
			if !errors.As(err, &tooLarge) {
				return &Error{Status: http.StatusBadRequest, Code: codeBadRequest, Message: "could not read the request body"}
			}
		}
		return err
	}
	writeDeployResult(w, id, res)
	return nil
}

func siteTooLarge() *Error {
	return &Error{Status: http.StatusRequestEntityTooLarge, Code: codeSiteTooLarge,
		Message: fmt.Sprintf("The upload is more than %d MB.", app.MaxSiteBytes>>20)}
}

// siteError maps what uploading and deploying a static site refuses with; mapError calls it before the backup
// errors, so a site's own words for a missing destination are the ones said. It returns nil for any other error.
// No message holds an address, a key or a body: the service's errors never do.
func siteError(err error) *Error {
	var refused *site.Error
	var tooLarge *http.MaxBytesError
	var store *service.SiteStoreError
	var noDestination service.NoSiteDestinationError
	var refusal *service.RefusalError
	switch {
	case errors.As(err, &tooLarge):
		return siteTooLarge()
	case errors.As(err, &refused):
		return &Error{Status: http.StatusUnprocessableEntity, Code: codeSiteRefused, Field: "site", Message: refused.Error()}
	case errors.As(err, &store):
		return &Error{Status: http.StatusBadGateway, Code: codeSiteStoreUnavail, Message: store.Error()}
	case errors.Is(err, service.ErrSiteArchiveMissing):
		var missing *service.SiteArchiveMissingError
		field := ""
		if errors.As(err, &missing) {
			field = missing.Field
		}
		return &Error{Status: http.StatusConflict, Code: codeSiteArchiveMissing, Field: field, Message: err.Error()}
	case errors.As(err, &noDestination):
		return &Error{Status: http.StatusConflict, Code: codeNoBackupDestination, Message: noDestination.Error()}
	case errors.Is(err, service.ErrNotASite):
		field := ""
		if errors.As(err, &refusal) {
			field = refusal.Field
		}
		return &Error{Status: http.StatusConflict, Code: codeNotASite, Field: field, Message: err.Error()}
	}
	return nil
}

// deploymentSiteJSON is the site a deployment served (schema DeploymentSite), from the definition it recorded.
type deploymentSiteJSON struct {
	Archive string `json:"archive"`
	Size    int64  `json:"size"`
	Files   int    `json:"files"`
}

// siteOfDefinition is the site of the recorded definition's site service, nil for a deployment of anything else.
func siteOfDefinition(def *app.App) *deploymentSiteJSON {
	if def == nil {
		return nil
	}
	for _, svc := range def.Services {
		if svc.Site != nil {
			return &deploymentSiteJSON{Archive: svc.Site.Archive, Size: svc.Site.Size, Files: svc.Site.Files}
		}
	}
	return nil
}
