package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Copy is one running (or ended) copy of a service. It is deploy's type,
// re-exported so the API and the UI never import deploy.
type Copy = deploy.Copy

// Progress is how far a rollout has got. It is deploy's type, re-exported so
// the API and the UI never import deploy for it.
type Progress = deploy.Progress

// AppState is the one-word answer to "is this app up?" (research R7).
type AppState string

// The states of an app. The first matching rule of statusOf wins.
const (
	StateRollingOut AppState = "rolling_out" // the latest deployment is pending or running
	StateHealthy    AppState = "healthy"     // healthy copies of the live version >= wanted
	StateDegraded   AppState = "degraded"    // some, but not all, wanted copies are healthy
	StateNotRunning AppState = "not_running" // no healthy copy, at least one wanted
	StateUnknown    AppState = "unknown"     // Nomad couldn't be read
	StateStopped    AppState = "stopped"     // the owner stopped the app (feature 020.5); it wins over every other state
)

// AppStatus is what is true about an app right now, from the store and
// Nomad together.
type AppStatus struct {
	State         AppState
	WantedCopies  int     // the sum of each service's copies: its replicas (nil = 1), or for a scaled service the count it has now
	HealthyCopies int     // healthy copies of the live version; 0 when Nomad is unreadable
	LiveVersion   *uint64 // the job version the healthy copies run; nil if none is healthy
	NomadError    string  // why the state is unknown (also set while rolling out, if Nomad is unreadable)
	// ReportedCopies is how many copies Nomad reports that haven't ended (starting,
	// healthy, failing their checks, or disconnected with their server), whatever their version; 0 when Nomad is
	// unreadable. It tells "none of them is healthy" from "there are none". Not in
	// the API: a console sentence needs it.
	ReportedCopies int
	// Services is the same two counts per service, in the app's service order,
	// so a page can say which service is short. Empty for an app with no services.
	Services []ServiceStatus
}

// ServiceStatus is one service's share of an AppStatus: the copies it asks
// for and the healthy ones of the live version.
type ServiceStatus struct {
	Name    string
	Wanted  int
	Healthy int
}

// AppSummary is an app with its status and newest deployment, for lists and
// headers.
type AppSummary struct {
	store.AppRecord
	Status         AppStatus
	LastDeployment *store.DeploymentRecord // nil if the app was never deployed
}

// wantedCopies is how many copies the stored app asks for. counts is the
// count each scaled service has now, by service name (feature 043); nil for an
// app that has none.
func wantedCopies(a app.App, counts map[string]int) int {
	n := 0
	for _, svc := range a.Services {
		n += serviceCopies(svc, counts)
	}
	return n
}

// serviceCopies is how many copies one service asks for. An unscaled service
// asks for its replicas (nil = 1). A scaled service asks for the count it has
// now, which the autoscaler and every deploy keep in counts; until one is
// stored it asks for its starting count. Replicas alone would call a service
// scaled down to 1 of a starting 3 degraded.
func serviceCopies(svc app.Service, counts map[string]int) int {
	if svc.Scale != nil {
		if n, ok := counts[svc.Name]; ok {
			return n
		}
		return svc.CountFor(nil)
	}
	return svc.CountFor(nil)
}

// statusOf derives an app's status (data-model "App status"). It is pure: no
// I/O, so the table test calls it directly. nomadErr is non-nil when copies
// couldn't be read; copies is then ignored. counts is the count each scaled
// service has now (see serviceCopies).
//
// Rules, in order: latest deployment pending or running is rolling_out;
// unreadable Nomad is unknown; healthy >= wanted, with no service short of its
// own copies, is healthy (a surplus in one service must not hide a missing
// copy in another); healthy > 0 is degraded; otherwise not_running.
//
// A copy is healthy when deploy marked it so, and Nomad hasn't told it to stop
// (a copy on its way out, after a Stop or while a Start replaces it, serves
// nothing for long). The live version is the newest version that has a
// healthy copy, and only copies of that version count, so a healthy copy of
// an old version never hides a broken new one. A disconnected copy (its server
// stopped answering) isn't healthy: nobody can say it serves, so the app reads
// degraded or not running while it is out of reach. That is a fact about the
// app, not a problem to raise: the needs-you list says nothing about it until
// Nomad gives up on the copy (see consideredCopy).
func statusOf(a app.App, counts map[string]int, latest *store.DeploymentRecord, copies []deploy.Copy, nomadErr error) AppStatus {
	st := AppStatus{WantedCopies: wantedCopies(a, counts)}
	if nomadErr != nil {
		st.NomadError = nomadErr.Error()
		copies = nil
	}

	for _, c := range copies {
		if !c.Terminal && !c.Stopping {
			st.ReportedCopies++
		}
		if c.Status != deploy.CopyHealthy || c.Stopping {
			continue
		}
		if st.LiveVersion == nil || c.Version > *st.LiveVersion {
			st.LiveVersion = new(c.Version)
			st.HealthyCopies = 0
		}
		if c.Version == *st.LiveVersion {
			st.HealthyCopies++
		}
	}

	// The same count per service: healthy copies of the live version, as above.
	anyShort := false
	for _, svc := range a.Services {
		ss := ServiceStatus{Name: svc.Name, Wanted: serviceCopies(svc, counts)}
		if st.LiveVersion != nil {
			for _, c := range copies {
				if c.Service == svc.Name && c.Status == deploy.CopyHealthy && !c.Stopping && c.Version == *st.LiveVersion {
					ss.Healthy++
				}
			}
		}
		anyShort = anyShort || ss.Healthy < ss.Wanted
		st.Services = append(st.Services, ss)
	}

	switch {
	case latest != nil && (latest.Status == store.StatusPending || latest.Status == store.StatusRunning):
		st.State = StateRollingOut
	case nomadErr != nil:
		st.State = StateUnknown
	case st.WantedCopies > 0 && st.HealthyCopies >= st.WantedCopies && !anyShort:
		st.State = StateHealthy
	case st.HealthyCopies > 0:
		st.State = StateDegraded
	default:
		st.State = StateNotRunning
	}
	return st
}

// statusOfRecord is statusOf for a stored app: a stopped app (feature 020.5) is
// stopped whatever its copies or Nomad say, since stopping is the owner's
// decision and the store knows it. The counts stay as statusOf made them.
func statusOfRecord(rec store.AppRecord, counts map[string]int, latest *store.DeploymentRecord, copies []deploy.Copy, nomadErr error) AppStatus {
	st := statusOf(rec.App, counts, latest, copies, nomadErr)
	if rec.StoppedAt != nil {
		st.State = StateStopped
	}
	return st
}

// ListApps returns every app with its status, by ID. It makes one Nomad
// request for all apps. When Nomad can't be read, the error is logged once
// and every summary says unknown: the stored data is still worth showing, so
// this never returns a Nomad error.
func (s *Service) ListApps(ctx context.Context) ([]AppSummary, error) {
	return s.ListAppsIn(ctx, "", "")
}

// ListAppsIn is ListApps for one project and/or one environment ("" means
// any; an environment name alone matches that name in every project). A
// project, or an environment of the project, that doesn't exist is
// ErrProjectNotFound or ErrEnvironmentNotFound, so a typo is not an empty list.
func (s *Service) ListAppsIn(ctx context.Context, project, environment string) ([]AppSummary, error) {
	switch {
	case project != "" && environment != "":
		if err := s.requireEnvironment(ctx, project, environment); err != nil {
			return nil, err
		}
	case project != "":
		if err := s.requireProject(ctx, project); err != nil {
			return nil, err
		}
	}
	recs, err := s.store.ListAppsIn(ctx, project, environment)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	// A member sees the apps of the places where their role is view or more (feature 053).
	v := s.visible(ctx)
	recs = slices.DeleteFunc(recs, func(r store.AppRecord) bool { return !v.place(r.Place.Project, r.Place.Environment) })
	// A deploy token sees only the apps its scope covers (feature 068).
	if who, ok := PrincipalFrom(ctx); ok && who.Scope != nil {
		recs = slices.DeleteFunc(recs, func(r store.AppRecord) bool { return !who.Scope.Covers(r.Place) })
	}
	latest, err := s.store.LatestDeployments(ctx)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	byJob, nomadErr := s.deployer.AllCopies(ctx)
	if nomadErr != nil {
		s.log.Warn("can't read copies from Nomad; apps show as unknown", "error", nomadErr)
	}
	counts, err := s.store.ServiceCounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}

	out := make([]AppSummary, 0, len(recs))
	for _, rec := range recs {
		sum := AppSummary{AppRecord: rec}
		if d, ok := latest[rec.App.ID]; ok {
			sum.LastDeployment = &d
		}
		// The job ID is the app ID (constitution II). A missing key is a nil slice.
		sum.Status = statusOfRecord(rec, counts[rec.App.ID], sum.LastDeployment, byJob[rec.App.ID], nomadErr)
		out = append(out, sum)
	}
	return out, nil
}

// AppSummary returns one app with its status. An unknown app is
// store.ErrNotFound. As with ListApps, a Nomad failure is logged and shows as
// an unknown status, not an error.
func (s *Service) AppSummary(ctx context.Context, id string) (AppSummary, error) {
	rec, err := s.store.GetApp(ctx, id)
	if err != nil {
		return AppSummary{}, err
	}
	sum := AppSummary{AppRecord: rec}
	if recs, err := s.store.ListDeployments(ctx, id, 1); err != nil {
		return AppSummary{}, fmt.Errorf("app summary %q: %w", id, err)
	} else if len(recs) > 0 {
		sum.LastDeployment = &recs[0]
	}
	copies, nomadErr := s.deployer.Copies(ctx, id)
	if nomadErr != nil {
		s.log.Warn("can't read copies from Nomad; app shows as unknown", "app", id, "error", nomadErr)
	}
	counts, err := s.store.ServiceCounts(ctx)
	if err != nil {
		return AppSummary{}, fmt.Errorf("app summary %q: %w", id, err)
	}
	sum.Status = statusOfRecord(rec, counts[id], sum.LastDeployment, copies, nomadErr)
	return sum, nil
}

// RecentDeployments returns the newest deployments across all apps, newest
// first, at most limit of them (the caller validates limit). A member sees the
// deployments of the places where their role is view or more.
func (s *Service) RecentDeployments(ctx context.Context, limit int) ([]store.DeploymentRecord, error) {
	return s.recentVisible(ctx, limit, func(n int) ([]store.DeploymentRecord, error) {
		return s.store.ListRecentDeployments(ctx, n)
	})
}

// recentVisible fills a page of limit deployments with the ones the person may see. The store
// can't filter by role, so it reads more than limit rows, doubling, until the page is full or the
// store has no more (and gives up at maxRecentRead rows: the newest of the places the person sees
// are then all that was asked for).
func (s *Service) recentVisible(ctx context.Context, limit int, read func(n int) ([]store.DeploymentRecord, error)) ([]store.DeploymentRecord, error) {
	const maxRecentRead = 5000
	v := s.visible(ctx)
	if v.all {
		return read(limit)
	}
	for n := max(limit, 1); ; n *= 2 {
		n = min(n, maxRecentRead)
		rows, err := read(n)
		if err != nil {
			return nil, err
		}
		kept := make([]store.DeploymentRecord, 0, min(limit, len(rows)))
		for _, r := range rows {
			if v.place(r.Place.Project, r.Place.Environment) {
				kept = append(kept, r)
			}
		}
		if len(kept) >= limit || len(rows) < n || n >= maxRecentRead {
			return kept[:min(limit, len(kept))], nil
		}
	}
}

// RecentDeploymentsIn is RecentDeployments for one environment of a project
// (feature 027.5): newest first, at most limit of them. The caller validates
// limit.
func (s *Service) RecentDeploymentsIn(ctx context.Context, project, environment string, limit int) ([]store.DeploymentRecord, error) {
	return s.recentVisible(ctx, limit, func(n int) ([]store.DeploymentRecord, error) {
		return s.store.ListRecentDeploymentsIn(ctx, project, environment, n)
	})
}

// ListDeploymentsBefore returns the page of an app's deployments that comes
// after one ending at before: the deployments created earlier, newest first,
// at most limit of them (the caller validates limit). An unknown app is
// store.ErrNotFound.
func (s *Service) ListDeploymentsBefore(ctx context.Context, appID string, before time.Time, limit int) ([]store.DeploymentRecord, error) {
	return s.store.ListDeploymentsBefore(ctx, appID, before, limit)
}

// Progress reads how far a deployment's rollout has got. It is nil unless the
// deployment is running, has a job version, and Nomad has a rollout for that
// version; a final deployment never has progress, even if Nomad still keeps
// its rollout. A Nomad failure is an error: callers that can do without
// progress (the API, the pages) log it and leave progress out.
func (s *Service) Progress(ctx context.Context, rec store.DeploymentRecord) (*Progress, error) {
	if rec.Status != store.StatusRunning || rec.JobVersion == nil {
		return nil, nil
	}
	p, found, err := s.deployer.Progress(ctx, rec.AppID, *rec.JobVersion)
	if err != nil {
		return nil, fmt.Errorf("progress of deployment %q: %w", rec.Deployment.ID, err)
	}
	if !found {
		return nil, nil
	}
	return &p, nil
}

// ErrAppExists is CreateApp's refusal of an ID that is already stored.
var ErrAppExists = errors.New("an app with this ID already exists")

// CreateApp saves a new app and starts its first deployment, as Deploy does
// for the same app, except that it never replaces a stored one: an existing
// ID is ErrAppExists, and nothing changes (research R14). The console's New
// app and POST /v1/apps call it.
//
// Validation errors are *app.FieldError and nothing is saved. The store, not a
// look-before-you-leap check, decides who owns the ID, so of two creates at
// once exactly one wins. Once the app is saved, errors are *DeployError, as
// for Deploy: the app stays, and its failed deployment is recorded.
func (s *Service) CreateApp(ctx context.Context, a app.App, trigger app.Trigger) (store.DeploymentRecord, error) {
	if err := s.allowCreate(ctx, a.ID); err != nil {
		return store.DeploymentRecord{}, err
	}
	if err := s.allowReferences(ctx, a); err != nil {
		return store.DeploymentRecord{}, err
	}
	a = a.WithLowercaseHosts()
	if err := s.deployer.Validate(a); err != nil {
		return store.DeploymentRecord{}, err
	}
	a = withBuildDefaults(a)
	// A preview of a project with a preview password is Team only (spec 049 D6).
	a, previewWarnings := s.applyPreviewTeamOnly(ctx, a)
	if err := s.checkConsoleDomain(a); err != nil {
		return store.DeploymentRecord{}, err
	}
	if err := s.checkPlace(ctx, a.ID); err != nil {
		return store.DeploymentRecord{}, err
	}
	// A new built app is created with its first build: it needs its Git access and registry entry
	// (feature 050), and a deploy key or token can't exist before the app does, so only a public
	// repository can be created this way (the console's "Create, then add access" is CreateAppOnly).
	if err := s.checkBuild(ctx, a); err != nil {
		return store.DeploymentRecord{}, err
	}
	// Only names are stored, as saveApp does; the values go to the secret store, in deploy.
	if _, err := s.store.InsertApp(ctx, a.WithoutSecretValues(), nil); errors.Is(err, store.ErrAlreadyExists) {
		return store.DeploymentRecord{}, fmt.Errorf("app %q: %w", a.ID, ErrAppExists)
	} else if err != nil {
		return store.DeploymentRecord{}, err
	}
	s.appChanged(a.ID)
	return s.deploy(ctx, a, trigger, made{warnings: previewWarnings, action: audit.ActionCreated, diff: true})
}

// ErrAppNotDefined is the refusal of a deploy "as stored" of an app that has
// no services yet (one saved by CreateAppOnly with only a name). Nothing is
// recorded; a deploy that brings a definition works as for any app.
var ErrAppNotDefined = errors.New("the app has no definition yet: deploy it with one (a body, a Compose file or Configure)")

// CreateAppOnly saves a new app without deploying it: no deployment is
// recorded and nothing reaches Nomad. The app may carry a full definition
// (its first redeploy then deploys it as stored, which is what a webhook does)
// or none: with no services it is only a name, and the first deploy that sends
// a definition gives it one. An existing ID is ErrAppExists, as for CreateApp.
//
// A definition is checked as a deploy would check it (*app.FieldError), except
// for what a deploy needs from the installation (secret values, a backup
// destination), which the deploy that comes later checks. Secret values are
// only ever sent with a deploy, so one here is refused naming its field, never
// dropped; secret names are kept. The ID's project and environment must exist.
func (s *Service) CreateAppOnly(ctx context.Context, a app.App) (store.AppRecord, error) {
	if err := s.allowCreate(ctx, a.ID); err != nil {
		return store.AppRecord{}, err
	}
	if err := s.allowReferences(ctx, a); err != nil {
		return store.AppRecord{}, err
	}
	a = a.WithLowercaseHosts()
	if a.Defined() {
		if err := s.deployer.Validate(a); err != nil {
			return store.AppRecord{}, err
		}
		a = withBuildDefaults(a)
		if err := s.checkConsoleDomain(a); err != nil {
			return store.AppRecord{}, err
		}
	} else {
		if strings.ContainsFunc(a.Name, unicode.IsControl) {
			return store.AppRecord{}, app.NewFieldError("name", "must not contain control characters")
		}
		// The stored document says "services": [], not null.
		a.Source = app.Source{Kind: app.SourceImage}
		a.Services = []app.Service{}
	}
	// A new app is placed by its ID, so it also checks the ID's own form
	// (app.PlaceOf), which is all an app without services needs.
	if err := s.checkPlace(ctx, a.ID); err != nil {
		return store.AppRecord{}, err
	}
	for i, svc := range a.Services {
		for j, sec := range svc.Secrets {
			if sec.Value != nil {
				return store.AppRecord{}, app.NewFieldError(fmt.Sprintf("services[%d].secrets[%d].value", i, j),
					"secret values are sent with a deploy; create the app with the secret's name only")
			}
		}
	}
	rec, err := s.store.InsertApp(ctx, a.WithoutSecretValues(), nil)
	if errors.Is(err, store.ErrAlreadyExists) {
		return store.AppRecord{}, fmt.Errorf("app %q: %w", a.ID, ErrAppExists)
	}
	if err != nil {
		return store.AppRecord{}, err
	}
	s.appChanged(a.ID)
	s.noteApp(ctx, audit.ActionCreated, a.ID, nil, appChanges(nil, a)...)
	return rec, nil
}

// Copies lists an app's copies: every copy that hasn't ended, plus the ended
// copies of the newest job version Nomad still keeps, ordered by service,
// then version (newest first), then start time (research R8). The filter and
// the order are deploy's; the service adds the app check, so an unknown app
// is store.ErrNotFound before Nomad is asked. When Nomad can't be read the
// error is one of deploy's (ErrNomadUnavailable): a list of copies has no
// stored fallback, so callers say that Nomad can't be reached.
func (s *Service) Copies(ctx context.Context, appID string) ([]Copy, error) {
	_, copies, err := s.appCopies(ctx, appID)
	return copies, err
}

// AllCopies lists every app's copies in one request, by app ID, each list
// filtered and ordered as Copies does (feature 027: the Operator Overview draws
// the host's copies across apps). Jobs that aren't apps (Traefik, a backup run)
// are left out. When Nomad can't be read the error is one of deploy's
// (ErrNomadUnavailable).
func (s *Service) AllCopies(ctx context.Context) (map[string][]Copy, error) {
	byJob, err := s.deployer.AllCopies(ctx)
	if err != nil {
		return nil, fmt.Errorf("list copies: %w", err)
	}
	recs, err := s.store.ListApps(ctx)
	if err != nil {
		return nil, fmt.Errorf("list copies: %w", err)
	}
	v := s.visible(ctx)
	out := make(map[string][]Copy, len(recs))
	for _, rec := range recs {
		if v.place(rec.Place.Project, rec.Place.Environment) {
			out[rec.App.ID] = byJob[rec.App.ID]
		}
	}
	return out, nil
}

// appCopies is Copies, with the stored app it checked.
func (s *Service) appCopies(ctx context.Context, appID string) (app.App, []Copy, error) {
	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return app.App{}, nil, err
	}
	copies, err := s.deployer.Copies(ctx, appID)
	if err != nil {
		return app.App{}, nil, fmt.Errorf("list copies of %q: %w", appID, err)
	}
	return rec.App, copies, nil
}

// DeleteAnswerWithin is the longest DeleteApp can take to answer: the lock wait, the budget of the
// Nomad and secret store steps with the longest stop wait of any app (deploy.MaxVolumeStopWait), the budget of
// the steps that only log, and 5 s for the store: 35 + 15 + 35 + 5 + 5 = 95 s. The handlers that delete always
// set their write deadline to it, since the server's own (30 s) would drop the answer of a delete that waited
// out a deploy, or of an app whose copies take long to stop.
func (s *Service) DeleteAnswerWithin() time.Duration {
	return s.deleteLockWait + s.deleteBudget + deploy.MaxVolumeStopWait + s.deleteCleanup + deleteAnswerMargin
}

// DeleteStoppingWords is what the console and the API say to a delete that Caravana stopping ended before it held
// the app's lock (ErrStopping), at its first read or while it waited: nothing of the app was touched.
const DeleteStoppingWords = "Caravana is stopping, so nothing was deleted. Try again once it's back."

// ClosePreviewStoppingWords is what the console and the API say to a Close preview that Caravana stopping ended
// before it had deleted every app (ErrStopping): the apps deleted before then stay deleted, the environment stays.
func ClosePreviewStoppingWords(environment string) string {
	return "Caravana is stopping, so not every app in " + environment + " was deleted and the environment stays. Close it again once Caravana is back."
}

// deleteAnswerMargin is the time DeleteAnswerWithin leaves for the store's delete and the answer.
const deleteAnswerMargin = 5 * time.Second

// DeleteApp erases an app for good (research R16): its Nomad job is stopped
// and purged, its volumes and secrets are deleted, then the webhook token, the
// deployments and the app leave the store. Nomad goes first, so a Nomad,
// volume or secret store failure leaves the app in place; a job Nomad no longer
// has counts as purged, so the same call can simply be made again. A delete cut
// halfway (some of the app already gone, the app still stored) is finished by the
// next one. An unknown app is store.ErrNotFound.
//
// It takes the app's deploy lock, and waits for it at most DeleteLockWait, long enough
// to outlast a deploy: a volume backup or restore (which holds the same lock until it is
// settled), or another action, still holding it then is ErrAppBusy, and nothing was touched,
// a running build of the app included. Caravana stopping before the delete holds the lock (at its first read or
// during the wait) is ErrStopping, with nothing touched either. The run's own steps never wait for the delete, so the
// two can't deadlock, and deleting the app's volumes under a run that is archiving
// them would be worse than refusing. A deploy that was waiting for the lock finds the app deleted and
// gives up (also store.ErrNotFound). Rollout watchers of the app are stopped
// before the app goes, or they would ask Nomad about a job that no longer exists
// for as long as the process runs. Then the open pages hear of it: deleted for
// the app's own page, apps, activity and attention for the lists.
//
// Once it holds the lock the delete no longer follows ctx: its Nomad and secret
// store steps run on a context of their own within DeleteBudget, plus the time the
// app's copies with volumes take to stop (deploy.VolumeStopWait), which Nomad makes
// the volumes' delete wait for. A Nomad that stalls past that ends it with the
// deploy package's "didn't answer in time" error (NomadTimedOut). The steps that
// only log (DNS records, Team-only passwords, scans, reading the site archives to delete) then get
// DeleteCleanupBudget of their own, so a budget the Nomad steps used up doesn't skip them; the
// archives of a static site are deleted in the background, within siteMaintenanceTimeout, and Wait
// waits for that. The longest a delete takes is DeleteAnswerWithin; the handlers extend their write deadline to it.
func (s *Service) DeleteApp(ctx context.Context, id string) error {
	if err := s.deleteApp(ctx, id); err != nil {
		return err
	}
	s.noteApp(ctx, audit.ActionDeleted, id, nil)
	return nil
}

// deleteApp is DeleteApp without its note, for ClosePreview, which notes the close as one entry.
func (s *Service) deleteApp(ctx context.Context, id string) (failed error) {
	// Checked before the lock, so asking about an ID that doesn't exist
	// creates no state.
	if s.beforeDeleteRead != nil {
		s.beforeDeleteRead()
	}
	rec, err := s.store.GetApp(ctx, id)
	if err != nil {
		// Caravana stopping ended the request's context under the read, which then failed with the bare
		// "context canceled": that is ErrStopping, as the lock wait's is, not an error of ours. Not wrapped with
		// context.Canceled, which would say a command was cut short (StoppingRetryAfter).
		if s.caravanaStopping(ctx) && errors.Is(err, context.Canceled) {
			return fmt.Errorf("delete app %q: %w", id, ErrStopping)
		}
		return err
	}

	state, err := s.lockAppWithin(ctx, id, s.deleteLockWait)
	if err != nil {
		return err
	}
	defer state.mu.Unlock()

	// A build going for the app ends first: its job holds the cache volume (feature 050). Only once the delete
	// holds the lock: a build doesn't hold it, but a delete refused above must leave the build running.
	s.cancelBuild(id, errBuildDeleted)

	// From the lock on, the delete doesn't follow the caller: leaving the page must not stop it halfway. Its
	// Nomad and secret store steps share one limit instead, so a stalled Nomad ends it with an answer; the
	// copies with volumes add their stop time to it. Only the store's own delete below has none: once
	// Nomad's part is done the store must finish.
	stepCtx, cancel := context.WithTimeout(ownTime(ctx), s.deleteBudget+deploy.VolumeStopWait(rec.App))
	defer cancel()
	defer func() { spendIfStalled(ctx, stepCtx, failed) }()

	if err := s.deployer.Purge(stepCtx, id, s.owns(id)); err != nil {
		return fmt.Errorf("delete app %q: %w", id, err)
	}
	// The volumes go once the job is gone (Nomad refuses while a copy uses
	// one), and before the app's record, so a failure keeps the app and the
	// delete can be tried again.
	// Its other jobs (backup schedules, their runs, restores) go too. Its
	// backups stay in the destination: they exist to outlive mistakes.
	if err := s.deployer.DeleteAppJobs(stepCtx, id); err != nil {
		return fmt.Errorf("delete the backup jobs of app %q: %w", id, err)
	}
	if err := s.deployer.DeleteVolumes(stepCtx, id); err != nil {
		return fmt.Errorf("delete the volumes of app %q: %w", id, err)
	}
	// The Git access of its built services goes too (feature 050); its build cache went with the
	// volumes, and its build jobs with the other jobs.
	if err := s.deployer.DeleteGitAccessOfApp(stepCtx, id); err != nil {
		return fmt.Errorf("delete the Git access of app %q: %w", id, err)
	}
	// The secrets go before the app's record, so a failure here keeps the app
	// and the delete can be tried again (the purge above is safe to repeat).
	if err := s.secrets.Delete(stepCtx, id); err != nil {
		return fmt.Errorf("delete the secrets of app %q: %w", id, err)
	}

	// What is left only logs when it fails, and shares one short time of its own: a budget the steps above used
	// up must not skip it.
	cleanCtx, cleanCancel := context.WithTimeout(ownTime(ctx), s.deleteCleanup)
	defer cleanCancel()

	// The archives of a static site (feature 064) go with it: what to delete is read from the app's
	// definitions before they go, and the buckets are called in the background, after the answer. A failure
	// is logged: an archive left in a bucket is no reason to keep the app.
	s.deleteAppSiteArchives(cleanCtx, id)

	// The DNS records Caravana made for the app's hosts go with it (feature 048).
	// A failure is logged and the rows kept: the pass removes them later, since
	// store.DeleteApp leaves them for that.
	s.removeDNSRecords(cleanCtx, id)

	// Nomad let go of the job and of everything of the app's: the app must follow.
	s.mu.Lock()
	if state.stopWatchers != nil {
		state.stopWatchers()
	}
	s.mu.Unlock()
	hadTeamOnly := s.hasTeamPasswords(context.WithoutCancel(ctx), id)
	if err := s.store.DeleteApp(context.WithoutCancel(ctx), id); err != nil { // no limit: see above
		return err
	}
	state.deleted = true
	// The store deleted the app's Team-only passwords with it (feature 023):
	// Traefik's copy follows. A failure is logged; the next deploy of any app
	// with a Team-only domain writes the variable again.
	if hadTeamOnly {
		if err := s.syncTeamPasswords(cleanCtx); err != nil {
			s.log.Warn("remove a deleted app's Team-only passwords from Traefik", "app", id, "error", err)
		}
	}

	s.mu.Lock()
	if s.apps[id] == state {
		delete(s.apps, id)
	}
	s.mu.Unlock()

	s.publish(Change{AppID: id, What: ChangeDeleted})
	s.publish(Change{What: ChangeApps})
	s.publish(Change{What: ChangeActivity})
	s.publish(Change{What: ChangeAttention})
	// The scans of the images only this app ran go with it (feature 044).
	s.pruneScans(cleanCtx)
	return nil
}
