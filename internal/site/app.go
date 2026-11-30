package site

import (
	"slices"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// ServiceName is the name of the one service of a site app.
const ServiceName = "web"

// Options are what an owner chooses about a site, beside the files.
type Options struct {
	// Domain is the host the site is served at. NewApp only; empty means no domain yet.
	Domain string
	// Image is the Caddy image, pinned by digest. NewApp only; empty means nomadjob.DefaultStaticImage. A
	// stored site on one of Caravana's own static images follows Caravana's current one (FollowImage); a stored
	// site on any other image keeps it.
	Image string
	// Destination is the name of the backup destination the archive is kept in. Required by NewApp; empty
	// in Apply keeps the stored site's.
	Destination string
	// SinglePage makes every path the site has no file for serve /index.html. nil means false in NewApp and
	// "keep the stored site's" in Apply.
	SinglePage *bool
}

// singlePage is the option's value, false when it is unset.
func (o Options) singlePage() bool { return o.SinglePage != nil && *o.SinglePage }

// NewApp is the app that serves archive a: one Caddy service (plan D1). It is the app model's own shape, so
// nothing after it reads where the app came from.
func NewApp(id string, a Archive, o Options) app.App {
	image := o.Image
	if image == "" {
		image = nomadjob.DefaultStaticImage
	}
	svc := app.Service{
		Name:      ServiceName,
		Image:     image,
		Ports:     []app.Port{{Name: "http", ContainerPort: 80}},
		Resources: app.Resources{CPUMHz: 100, MemoryMB: 64, MemoryMaxMB: 256},
		Health:    &app.HealthCheck{Path: HealthPath},
		Files:     []app.File{{Path: CaddyfilePath, Content: Caddyfile(o.singlePage())}},
		Site:      siteOf(a, o.Destination, o.singlePage()),
	}
	if o.Domain != "" {
		svc.Domains = []app.Domain{{Host: o.Domain, Port: "http"}}
	}
	return app.App{
		ID:       id,
		Source:   app.Source{Kind: app.SourceSite},
		Services: []app.Service{svc},
	}
}

// Apply gives a stored site app the new archive a. Everything else is kept (domains, env, Team only, resources,
// replicas, placement, the image, the health check), except what depends on the archive or the options: the Site
// and the Caddyfile when the single-page choice changes. It returns ErrNotASite for an app that isn't a site
// app. stored is not changed.
func Apply(stored app.App, a Archive, o Options) (app.App, error) {
	if stored.Source.Kind != app.SourceSite || len(stored.Services) != 1 || stored.Services[0].Site == nil {
		return app.App{}, ErrNotASite
	}
	svc := stored.Services[0]
	old := *svc.Site

	destination := old.Destination
	if o.Destination != "" {
		destination = o.Destination
	}
	single := old.SinglePage
	if o.SinglePage != nil {
		single = *o.SinglePage
	}
	svc.Site = siteOf(a, destination, single)

	// Only the Caddyfile's content changes, in a copy of the list.
	svc.Files = slices.Clone(svc.Files)
	caddyfile := app.File{Path: CaddyfilePath, Content: Caddyfile(single)}
	if i := slices.IndexFunc(svc.Files, func(f app.File) bool { return f.Path == CaddyfilePath }); i >= 0 {
		svc.Files[i].Content = caddyfile.Content
	} else {
		svc.Files = append(svc.Files, caddyfile)
	}

	stored.Services = []app.Service{svc}
	return stored, nil
}

// FollowImage moves every site service of a that runs one of Caravana's own static images (nomadjob.OwnImageOf:
// the current pin or an earlier release's) onto current, the image Caravana serves sites with now (feature 065,
// plan D4). A site on any other image, the owner's own, is left alone, as is one already on current's digest. It
// returns the app (a is not changed), the first image it replaced and whether anything changed.
//
// own says whether an image is one of Caravana's own static images (nomadjob.IsOwnStaticImage); it is a parameter
// so a test can name past pins.
func FollowImage(a app.App, current string, own func(string) bool) (out app.App, replaced string, changed bool) {
	d := nomadjob.ImageDigest(current)
	if d == "" {
		return a, "", false
	}
	for i, svc := range a.Services {
		if svc.Site == nil || svc.Image == current || nomadjob.ImageDigest(svc.Image) == d {
			continue
		}
		if !own(svc.Image) {
			continue
		}
		if !changed {
			a.Services = slices.Clone(a.Services)
			replaced, changed = svc.Image, true
		}
		a.Services[i].Image = current
	}
	return a, replaced, changed
}

// siteOf is the Site that pins archive a.
func siteOf(a Archive, destination string, singlePage bool) *app.Site {
	return &app.Site{
		Archive:     a.SHA256,
		Size:        a.Size,
		Files:       a.Files,
		Destination: destination,
		SinglePage:  singlePage,
	}
}
