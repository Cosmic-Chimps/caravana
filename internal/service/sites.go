package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/s3"
	"github.com/cosmic-chimps/caravana/internal/site"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Static sites (feature 064, specs/064-static-sites/plan.md D6 to D9). The owner uploads a page or an archive;
// Caravana normalizes it (internal/site), keeps the archive in one of the installation's backup destinations
// and deploys the ordinary app that serves it: Caddy, with the caravana-site task that fetches the archive.
// The destination's key is only in Nomad Variables: never in a job, an answer, a record or the log.

// ErrNotASite is the refusal of an upload to an app that is defined and isn't a static site.
var ErrNotASite = site.ErrNotASite

// ErrSiteArchiveMissing is the refusal of deploying a version whose site archive is no longer in its backup
// destination: only the newest versions are kept (D9). A *SiteArchiveMissingError says which destination.
var ErrSiteArchiveMissing = errors.New("the site's archive is no longer kept")

// SiteArchiveMissingError is ErrSiteArchiveMissing with where the archive was and how many versions are kept.
// Named is set for a deploy whose definition names an archive the app doesn't serve now (a definition sent through
// the API): the archive may never have been uploaded, and Field is the definition's field at fault.
type SiteArchiveMissingError struct {
	Destination string
	Keep        int
	Named       bool
	Field       string
}

func (e *SiteArchiveMissingError) Error() string {
	if e.Named {
		return fmt.Sprintf("The site this definition names isn't kept in %s: upload it, or name one of the newest %d versions this app has served.", e.Destination, e.Keep)
	}
	return fmt.Sprintf("This version's site was removed from %s: only the newest %d versions are kept.", e.Destination, e.Keep)
}

func (e *SiteArchiveMissingError) Is(target error) bool { return target == ErrSiteArchiveMissing }

// SiteStoreError is a failure to reach the bucket the site is kept in. Its message names the destination and,
// at most, the status and code the bucket answered: never an address, a key or a body.
type SiteStoreError struct {
	Destination string
	// Action completes "Caravana couldn't ... the backup destination": "store the site in", "read the site from".
	Action string
	status int
	code   string
	err    error
}

func (e *SiteStoreError) Error() string {
	detail := " (it didn't answer)"
	switch {
	case e.status > 0 && e.code != "":
		detail = fmt.Sprintf(" (it answered %d %s)", e.status, e.code)
	case e.status > 0:
		detail = fmt.Sprintf(" (it answered %d)", e.status)
	}
	return fmt.Sprintf("Caravana couldn't %s the backup destination %q%s.", e.Action, e.Destination, detail)
}

// Unwrap gives the bucket's own error, for errors.Is and errors.As. Its text isn't what the owner is shown.
func (e *SiteStoreError) Unwrap() error { return e.err }

// siteStoreError is err, a failed bucket call, as the owner may see it.
func siteStoreError(destination, action string, err error) *SiteStoreError {
	out := &SiteStoreError{Destination: destination, Action: action, err: err}
	var se *s3.Error
	if errors.As(err, &se) {
		out.status, out.code = se.Status, se.Code
	}
	return out
}

// NoSiteDestinationError is ErrNoBackupDestination for a site, in words that say what to do.
type NoSiteDestinationError struct{}

func (NoSiteDestinationError) Error() string {
	return "Add a backup destination in Settings › Backup storage: a static site is kept there."
}

func (NoSiteDestinationError) Is(target error) bool { return target == ErrNoBackupDestination }

// SiteOptions are what an owner chooses about a site beside its files.
type SiteOptions struct {
	// SinglePage makes every path the site has no file for serve /index.html. nil keeps a stored site's choice
	// and means false for a new one.
	SinglePage *bool
	// Destination names the backup destination the archive is kept in. Empty keeps a stored site's, else the
	// project's default, else the installation's.
	Destination string
	// Domain is the host a new site is served at. It is used only when the upload makes the app; empty means no
	// domain yet. A stored site's domains are changed where domains are.
	Domain string
}

// siteNormalizations is how many uploads are normalized at once: one holds up to 200 MB unpacked in memory.
const siteNormalizations = 1

// DeploySite deploys the static site in upload (one HTML file, a zip or a tar.gz; contentType is only a hint)
// to the app appID, as the app that serves it (plan D6):
//
//   - a new ID, or an app that has no services yet, becomes a site app (site.NewApp);
//   - a stored site app keeps everything but its archive (site.Apply);
//   - any other defined app is ErrNotASite.
//
// The upload is normalized first (a *site.Error names what is wrong with it and nothing is touched), the
// destination is resolved (ErrNoBackupDestination, or a field error on "destination"), every check of a deploy
// passes, and only then is the archive put in the bucket (a *SiteStoreError, and nothing is saved). The same
// files again put nothing and, by the deploy's rules, make no job version. cond is the deploy's condition on the
// stored app: If-Match or If-None-Match.
func (s *Service) DeploySite(ctx context.Context, appID string, upload io.Reader, contentType string, o SiteOptions, cond Condition, trigger app.Trigger) (DeployResult, error) {
	// A person who may not deploy here doesn't make Caravana unpack 50 MB. What exactly they may change is
	// allowSave's to say, once the app is made.
	if err := s.Allow(ctx, NeedApp(LevelDeploy), Target{AppID: appID}); err != nil {
		return DeployResult{}, err
	}
	stored, err := s.store.GetApp(ctx, appID)
	exists := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return DeployResult{}, err
	}
	storedSite := ""
	// The conditions are checked again, atomically, when the app is saved. Checking them here first keeps a
	// request that is certain to be refused from unpacking 50 MB and putting an archive in the bucket.
	if cond.IfRevision != "" && !exists {
		return DeployResult{}, fmt.Errorf("app %q: %w", appID, store.ErrNotFound)
	}
	if exists {
		if cond.IfNew {
			return DeployResult{}, fmt.Errorf("app %q: %w", appID, ErrAppExists)
		}
		if cond.IfRevision != "" && cond.IfRevision != stored.Revision {
			return DeployResult{}, fmt.Errorf("app %q is now at revision %s: %w", appID, stored.Revision, ErrAppChanged)
		}
		if stored.App.Defined() {
			if stored.App.Source.Kind != app.SourceSite || len(stored.App.Services) != 1 || stored.App.Services[0].Site == nil {
				return DeployResult{}, fmt.Errorf("app %q: %w", appID, ErrNotASite)
			}
			storedSite = stored.App.Services[0].Site.Destination
		}
	}

	archive, err := s.normalizeSite(ctx, upload, contentType)
	if err != nil {
		return DeployResult{}, err
	}

	name, err := s.siteDestinationName(ctx, appID, o.Destination, storedSite)
	if err != nil {
		return DeployResult{}, err
	}
	dest, ok, err := s.destinationNamed(ctx, name)
	if err != nil {
		return DeployResult{}, err
	}
	if !ok {
		return DeployResult{}, app.NewFieldError("destination", "%q is not a backup destination", name)
	}

	opts := site.Options{SinglePage: o.SinglePage, Destination: o.Destination, Domain: o.Domain, Image: s.deployer.SiteImage()}
	var a app.App
	if storedSite != "" {
		if a, err = site.Apply(stored.App, archive, opts); err != nil {
			return DeployResult{}, fmt.Errorf("app %q: %w", appID, err)
		}
	} else {
		opts.Destination = name
		a = site.NewApp(appID, archive, opts)
	}

	m := made{
		warnings: slices.Clone(archive.Warnings),
		// Run once every check has passed and before the app is saved: a refused deploy uploads nothing, and a
		// failed upload saves nothing.
		upload: func(ctx context.Context) error { return s.putSiteArchive(ctx, dest, appID, archive) },
	}
	return s.saveAndDeploy(ctx, a, cond, trigger, m, nil)
}

// normalizeSite is site.Normalize, one at a time: an upload unpacks in memory, up to 200 MB. A waiting upload
// gives up when its request does.
func (s *Service) normalizeSite(ctx context.Context, upload io.Reader, contentType string) (site.Archive, error) {
	select {
	case s.siteSem <- struct{}{}:
		defer func() { <-s.siteSem }()
	case <-ctx.Done():
		return site.Archive{}, ctx.Err()
	}
	return site.Normalize(upload, contentType)
}

// siteDestinationName is the backup destination a site is kept in (plan D2): the one asked for (it must exist: a
// field error on "destination"), else the one the stored site uses, else the project's default, else the
// installation's. With none at all it is ErrNoBackupDestination, in words that say to add one.
func (s *Service) siteDestinationName(ctx context.Context, appID, requested, stored string) (string, error) {
	switch {
	case requested != "":
		if _, err := s.store.GetBackupDestinationNamed(ctx, requested); errors.Is(err, store.ErrNotFound) {
			return "", app.NewFieldError("destination", "%q is not a backup destination", requested)
		} else if err != nil {
			return "", err
		}
		return requested, nil
	case stored != "":
		return stored, nil
	}
	// A site has no backup policy: the same rule as a policy that names none (project, then installation).
	name, _, err := s.backupPlaces(ctx, appID, app.Backup{})
	if errors.Is(err, ErrNoBackupDestination) {
		return "", NoSiteDestinationError{}
	}
	return name, err
}
