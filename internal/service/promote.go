package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/compose"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// What promoting and copying an app between environments refuse with, besides
// the errors a past deployment or a deploy already has (ErrDeploymentNotHealthy,
// ErrDefinitionNotRecorded, *app.FieldError, *deploy.ImageError, ErrAppChanged).
var (
	// ErrAppNotInEnvironment is a promotion to an environment that has no app
	// of that name: the app is copied there first (CopyApp).
	ErrAppNotInEnvironment = errors.New("the target environment has no app of this name: copy the app there first")
	// ErrPromotionRemovesService is a promotion whose target has a service the
	// source doesn't: promoting would delete it, and Caravana never drops a
	// service silently (constitution IV).
	ErrPromotionRemovesService = errors.New("promoting would remove a service of the target")
)

// RefusalError is a sentinel refusal with the request field at fault, as
// PlaceError is for a missing project or environment: "to" for the target
// environment, "services.<name>" for a service. The API answers with that
// field. Err is the sentinel, wrapped with the names.
type RefusalError struct {
	Field string
	Err   error
}

func (e *RefusalError) Error() string { return e.Err.Error() }
func (e *RefusalError) Unwrap() error { return e.Err }

// ServiceChange is what a promotion does to one service of the target.
type ServiceChange struct {
	Name string
	// ImageFrom and DigestFrom are what the target runs now: its image
	// reference as written, and the digest its newest healthy deployment
	// pinned. Empty for an added service, and DigestFrom for a target that
	// was never deployed.
	ImageFrom, DigestFrom string
	// ImageTo and DigestTo are what it will run: the source's.
	ImageTo, DigestTo string
	// Changed names the parts of the service's shape the promotion replaces
	// with the source's and that differ: any of "entrypoint", "command", "args", "ports",
	// "health", "volumes", "stopTimeout", "dns", "ulimits", "sysctls", "files", "placement", "security", "disconnect", "build"
	// and "site".
	Changed []string
}

// PromotionPreview is what promoting an app would deploy, before anything is.
type PromotionPreview struct {
	// From and To are the app IDs of the source and the target.
	From, To string
	// FromEnvironment and ToEnvironment are the environment names.
	FromEnvironment, ToEnvironment string
	// FromDeployment is the source's newest deployment, which the target
	// would run: the images it pinned and the shape it deployed.
	FromDeployment string
	// Services is every service the target will have, in order.
	Services []ServiceChange
	// Added names the services the target doesn't have yet and gets whole,
	// without domains.
	Added []string
	// Warnings are the ones the deploy will carry.
	Warnings []app.Warning
	// TargetRevision is the target's revision now: sent back as If-Match, it
	// makes the promotion refuse if the target changed after the preview.
	TargetRevision string
}

// MissingSecret is a secret a copied app needs a value for before it deploys.
type MissingSecret struct {
	Service string
	Name    string
}

// promotion is everything a promotion decides before it deploys.
type promotion struct {
	target store.AppRecord
	from   store.DeploymentRecord // the source's newest deployment
	result app.App                // the target as it will be deployed
	// digests are the images the target runs: the source's, with a site's server moved to Caravana's current
	// one (feature 065). siteWarn says so.
	digests  map[string]string
	siteWarn []app.Warning
	view     PromotionPreview
	// siteCopies are the static site archives the target needs from the source's folder (feature 064).
	siteCopies []siteCopy
}

// PreviewPromotion answers what Promote(appID, to) would deploy. It saves and
// deploys nothing, and refuses for every reason Promote does, deploy on the
// target and a deploy token's secret references included (except a stale
// If-Match, which the caller makes with the preview's TargetRevision).
func (s *Service) PreviewPromotion(ctx context.Context, appID, to string) (PromotionPreview, error) {
	p, err := s.planPromotion(ctx, appID, to)
	if err != nil {
		return PromotionPreview{}, err
	}
	return p.view, nil
}

// Promote deploys the app appID, which must be in an environment of its
// project with a healthy newest deployment, into the environment named to,
// where an app of the same name must already exist (CopyApp makes it).
//
// The target runs the images the source's newest deployment pinned (the same
// digests, never the tags again) and its shape: command, arguments, ports,
// health check and volume mounts. It keeps its own env, secrets (and their
// values), domains, copies, resources and backup settings. A service only the
// source has is added whole, without domains; its secrets need values first
// (the deploy's own check refuses it). A service only the target has refuses
// the promotion, naming it (*RefusalError, ErrPromotionRemovesService).
//
// Refusals come before anything changes: an unknown or same environment
// (*app.FieldError or *PlaceError on "to"), a source that isn't healthy or
// recorded no definition (ErrDeploymentNotHealthy, ErrDefinitionNotRecorded,
// ErrNoLiveDeployment), a target that doesn't exist (ErrAppNotInEnvironment),
// an image that is gone from its registry (*deploy.ImageError), no deploy on
// the target or a secret reference the caller's token or role may not bring
// in (*NotAllowedError), and the checks of any deploy. cond.IfRevision is the target's revision the caller
// saw; when empty, the revision this promotion was built from is used, so it
// never overwrites an edit made meanwhile (ErrAppChanged).
//
// The new deployment records the source deployment as its source: its
// SourceApp is the source app, which is how history says "promoted from".
func (s *Service) Promote(ctx context.Context, appID, to string, cond Condition, trigger app.Trigger) (store.DeploymentRecord, error) {
	if cond.IfNew {
		return store.DeploymentRecord{}, errors.New("promote: the target already exists, so a condition of IfNew can't hold")
	}
	p, err := s.planPromotion(ctx, appID, to)
	if err != nil {
		return store.DeploymentRecord{}, err
	}
	switch cond.IfRevision {
	case "":
		cond.IfRevision = p.target.Revision
	case p.target.Revision:
	default:
		return store.DeploymentRecord{}, fmt.Errorf("app %q is now at revision %s: %w", p.target.App.ID, p.target.Revision, ErrAppChanged)
	}
	m := made{action: audit.ActionPromoted, warnings: slices.Clone(p.siteWarn)}
	if len(p.siteCopies) > 0 {
		// The target's own folder holds every archive it uses (feature 064, D8): they are copied once the
		// deploy's checks have passed, before the target is saved.
		m.upload = func(ctx context.Context) error {
			for _, c := range p.siteCopies {
				if err := s.copySiteArchive(ctx, p.result.ID, c); err != nil {
					return err
				}
			}
			return nil
		}
	}
	return recordOnly(s.saveAndDeploy(ctx, p.result, cond, trigger, m, &pinned{digests: p.digests, source: p.from.Deployment.ID}))
}

// targetPlace is the place appID's counterpart has in environment to of the
// same project, after checking to: a name, not the app's own environment, and
// an environment that exists (a *app.FieldError or *PlaceError on "to"). An
// app from before projects whose name holds "--" has no counterpart: its ID
// couldn't be read back.
func (s *Service) targetPlace(ctx context.Context, src store.AppRecord, to string) (app.Place, error) {
	if err := app.ValidName("to", to); err != nil {
		return app.Place{}, err
	}
	if to == src.Place.Environment {
		return app.Place{}, app.NewFieldError("to", "is the environment %q the app is in already", to)
	}
	if err := s.requireEnvironment(ctx, src.Place.Project, to); err != nil {
		return app.Place{}, &PlaceError{Field: "to", Err: err}
	}
	place := app.Place{Project: src.Place.Project, Environment: to, Name: src.Place.Name}
	if _, err := app.PlaceOf(place.ID()); err != nil {
		return app.Place{}, app.NewFieldError("id", "app %q can't be placed in another environment: its name must not contain \"--\"", src.App.ID)
	}
	return place, nil
}

// planPromotion makes every decision of a promotion and every check that can
// refuse it, in an order that names the cause the owner can fix first.
func (s *Service) planPromotion(ctx context.Context, appID, to string) (promotion, error) {
	// Reading the source takes view on it (feature 053); deploying into the target takes deploy on it, so
	// the preview asks for that too, as soon as the target's place is known.
	if err := s.Allow(ctx, NeedApp(LevelView), Target{AppID: appID}); err != nil {
		return promotion{}, err
	}
	src, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return promotion{}, err
	}
	place, err := s.targetPlace(ctx, src, to)
	if err != nil {
		return promotion{}, err
	}
	if err := s.Allow(ctx, NeedApp(LevelDeploy), Target{AppID: place.ID()}); err != nil {
		return promotion{}, err
	}

	// What the target will run is the source's newest deployment, and only a
	// healthy one is known to work.
	latest, err := s.store.ListDeployments(ctx, appID, 1)
	if err != nil {
		return promotion{}, err
	}
	if len(latest) == 0 {
		return promotion{}, fmt.Errorf("app %q: %w", appID, ErrNoLiveDeployment)
	}
	from := latest[0]
	if from.Status != store.StatusHealthy {
		return promotion{}, fmt.Errorf("deployment %q is %s: %w", from.Deployment.ID, from.Status, ErrDeploymentNotHealthy)
	}
	if from.Definition == nil {
		return promotion{}, fmt.Errorf("deployment %q: %w", from.Deployment.ID, ErrDefinitionNotRecorded)
	}

	targetID := place.ID()
	target, err := s.store.GetApp(ctx, targetID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && target.Place != place) {
		// (A different place under that ID is an app from before projects
		// whose ID happens to spell this one: not the counterpart.)
		return promotion{}, &RefusalError{Field: "to", Err: fmt.Errorf("%w: %q has no app %q", ErrAppNotInEnvironment, to, place.Name)}
	}
	if err != nil {
		return promotion{}, err
	}
	if target.StoppedAt != nil {
		return promotion{}, &RefusalError{Field: "to", Err: fmt.Errorf("%q: %w", targetID, ErrAppStopped)}
	}

	result, changes, added, err := promoted(target.App, *from.Definition)
	if err != nil {
		return promotion{}, err
	}
	// The server of a site is Caravana's current one, as for any deploy (feature 065).
	result, siteWarnings := s.followSiteImage(result)
	if err := s.deployer.Validate(result); err != nil {
		return promotion{}, err
	}
	// A service that is new to a preview arrives with the source's secret references, and a deploy token for
	// one environment may not bring in a reference the environment's apps don't have.
	if err := s.allowReferences(ctx, result); err != nil {
		return promotion{}, err
	}
	// A site the target takes is kept in a destination the target's own rules choose (feature 064, D8).
	siteCopies, err := s.promotedSites(ctx, appID, targetID, *from.Definition, &result)
	if err != nil {
		return promotion{}, err
	}
	// A promotion keeps the target's own domains and adds services without any,
	// so it can't bring the console's address in. The target may already have it
	// (saved before this check), and the preview should say so before Promote does.
	if err := s.checkConsoleDomain(result); err != nil {
		return promotion{}, err
	}
	if err := s.checkSecrets(ctx, result); err != nil {
		return promotion{}, err
	}
	if err := s.checkBackups(ctx, result); err != nil {
		return promotion{}, err
	}
	digests := s.followSiteDigests(result, from.Deployment.Digests)
	if err := s.deployer.CheckDigests(ctx, result, digests); err != nil {
		return promotion{}, err
	}

	// DigestFrom is what the target runs now, from its newest healthy deployment.
	running := map[string]string{}
	if live, err := s.store.LatestHealthyDeployment(ctx, targetID); err == nil {
		running = live.Deployment.Digests
	} else if !errors.Is(err, store.ErrNotFound) {
		return promotion{}, err
	}
	for i := range changes {
		changes[i].DigestFrom = running[changes[i].Name]
		changes[i].DigestTo = digests[changes[i].Name]
		if slices.Contains(added, changes[i].Name) {
			changes[i].DigestFrom = ""
		}
	}

	// The warnings the deploy will record for this change (see saveAndDeploy).
	warnings := append(slices.Clone(siteWarnings), unmountedVolumes(target.App, result, s.droppedVolumeServers(ctx, target.App, result))...)
	if target.Compose != nil {
		warnings = append(warnings, app.Warning{Message: droppedFileWarning})
	}
	if warnings == nil {
		warnings = []app.Warning{}
	}
	return promotion{
		target:     target,
		from:       from,
		result:     result,
		digests:    digests,
		siteWarn:   siteWarnings,
		siteCopies: siteCopies,
		view: PromotionPreview{
			From: appID, To: targetID,
			FromEnvironment: src.Place.Environment, ToEnvironment: to,
			FromDeployment: from.Deployment.ID,
			Services:       changes, Added: added, Warnings: warnings,
			TargetRevision: target.Revision,
		},
	}, nil
}

// promoted builds the target as a promotion leaves it, from the target as
// stored and the source as its newest deployment deployed it (research R4):
// for each service both have, the source's image, build source, entrypoint, command, arguments, ports,
// health check, volume mounts, stop timeout, DNS, ulimits, sysctls and files (they are the image's configuration, like
// its entrypoint) and placement rules (they name servers and labels, which
// belong to the cluster, not to an environment), and the target's everything else (identities
// included: an audience belongs to an environment, like a secret). A service
// only the source has is added whole, without domains. A service only the
// target has is a *RefusalError. Published ports are the exception to "the
// source's ports": a fixed port is an address, and addresses belong to an
// environment, so each port keeps the target's published number by name (a port
// the target doesn't have arrives unpublished). It is pure.
func promoted(target, source app.App) (result app.App, changes []ServiceChange, added []string, err error) {
	byName := map[string]app.Service{}
	for _, svc := range source.Services {
		byName[svc.Name] = svc
	}
	for _, t := range target.Services {
		if _, ok := byName[t.Name]; !ok {
			return app.App{}, nil, nil, &RefusalError{Field: "services." + t.Name,
				Err: fmt.Errorf("%w: service %q is in the target but not in the source", ErrPromotionRemovesService, t.Name)}
		}
	}

	result = target
	result.Services = nil
	kept := map[string]bool{}
	for _, t := range target.Services {
		s := byName[t.Name]
		kept[t.Name] = true
		change := ServiceChange{Name: t.Name, ImageFrom: t.Image, ImageTo: s.Image}
		if !slices.Equal(t.Entrypoint, s.Entrypoint) {
			change.Changed = append(change.Changed, "entrypoint")
		}
		if t.Command != s.Command {
			change.Changed = append(change.Changed, "command")
		}
		if !slices.Equal(t.Args, s.Args) {
			change.Changed = append(change.Changed, "args")
		}
		if !slices.Equal(unpublished(t.Ports), unpublished(s.Ports)) {
			change.Changed = append(change.Changed, "ports")
		}
		if !sameHealth(t.Health, s.Health) {
			change.Changed = append(change.Changed, "health")
		}
		if !slices.Equal(t.Volumes, s.Volumes) {
			change.Changed = append(change.Changed, "volumes")
		}
		if t.StopTimeout != s.StopTimeout {
			change.Changed = append(change.Changed, "stopTimeout")
		}
		if !sameDNS(t.DNS, s.DNS) {
			change.Changed = append(change.Changed, "dns")
		}
		if !maps.Equal(t.Ulimits, s.Ulimits) {
			change.Changed = append(change.Changed, "ulimits")
		}
		if !maps.Equal(t.Sysctls, s.Sysctls) {
			change.Changed = append(change.Changed, "sysctls")
		}
		if !slices.EqualFunc(t.Files, s.Files, sameFile) {
			change.Changed = append(change.Changed, "files")
		}
		if !samePlacement(t.Placement, s.Placement) {
			change.Changed = append(change.Changed, "placement")
		}
		if !sameSecurity(t.Security, s.Security) {
			change.Changed = append(change.Changed, "security")
		}
		if !sameDisconnect(t.Disconnect, s.Disconnect) {
			change.Changed = append(change.Changed, "disconnect")
		}
		if !sameBuild(t.Build, s.Build) {
			change.Changed = append(change.Changed, "build")
		}
		if (t.Site == nil) != (s.Site == nil) {
			return app.App{}, nil, nil, &RefusalError{Field: "services." + t.Name,
				Err: fmt.Errorf("%w: service %q serves a static site in only one of the two apps", ErrNotASite, t.Name)}
		}
		if !sameSite(t.Site, s.Site) {
			change.Changed = append(change.Changed, "site")
		}
		changes = append(changes, change)

		t.Image, t.Command = s.Image, s.Command
		t.Entrypoint = slices.Clone(s.Entrypoint)
		t.Args, t.Volumes = slices.Clone(s.Args), slices.Clone(s.Volumes)
		t.Ports = withPublishedOf(s.Ports, t.Ports)
		t.Health = cloneHealth(s.Health)
		t.StopTimeout = s.StopTimeout
		t.DNS = cloneDNS(s.DNS)
		t.Ulimits, t.Sysctls = maps.Clone(s.Ulimits), maps.Clone(s.Sysctls)
		t.Files = slices.Clone(s.Files)
		t.Placement = clonePlacement(s.Placement)
		t.Security = cloneSecurity(s.Security)
		t.Disconnect = cloneDisconnect(s.Disconnect)
		t.Build = cloneBuild(s.Build)
		t.Site = promotedSite(t.Site, s.Site)
		result.Services = append(result.Services, t)
	}
	for _, s := range source.Services {
		if kept[s.Name] {
			continue
		}
		added = append(added, s.Name)
		changes = append(changes, ServiceChange{Name: s.Name, ImageTo: s.Image})
		s.Domains = nil
		s.Ports = unpublished(s.Ports)
		s.Site = s.Site.Clone() // its destination is the target's to choose (promotedSites)
		if s.Scale != nil && s.Scale.Target.NeedsDomain() {
			// Requests and latency are measured at the proxy, which sees a domain
			// and this service arrives with none: it arrives without the scale
			// too, like it arrives without its domains (feature 043).
			s.Scale = nil
		}
		result.Services = append(result.Services, s)
	}
	// An app with no services yet becomes what the source is, and a site app is told apart by its source.
	if !target.Defined() && source.Source.Kind == app.SourceSite {
		result.Source = source.Source
	}
	return result, changes, added, nil
}

// sameSite reports whether two services serve the same site: the same archive, in the same mode. Where it is
// kept belongs to each app, so it isn't compared.
func sameSite(a, b *app.Site) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Archive == b.Archive && a.Size == b.Size && a.Files == b.Files && a.SinglePage == b.SinglePage
}

// promotedSite is the site a promoted service serves: the source's, kept in the destination the target already
// uses (an empty one when the target's service has no site yet: promotedSites chooses).
func promotedSite(target, source *app.Site) *app.Site {
	if source == nil {
		return nil
	}
	out := source.Clone()
	if target != nil {
		out.Destination = target.Destination
	}
	return out
}

// promotedSites finishes the sites of a promotion that promoted couldn't, being pure: a service the target
// gets a site for without having one is kept in the destination the target's own rules choose, as an upload to
// it would (D2), and each archive the target doesn't already hold is listed to be copied from the source's
// folder. It changes result.
func (s *Service) promotedSites(ctx context.Context, sourceID, targetID string, source app.App, result *app.App) ([]siteCopy, error) {
	var copies []siteCopy
	for i := range result.Services {
		svc := &result.Services[i]
		if svc.Site == nil {
			continue
		}
		var from *app.Site
		for _, ss := range source.Services {
			if ss.Name == svc.Name {
				from = ss.Site
			}
		}
		if from == nil {
			continue
		}
		if !s.hasStoredSite(ctx, targetID, svc.Name) {
			// A service the target had no site for: it arrived with the source's destination, and the target
			// chooses its own.
			name, err := s.siteDestinationName(ctx, targetID, "", "")
			if err != nil {
				return nil, err
			}
			svc.Site.Destination = name
		}
		copies = append(copies, siteCopy{service: svc.Name, site: *svc.Site, fromApp: sourceID, fromDest: from.Destination})
	}
	return copies, nil
}

// hasStoredSite reports whether the stored app appID has a service called name that serves a site.
func (s *Service) hasStoredSite(ctx context.Context, appID, name string) bool {
	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return false
	}
	for _, svc := range rec.App.Services {
		if svc.Name == name && svc.Site != nil {
			return true
		}
	}
	return false
}

// withoutDomainScales is a copy of a without the scale of any service that
// measures it at the proxy. A copy has no domains, so its first deploy asks for
// one ("give the service a domain, or scale on cpu"); the copy itself keeps the
// scale and is not refused for it (feature 043).
func withoutDomainScales(a app.App) app.App {
	a.Services = slices.Clone(a.Services)
	for i := range a.Services {
		if sc := a.Services[i].Scale; sc != nil && sc.Target.NeedsDomain() {
			a.Services[i].Scale = nil
		}
	}
	return a
}

// unpublished is a copy of ports with every published number cleared.
func unpublished(ports []app.Port) []app.Port {
	out := slices.Clone(ports)
	for i := range out {
		out[i].Published = 0
	}
	return out
}

// withPublishedOf is a copy of ports whose published numbers are the ones the
// port of the same name has in kept (0 when kept has none).
func withPublishedOf(ports, kept []app.Port) []app.Port {
	out := unpublished(ports)
	for i, p := range out {
		for _, k := range kept {
			if k.Name == p.Name {
				out[i].Published = k.Published
			}
		}
	}
	return out
}

func sameHealth(a, b *app.HealthCheck) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// sameDNS reports whether two services' DNS settings are the same; none and
// an empty one are the same.
func sameDNS(a, b *app.DNS) bool {
	var x, y app.DNS
	if a != nil {
		x = *a
	}
	if b != nil {
		y = *b
	}
	return slices.Equal(x.Servers, y.Servers) && slices.Equal(x.Searches, y.Searches) && slices.Equal(x.Options, y.Options)
}

// sameFile reports whether two files are the same: path, content, secret, mode (so "640" and "0640" are),
// owner.
func sameFile(a, b app.File) bool {
	return a.Path == b.Path && a.Content == b.Content && a.Secret == b.Secret && a.Perms() == b.Perms() &&
		sameOwner(a.UID, b.UID) && sameOwner(a.GID, b.GID)
}

func sameOwner(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// samePlacement reports whether two services' placement rules are the same; none and an empty one are the
// same.
func samePlacement(a, b *app.Placement) bool {
	var x, y app.Placement
	if a != nil {
		x = *a
	}
	if b != nil {
		y = *b
	}
	return maps.Equal(x.Require, y.Require) && slices.Equal(x.Prefer, y.Prefer) && slices.Equal(x.Avoid, y.Avoid)
}

// sameSecurity reports whether two services ask for the same security (feature 067); none and an empty one
// both ask for nothing.
func sameSecurity(a, b *app.Security) bool {
	var x, y app.Security
	if a != nil {
		x = *a
	}
	if b != nil {
		y = *b
	}
	return slices.Equal(x.CapAdd, y.CapAdd) && slices.Equal(x.CapDrop, y.CapDrop) && x.NewPrivileges == y.NewPrivileges &&
		x.PidsLimit == y.PidsLimit && x.ReadOnlyRoot == y.ReadOnlyRoot
}

func cloneSecurity(s *app.Security) *app.Security {
	if s == nil {
		return nil
	}
	c := *s
	c.CapAdd, c.CapDrop = slices.Clone(s.CapAdd), slices.Clone(s.CapDrop)
	return &c
}

func clonePlacement(p *app.Placement) *app.Placement {
	if p == nil {
		return nil
	}
	return &app.Placement{Require: maps.Clone(p.Require), Prefer: slices.Clone(p.Prefer), Avoid: slices.Clone(p.Avoid)}
}

// sameDisconnect reports whether two services keep their copies for the same
// time on an unreachable server; none means the default.
func sameDisconnect(a, b *app.Disconnect) bool {
	var x, y app.Disconnect
	if a != nil {
		x = *a
	}
	if b != nil {
		y = *b
	}
	return x == y
}

// sameBuild reports whether two services build from the same source, defaults
// filled in: the same repository, branch, folder, Dockerfile, access and host
// key. None is its own source.
func sameBuild(a, b *app.Build) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Defaults() == b.Defaults()
}

// cloneBuild is a copy of a build source.
func cloneBuild(b *app.Build) *app.Build {
	if b == nil {
		return nil
	}
	c := *b
	return &c
}

func cloneDisconnect(d *app.Disconnect) *app.Disconnect {
	if d == nil {
		return nil
	}
	c := *d
	return &c
}

func cloneDNS(d *app.DNS) *app.DNS {
	if d == nil {
		return nil
	}
	return &app.DNS{Servers: slices.Clone(d.Servers), Searches: slices.Clone(d.Searches), Options: slices.Clone(d.Options)}
}

func cloneHealth(h *app.HealthCheck) *app.HealthCheck {
	if h == nil {
		return nil
	}
	c := *h
	return &c
}

// CopyApp creates the app appID in another environment of its project, named
// by to, without deploying it (research R5): the stored app as it is, with no
// domains (the target's are its own to choose), and the Compose file it keeps,
// if any, likewise. Secret values were never stored, so the copy has none; the
// answer lists every secret it needs one for, since a deploy is refused until
// they are set. Webhook tokens, backups and the contents of volumes are not
// copied.
//
// An environment that has an app of that name is *RefusalError on "to" with
// ErrAppExists (promotion is how it is updated); an unknown or same
// environment is as for Promote.
func (s *Service) CopyApp(ctx context.Context, appID, to string) (store.AppRecord, []MissingSecret, error) {
	// A copy reads the source (view on it) and creates an app in the target environment.
	if err := s.Allow(ctx, NeedApp(LevelView), Target{AppID: appID}); err != nil {
		return store.AppRecord{}, nil, err
	}
	src, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return store.AppRecord{}, nil, err
	}
	place, err := s.targetPlace(ctx, src, to)
	if err != nil {
		return store.AppRecord{}, nil, err
	}
	if err := s.allowCreate(ctx, place.ID()); err != nil {
		return store.AppRecord{}, nil, err
	}

	a := src.App.WithoutSecretValues() // already names only; a copy of the services
	a.ID = place.ID()
	// A copy into a preview keeps the source's secret references: they must be ones the base has.
	if err := s.allowReferences(ctx, a); err != nil {
		return store.AppRecord{}, nil, err
	}
	for i := range a.Services {
		a.Services[i].Domains = nil
		a.Services[i].Ports = unpublished(a.Services[i].Ports) // an address belongs to an environment
	}
	a, _ = s.followSiteImage(a) // a copied site serves with Caravana's current image (feature 065); no deploy to warn on
	var file *compose.Request
	if src.Compose != nil {
		kept := src.Compose.WithoutSecretValues() // its own Services map
		for name, overlay := range kept.Services {
			overlay.Domains = nil
			overlay.Publish = nil // an address belongs to an environment, as a domain does
			kept.Services[name] = overlay
		}
		file = &kept
	}
	// The ID may be too long with the place in front of it, and the settings
	// may have changed since the source was saved: refuse now, not at its first
	// deploy. An app with no definition yet is only a name: nothing to check.
	if a.Defined() {
		if err := s.deployer.Validate(withoutDomainScales(a)); err != nil {
			return store.AppRecord{}, nil, err
		}
	}

	// A site is copied into the new app's own folder before the app exists (feature 064, D8): a copy the
	// bucket refuses inserts nothing.
	if a.HasSite() {
		// An app that exists is refused first, so no archive is put in its folder.
		if _, err := s.store.GetApp(ctx, a.ID); err == nil {
			return store.AppRecord{}, nil, &RefusalError{Field: "to",
				Err: fmt.Errorf("%w: %q already has app %q", ErrAppExists, to, place.Name)}
		} else if !errors.Is(err, store.ErrNotFound) {
			return store.AppRecord{}, nil, err
		}
		if err := s.copiedSites(ctx, appID, &a); err != nil {
			return store.AppRecord{}, nil, err
		}
	}

	rec, err := s.store.InsertApp(ctx, a, file)
	if errors.Is(err, store.ErrAlreadyExists) {
		return store.AppRecord{}, nil, &RefusalError{Field: "to",
			Err: fmt.Errorf("%w: %q already has app %q", ErrAppExists, to, place.Name)}
	}
	if err != nil {
		return store.AppRecord{}, nil, err
	}
	// A new app is hardened unless its source runs with Docker's defaults: the copy runs as the source does, and
	// its owner turns hardening on when they choose (feature 067, plan D5). Promote never changes this: its target
	// exists and keeps its own setting. If the write fails the copy stays hardened, the safe side.
	if hardened, err := s.store.AppHardened(ctx, appID); err != nil {
		s.log.Warn("copy: read the hardening of the source", "app", appID, "error", err)
	} else if !hardened {
		if _, err := s.store.SetAppHardened(ctx, a.ID, false); err != nil {
			s.log.Warn("copy: keep Docker's defaults for the copy", "app", a.ID, "error", err)
		}
	}
	s.appChanged(a.ID)
	s.audit(ctx, audit.Entry{Action: audit.ActionCopied, Resource: appResource(a.ID),
		Changes: []audit.Change{{Path: "copiedFrom", Op: audit.OpAdded, To: appID}}})

	var missing []MissingSecret
	for _, svc := range a.Services {
		for _, sec := range svc.Secrets {
			if sec.IsReference() {
				continue // a reference or template is read at the deploy: nothing to type
			}
			missing = append(missing, MissingSecret{Service: svc.Name, Name: sec.Name})
		}
	}
	return rec, missing, nil
}

// copiedSites puts the site archives of the copy a (which names the source's destinations still) in the
// destination the new app's own rules choose, and in its own folder there (feature 064, D8).
func (s *Service) copiedSites(ctx context.Context, sourceID string, a *app.App) error {
	for i := range a.Services {
		svc := &a.Services[i]
		if svc.Site == nil {
			continue
		}
		from := svc.Site.Destination
		name, err := s.siteDestinationName(ctx, a.ID, "", "")
		if err != nil {
			return err
		}
		svc.Site.Destination = name
		if err := s.copySiteArchive(ctx, a.ID, siteCopy{service: svc.Name, site: *svc.Site, fromApp: sourceID, fromDest: from}); err != nil {
			return err
		}
	}
	return nil
}
