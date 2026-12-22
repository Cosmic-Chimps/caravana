// Package deploy runs one deploy against the outside world: it checks an
// app, pins its images through the registry, registers the translated job
// with Nomad and follows Nomad's rollout to its end. It records nothing
// itself; package service does that.
//
// This and package nomadjob are the only packages that know about Nomad
// (constitution VI).
package deploy

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/registry"
)

// Errors callers can check with errors.Is. The API maps each to its own
// error code.
var (
	ErrImageNotFound       = errors.New("image not found")
	ErrRegistryUnavailable = errors.New("registry unavailable")
	// ErrRegistryAuth: the registry refused the credentials Caravana has stored
	// for it (feature 017).
	ErrRegistryAuth     = errors.New("registry refused the stored credentials")
	ErrJobConflict      = errors.New("job conflict")
	ErrNomadUnavailable = errors.New("nomad unavailable")
	ErrNomadRejected    = errors.New("nomad rejected the job")
)

// ImageError is a failure to pin one service's image. It matches
// ErrImageNotFound, ErrRegistryAuth or ErrRegistryUnavailable with errors.Is,
// and the registry's own error too.
type ImageError struct {
	Field string // services[i].image
	Image string // as the user wrote it
	Err   error  // the registry's error

	kind error // ErrImageNotFound, ErrRegistryAuth or ErrRegistryUnavailable
}

// imageKind says which of the deploy's image errors a registry error is.
func imageKind(err error) error {
	switch {
	case errors.Is(err, registry.ErrNotFound):
		return ErrImageNotFound
	case errors.Is(err, registry.ErrUnauthorized):
		return ErrRegistryAuth
	}
	return ErrRegistryUnavailable
}

func (e *ImageError) Error() string { return e.Err.Error() }

// Unwrap returns both errors, so errors.Is finds either. (An Unwrap that
// returns a slice is Go's way of wrapping several errors at once.)
func (e *ImageError) Unwrap() []error { return []error{e.kind, e.Err} }

// Timing holds the waits the deploy flow uses. Tests shorten them; the zero
// value of each field means the default.
type Timing struct {
	// ImageTimeout bounds resolving one image. Default 10 s.
	ImageTimeout time.Duration
	// PollGap is the shortest time between two rollout queries. Default 1 s.
	PollGap time.Duration
	// BackoffStart and BackoffMax bound the wait after a failed Nomad call:
	// it doubles from start up to max. Defaults 1 s and 30 s.
	BackoffStart, BackoffMax time.Duration
	// VersionRetries are the waits between tries to read back the job
	// version after registering. Default 0.5 s, then 1 s.
	VersionRetries []time.Duration
	// UnansweredWaits are the waits of a step of the sqlite or opensearch engine
	// that Nomad answered with an exit 0 and nothing else (runStepAgain): the step
	// is run again after each, so one more than their number is the tries made.
	// Each step watches its result file for their sum for a sign that the script
	// started, and is run again when there is none, or when the script says its
	// input never arrived. Default 1 s, 2 s, 4 s, then 8 s.
	UnansweredWaits []time.Duration
	// StopGrace is the wait between the TERM and the KILL that stop a command
	// that ran past its limit (RunCommand), and StopWait bounds the whole stop,
	// its execs and waits together. Defaults 5 s and 45 s.
	StopGrace, StopWait time.Duration
	// VolumeDeleteWait bounds retrying a volume delete that Nomad refuses
	// because a stopping copy still uses it. Default 60 s.
	VolumeDeleteWait time.Duration
	// UsageTimeout bounds reading one copy's CPU and memory. Default 2 s.
	UsageTimeout time.Duration
	// RenderGap is the time between two reads of a copy's rendered volume
	// request, and RenderWait how long Caravana waits for it to show the
	// request before restarting the copy all the same. Defaults 500 ms and
	// 10 s: a copy whose template Nomad still watches shows it within a
	// second, and one it doesn't (after an agent restart) never will, while
	// "Back up now" waits for this inside a request the server cuts at 30 s.
	RenderGap, RenderWait time.Duration
	// RenderPatience is how long one of those reads must have waited, when the
	// caller's deadline cuts it, to count as Nomad not answering rather than the
	// caller's time running out. Default 3 s: a healthy read takes milliseconds.
	RenderPatience time.Duration
	// LabelWait is how long SetNodeLabels waits for Nomad's servers to show a
	// node's new metadata (feature 042). Default 15 s: they showed it after 8
	// to 10 s in the lab.
	LabelWait time.Duration
	// StreamLifetime is how long one connection to Nomad's event stream lives
	// before FollowEvents renews it. Default 10 minutes.
	StreamLifetime time.Duration
	// ArchivePlaceWait is how long an archive job (feature 045) may have no copy
	// before Caravana gives up: the server that holds the volume isn't placing
	// work. ArchiveWait bounds the whole archive. Defaults 5 and 30 minutes.
	ArchivePlaceWait, ArchiveWait time.Duration
	// CheckWait is how long CheckBackupPlaces (feature 052) waits for its job to
	// end, copy or not. Default 90 s. CheckCall bounds each step around that wait:
	// the start of the job (its variable and its register), one look at its copy,
	// and the reading of its output. Default 10 s.
	CheckWait, CheckCall time.Duration
}

// DefaultStopWait is Timing.StopWait's default: the longest the stop of a command that ran
// past its limit takes (RunCommand). The service adds it to a command's limit for the time
// its answer may take.
const DefaultStopWait = 45 * time.Second

// LabelWaitOrDefault is LabelWait with its default, for a caller that bounds a call of SetNodeLabels.
func (t Timing) LabelWaitOrDefault() time.Duration { return t.withDefaults().LabelWait }

func (t Timing) withDefaults() Timing {
	if t.ImageTimeout == 0 {
		t.ImageTimeout = 10 * time.Second
	}
	if t.PollGap == 0 {
		t.PollGap = time.Second
	}
	if t.BackoffStart == 0 {
		t.BackoffStart = time.Second
	}
	if t.BackoffMax == 0 {
		t.BackoffMax = 30 * time.Second
	}
	if t.RenderGap == 0 {
		t.RenderGap = 500 * time.Millisecond
	}
	if t.RenderWait == 0 {
		t.RenderWait = 10 * time.Second
	}
	if t.RenderPatience == 0 {
		t.RenderPatience = 3 * time.Second
	}
	if t.LabelWait == 0 {
		t.LabelWait = 15 * time.Second
	}
	if t.StreamLifetime == 0 {
		t.StreamLifetime = 10 * time.Minute
	}
	if t.ArchivePlaceWait == 0 {
		t.ArchivePlaceWait = 5 * time.Minute
	}
	if t.ArchiveWait == 0 {
		t.ArchiveWait = 30 * time.Minute
	}
	if t.CheckWait == 0 {
		t.CheckWait = 90 * time.Second
	}
	if t.CheckCall == 0 {
		t.CheckCall = 10 * time.Second
	}
	if t.StopGrace == 0 {
		t.StopGrace = 5 * time.Second
	}
	if t.StopWait == 0 {
		t.StopWait = DefaultStopWait
	}
	if t.VolumeDeleteWait == 0 {
		t.VolumeDeleteWait = time.Minute
	}
	if t.VersionRetries == nil {
		t.VersionRetries = []time.Duration{500 * time.Millisecond, time.Second}
	}
	if t.UnansweredWaits == nil {
		t.UnansweredWaits = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	}
	return t
}

// Deployer deploys apps to one Nomad cluster.
type Deployer struct {
	nomad    *api.Client
	registry *registry.Client
	settings nomadjob.Settings
	cache    hostCache // node resources and job lifecycles kept between calls (host.go)

	// Timing is read on every call; set it before the Deployer is used.
	Timing Timing

	// VersionAliases says which job versions were made by a scale step and
	// which deployment's version each one scaled: app ID, then job version,
	// to the deployment's version. Nomad makes a new job version for a scale
	// (feature 043, research R1) and updates the running copies to it, so the
	// copies' versions would read as if a deployment had happened; Copies,
	// AllCopies and LogCopies show the deployment's instead, and so the live
	// version, the Running tab and Restart all agree with the deployment
	// history. nil leaves versions as Nomad has them, and so does an error
	// (the caller logs it). Set it before the Deployer is used.
	VersionAliases func(ctx context.Context) (map[string]map[uint64]uint64, error)
}

// clientConnTimeout is how long the Nomad client library tries a node's own
// address, before it goes through the server instead (log reads, research
// R10). It is the library's default; it is set here so that a change in the
// library doesn't slow every log read down when the node isn't reachable.
const clientConnTimeout = time.Second

// setConnTimeout sets the library's one package-wide setting, once, before
// the first client exists, so nothing reads it while it is written.
var setConnTimeout sync.Once

// NewNomadClient builds the Nomad API client. It makes no request, so it
// works while Nomad is down. Other NOMAD_* variables (TLS, namespace, region)
// are read by the Nomad client itself.
func NewNomadClient(addr, token string) (*api.Client, error) {
	setConnTimeout.Do(func() { api.ClientConnTimeout = clientConnTimeout })
	cfg := api.DefaultConfig()
	cfg.Address = addr
	cfg.SecretID = token
	c, err := api.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("nomad client for %s: %w", addr, err)
	}
	return c, nil
}

// New returns a Deployer. It sets reg.Credentials to read the credentials
// Caravana keeps for a registry (pullCredentials), unless the caller set
// its own, so every digest lookup through reg can log in to a private one.
func New(nomad *api.Client, reg *registry.Client, s nomadjob.Settings) *Deployer {
	d := &Deployer{nomad: nomad, registry: reg, settings: s}
	if reg != nil && reg.Credentials == nil {
		reg.Credentials = d.pullCredentials
	}
	return d
}

// HelperImages are the digest-pinned images of the helper tasks and jobs this deployer gives an app
// (nomadjob.Settings.HelperImages): the clean-up of a server's images keeps them.
func (d *Deployer) HelperImages() []string { return d.settings.HelperImages() }

// BuildImages are the images of a build job's two tasks (feature 050), pinned by digest.
func (d *Deployer) BuildImages() []string { return d.settings.BuildImages() }

// BuildJob builds the job of build spec.BuildID with this deployer's settings (the builder's
// and the Git image among them). See nomadjob.BuildJob.
func (d *Deployer) BuildJob(spec nomadjob.BuildSpec) *api.Job {
	if spec.BuilderImage == "" {
		spec.BuilderImage = d.settings.BuildImages()[0]
	}
	if spec.GitImage == "" {
		spec.GitImage = d.settings.BuildImages()[1]
	}
	return nomadjob.BuildJob(spec)
}

// ScanImage is the image scanner's image (feature 044), pinned by digest.
func (d *Deployer) ScanImage() string { return d.settings.ScanImage() }

// Validate checks everything that doesn't need the registry or Nomad: the
// app's rules, Nomad's limits and every image reference. Errors are
// *app.FieldError. It is pure.
func (d *Deployer) Validate(a app.App) error {
	if err := nomadjob.Check(a, d.settings); err != nil {
		return err
	}
	for i, svc := range a.Services {
		if _, err := registry.Parse(svc.Image); err != nil {
			return app.NewFieldError(fmt.Sprintf("services[%d].image", i), "%v", err)
		}
	}
	return nil
}

// Resolve pins every service's image, in service order, and returns service
// name → pinned image. Each image gets its own time budget. A reference
// with both a tag and a digest gives a warning: the tag has no effect. The
// first failure stops it and is an *ImageError.
func (d *Deployer) Resolve(ctx context.Context, a app.App) (map[string]string, []app.Warning, error) {
	return d.ResolveWith(ctx, a, nil)
}

// ResolveWith is Resolve for an app some of whose services were built (feature
// 050): prepinned says, by service name, the image a build pushed, already
// pinned ("repo@sha256:…"), which is used as it is. A built service that has no
// entry there is a field error: its image is a repository to push to, with no
// tag to look up.
func (d *Deployer) ResolveWith(ctx context.Context, a app.App, prepinned map[string]string) (map[string]string, []app.Warning, error) {
	timing := d.Timing.withDefaults()
	digests := make(map[string]string, len(a.Services))
	var warnings []app.Warning
	for i, svc := range a.Services {
		field := fmt.Sprintf("services[%d].image", i)
		if image, ok := prepinned[svc.Name]; ok {
			digests[svc.Name] = image
			continue
		}
		if svc.Build != nil {
			return nil, nil, app.NewFieldError(field, "service %q is built from source: its image is what the build pushed, so it can't be looked up", svc.Name)
		}
		ref, err := registry.Parse(svc.Image)
		if err != nil {
			return nil, nil, app.NewFieldError(field, "%v", err)
		}
		if ref.IgnoredTag != "" {
			warnings = append(warnings, app.Warning{Field: field,
				Message: fmt.Sprintf("tag %q is ignored: the digest pins the image", ref.IgnoredTag)})
		}

		imageCtx, cancel := context.WithTimeout(ctx, timing.ImageTimeout)
		pinned, err := d.registry.Resolve(imageCtx, ref)
		cancel()
		if err != nil {
			return nil, nil, &ImageError{Field: field, Image: svc.Image, Err: err, kind: imageKind(err)}
		}
		digests[svc.Name] = pinned
	}
	return digests, warnings, nil
}

// ResolveImage pins one image reference by digest ("repo@sha256:…"), as Resolve
// does for each service of an app, reading with the stored credentials within
// the image timeout. A registry that can't be read is an *ImageError with no
// field: the caller names the service. Feature 066 uses it to find what a tag
// points at now.
func (d *Deployer) ResolveImage(ctx context.Context, image string) (string, error) {
	ref, err := registry.Parse(image)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", image, err)
	}
	imageCtx, cancel := context.WithTimeout(ctx, d.Timing.withDefaults().ImageTimeout)
	defer cancel()
	pinned, err := d.registry.Resolve(imageCtx, ref)
	if err != nil {
		return "", &ImageError{Image: image, Err: err, kind: imageKind(err)}
	}
	return pinned, nil
}

// ListTags lists the tags of image's repository (the tag or digest in image is
// ignored), reading them with the stored credentials like a deploy does, within
// the image timeout. A registry that can't be read is an *ImageError (it matches
// ErrImageNotFound, ErrRegistryAuth or ErrRegistryUnavailable) with no field:
// the caller names the service. Feature 066 uses it to find a newer version.
func (d *Deployer) ListTags(ctx context.Context, image string) ([]string, error) {
	ref, err := registry.Parse(image)
	if err != nil {
		return nil, fmt.Errorf("list tags of %q: %w", image, err)
	}
	imageCtx, cancel := context.WithTimeout(ctx, d.Timing.withDefaults().ImageTimeout)
	defer cancel()
	tags, err := d.registry.Tags(imageCtx, ref)
	if err != nil {
		return nil, &ImageError{Image: image, Err: err, kind: imageKind(err)}
	}
	return tags, nil
}

// CheckDigests checks that every service's pinned image in digests (service
// name → "repo@sha256:…", as Resolve returns them) is still in its
// registry, in service order. The first image that is gone or can't be
// checked is an *ImageError on that service's image field.
func (d *Deployer) CheckDigests(ctx context.Context, a app.App, digests map[string]string) error {
	timing := d.Timing.withDefaults()
	for i, svc := range a.Services {
		field := fmt.Sprintf("services[%d].image", i)
		ref, err := registry.Parse(digests[svc.Name])
		if err != nil || ref.Digest == "" {
			return app.NewFieldError(field, "no pinned image recorded for service %q", svc.Name)
		}
		imageCtx, cancel := context.WithTimeout(ctx, timing.ImageTimeout)
		err = d.registry.Exists(imageCtx, ref)
		cancel()
		if err != nil {
			return &ImageError{Field: field, Image: digests[svc.Name], Err: err, kind: imageKind(err)}
		}
	}
	return nil
}
