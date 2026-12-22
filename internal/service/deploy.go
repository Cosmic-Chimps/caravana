package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/compose"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// appState orders the deploys of one app (research R9). mu is held from
// image resolution through registration, so two deploys of the same app
// never interleave (DeleteApp takes it too). A volume run (volumebackup.go)
// holds it from writing its request until the run is settled, so a deploy that
// comes during a run waits for the run, and a run never starts in the middle of
// a deploy. The other fields belong to Service.mu, except deleted, which
// belongs to mu.
type appState struct {
	mu sync.Mutex
	// deleted is set by DeleteApp while it holds mu. A deploy that was waiting
	// for mu sees it and gives up, instead of registering a job for an app that
	// is gone.
	deleted bool
	// volumeRun is set (under Service.mu) from the moment a volume backup or
	// restore of the app claims it until the run is over. The run holds mu for
	// that whole time, which a second run could only wait out, for as long as
	// the first lasts; so it checks this first and is refused instead.
	volumeRun bool

	latest string // the most recently requested deployment

	// following counts the app's rollout watchers that are running (follow), under
	// Service.mu. A watcher writes the outcome, then still settles the app's
	// secrets under mu: WaitAppIdleForTests waits for it to reach zero.
	following int

	// watch is the context of the app's rollout watchers: a child of the
	// process context, created with the first watcher. stopWatchers ends it,
	// which is how DeleteApp stops them all (research R16).
	watch        context.Context
	stopWatchers context.CancelFunc
}

// Deploy validates the app, saves it and deploys it. It returns as soon as
// Nomad has accepted the job; a watcher records how the rollout ends.
//
// Validation errors are *app.FieldError, and nothing is saved. Once the
// deployment record exists, errors are *DeployError and the record says
// failed.
func (s *Service) Deploy(ctx context.Context, a app.App, trigger app.Trigger) (store.DeploymentRecord, error) {
	return recordOnly(s.saveAndDeploy(ctx, a, Condition{}, trigger, made{}, nil))
}

// recordOnly drops what a deploy shows only once (DeployResult.TeamPasswords),
// for the callers that answer with the record alone.
func recordOnly(res DeployResult, err error) (store.DeploymentRecord, error) {
	return res.DeploymentRecord, err
}

// asResult is a deploy's record as a DeployResult with nothing shown once.
func asResult(rec store.DeploymentRecord, err error) (DeployResult, error) {
	return DeployResult{DeploymentRecord: rec}, err
}

// made is what an app was made from: the Compose file it keeps (nil for a
// definition) and the warnings that input brought (a Compose file's changed
// meanings), recorded first in the deployment.
type made struct {
	file     *compose.Request
	warnings []app.Warning
	// dns is what the DNS check found (feature 048), for ensureDNSRecords to
	// act on; nil when the deploy didn't come through the check.
	dns *dnsPlan
	// action is what the audit log calls this deploy (feature 057): deployed when empty, created
	// when the deploy made the app, redeployed, rolled back, promoted, updated...
	action audit.Action
	// diff says the entry lists what changed from before (the stored app this deploy replaced, nil
	// for a new app); a redeploy of the stored app changes nothing and lists nothing.
	diff   bool
	before *app.App
	// upload, when set, runs once every check of the deploy has passed and before the app is saved: the
	// artifact the app names that lives outside Nomad (a static site's archive, feature 064) goes where
	// the deployment will fetch it. A refused deploy uploads nothing, and a failed upload saves nothing.
	upload func(context.Context) error
	// prepinned says, by service name, the pinned image a service runs without being looked up: an
	// update of images (feature 066) deploys the digest it scanned, and keeps every other service on
	// the digest it runs. A built service named here isn't built.
	prepinned map[string]string
	// imageUpdate is what the deployment updated, recorded beside it (nil for any other deploy).
	imageUpdate *app.ImageUpdate
	// allowed says the caller judged who may make this change (an update of images is an images-only
	// change by construction, which deploy level allows, even for an app that keeps its Compose file),
	// so saveAndDeploy doesn't judge the body again.
	allowed bool
}

// droppedFileWarning is recorded when a deploy from a definition (or from a
// version that had no file) replaces an app that kept its Compose file: the
// file no longer matches the app, so it is not kept. It has no field, since
// no request field is at fault.
const droppedFileWarning = "This app's Compose file was dropped: it was deployed from a definition, not a file."

// Condition says what must still be true of the stored app for a deploy to
// save it. The zero value is no condition: save whatever is there, as Deploy
// does. Setting both fields is a programming error, refused before anything
// else happens.
type Condition struct {
	// IfRevision saves only if the stored app still has this revision (the
	// one the caller read), so an edit made from a stale copy is refused.
	IfRevision string
	// IfNew saves only if no app has this ID yet, so a create never replaces.
	IfNew bool
}

// ErrAppChanged is the refusal of a deploy whose Condition.IfRevision no
// longer matches: the stored app changed since the caller read it. Nothing
// was saved or deployed. The error's text names the revision the app has now.
var ErrAppChanged = errors.New("the app changed since it was read")

// DeployIf is Deploy with a condition on the stored app: IfRevision gives
// ErrAppChanged when it differs (or store.ErrNotFound when there is no such
// app), IfNew gives ErrAppExists when the ID is taken. Validation, the secret
// checks and the backup checks come first, so their errors win, and nothing
// is saved or deployed on any refusal.
func (s *Service) DeployIf(ctx context.Context, a app.App, cond Condition, trigger app.Trigger) (store.DeploymentRecord, error) {
	return recordOnly(s.DeployIfResult(ctx, a, cond, trigger))
}

// DeployIfResult is DeployIf answering a DeployResult: with the password of
// each domain the deploy turned Team only, the one time it is shown. The API's
// deployApp and the console's forms that can turn the option on use it.
func (s *Service) DeployIfResult(ctx context.Context, a app.App, cond Condition, trigger app.Trigger) (DeployResult, error) {
	return s.saveAndDeploy(ctx, a, cond, trigger, made{}, nil)
}

// pinned is a redeploy of a past deployment: its digests are used as they
// are, without resolving the tags again, and the new record names it.
type pinned struct {
	digests map[string]string
	source  string // the past deployment's ID
	refresh bool   // a Refresh secrets (feature 037): the record says so
}

// saveAndDeploy is Deploy with a condition on the stored app, m saying what
// the app was made from (the Compose file to keep and the warnings to record
// with the deployment), and pin set for a redeploy of a past one.
func (s *Service) saveAndDeploy(ctx context.Context, a app.App, cond Condition, trigger app.Trigger, m made, pin *pinned) (DeployResult, error) {
	if cond.IfNew && cond.IfRevision != "" {
		return DeployResult{}, errors.New("deploy: a condition can't be both IfNew and IfRevision")
	}
	// What the person may deploy depends on what the deploy changes (feature 053): a redeploy of
	// a past version or a promotion (pin) is judged by its own method.
	if pin == nil && !m.allowed {
		if err := s.allowSave(ctx, a, m); err != nil {
			return DeployResult{}, err
		}
	}
	// A stopped app takes no deploy of any kind (feature 020.5): a plain deploy,
	// an edit, a redeploy of a version, a promotion into it. Nothing is saved
	// or recorded.
	if err := s.refuseIfStopped(ctx, a.ID); err != nil {
		return DeployResult{}, err
	}
	a = a.WithLowercaseHosts() // a host typed with capitals is the same name, not an error
	// A static site on one of Caravana's own images runs the current one (feature 065): whatever
	// brought the old one here, an upload, an edit, a rollback or a promotion. A rollback's or a
	// promotion's pinned digest follows.
	a, siteWarnings := s.followSiteImage(a)
	m.warnings = append(m.warnings, siteWarnings...)
	if pin != nil {
		if digests := s.followSiteDigests(a, pin.digests); len(digests) > 0 && !maps.Equal(digests, pin.digests) {
			moved := *pin
			moved.digests = digests
			pin = &moved
		}
	}
	if err := s.deployer.Validate(a); err != nil {
		return DeployResult{}, err
	}
	a = withBuildDefaults(a) // what is stored says what runs (feature 050)
	// The domains of a preview of a project with a preview password are Team only (spec 049 D6):
	// the app that is stored and deployed says so, and the deploy warns once.
	a, previewWarnings := s.applyPreviewTeamOnly(ctx, a)
	m.warnings = append(m.warnings, previewWarnings...)
	if err := s.checkConsoleDomain(a); err != nil {
		return DeployResult{}, err
	}
	// A host is one app's (feature 023): a deploy may not add another app's.
	if err := s.checkDomainsTaken(ctx, a); err != nil {
		return DeployResult{}, err
	}
	// A fixed port is one app's (spec 041): a deploy may not publish another app's.
	if err := s.checkPortsTaken(ctx, a); err != nil {
		return DeployResult{}, err
	}
	// A new app is placed by its ID (feature 019), so its project and
	// environment must exist; an app that exists is not checked.
	if err := s.checkPlace(ctx, a.ID); err != nil {
		return DeployResult{}, err
	}
	if err := s.checkSecrets(ctx, a); err != nil {
		return DeployResult{}, err
	}
	if err := s.checkBackups(ctx, a); err != nil {
		return DeployResult{}, err
	}
	// A definition that names a static site's archive the app doesn't serve now (feature 064) names one that
	// must be in the bucket. An upload (m.upload) brings its own; a rollback or a promotion (pin) checks or
	// copies its own.
	if pin == nil && m.upload == nil {
		if err := s.checkNamedSiteArchives(ctx, a); err != nil {
			return DeployResult{}, err
		}
	}
	// A built service needs its Git access, its SSH host's key and a registry entry to push to
	// (feature 050), checked before anything is saved. A redeploy of a past version or a
	// promotion (pin) deploys a digest and builds nothing.
	if pin == nil {
		if err := s.checkBuild(ctx, a); err != nil {
			return DeployResult{}, err
		}
	}
	// A host under a zone with a DNS provider gets its record (feature 048): a
	// hand-made record pointing elsewhere, or a provider that can't be asked,
	// refuses the deploy here, before anything is saved. Last of the checks,
	// since it is the only one that leaves the process.
	plan, err := s.checkDNSRecords(ctx, a)
	if err != nil {
		return DeployResult{}, err
	}
	m.dns = plan
	m.warnings = append(m.warnings, PlainBackupPasswords(a)...)
	m.warnings = append(m.warnings, OpenSearchRepositoryWarnings(a)...)
	var oldApp *app.App // the stored app this deploy replaces, nil for a new one
	m.diff = true
	if old, err := s.store.GetApp(ctx, a.ID); err == nil {
		m.warnings = append(m.warnings, unmountedVolumes(old.App, a, s.droppedVolumeServers(ctx, old.App, a))...)
		m.warnings = append(m.warnings, RemovedSecrets(old.App, a)...)
		oldApp = &old.App
		if old.Compose != nil && m.file == nil {
			// A deploy that changes only images keeps the file, with the new images written
			// into it, when the file still says the same app; any other definition deploy
			// drops it.
			kept := false
			if pin == nil {
				req, warnings, err := keptFileForImages(old, a)
				if err == nil {
					m.file = &req
					m.warnings = append(m.warnings, warnings...)
					kept = true
				} else if !errors.Is(err, errNotImagesOnly) {
					s.log.Info("deploy: the Compose file is dropped, since the new images can't be written into it", "app", a.ID, "reason", err.Error())
				}
			}
			if !kept {
				m.warnings = append(m.warnings, app.Warning{Message: droppedFileWarning})
			}
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return DeployResult{}, err
	}
	if m.upload != nil {
		if err := m.upload(ctx); err != nil {
			return DeployResult{}, err
		}
	}
	if err := s.saveApp(ctx, a, cond, m.file); err != nil {
		return DeployResult{}, err
	}
	m.before = oldApp
	if oldApp == nil && m.action == "" {
		m.action = audit.ActionCreated
	}
	s.appChanged(a.ID)
	if oldApp != nil {
		// An app that stops building no longer needs its build cache (feature 050).
		m.warnings = append(m.warnings, s.dropBuildCache(ctx, *oldApp, a)...)
	}
	return s.deployWarned(ctx, a, trigger, m, pin)
}

// saveApp stores a, and file as the Compose file it is kept with (nil for
// none), as the condition allows. Only names are stored: the secret values go
// to the secret store, in deploy. In each conditional case the store decides,
// in one step with the write, so of two saves at once exactly one wins.
func (s *Service) saveApp(ctx context.Context, a app.App, cond Condition, file *compose.Request) error {
	stored := a.WithoutSecretValues()
	switch {
	case cond.IfNew:
		if _, err := s.store.InsertApp(ctx, stored, file); errors.Is(err, store.ErrAlreadyExists) {
			return fmt.Errorf("app %q: %w", a.ID, ErrAppExists)
		} else if err != nil {
			return err
		}
	case cond.IfRevision != "":
		if _, err := s.store.SaveAppIf(ctx, stored, file, cond.IfRevision); errors.Is(err, store.ErrRevisionMismatch) {
			// Name the revision it has now, so the caller can start over from it.
			if cur, getErr := s.store.GetApp(ctx, a.ID); getErr == nil {
				return fmt.Errorf("app %q is now at revision %s: %w", a.ID, cur.Revision, ErrAppChanged)
			}
			return fmt.Errorf("app %q: %w", a.ID, ErrAppChanged)
		} else if err != nil {
			return err
		}
	default:
		if _, err := s.store.SaveApp(ctx, stored, file); err != nil {
			return err
		}
	}
	return nil
}

// droppedVolumes names the volumes the stored app has and the new one no
// longer mounts, in the order the old definition lists them.
func droppedVolumes(old, next app.App) []string {
	mounted := map[string]bool{}
	for _, svc := range next.Services {
		for _, v := range svc.Volumes {
			mounted[v.Name] = true
		}
	}
	var out []string
	for _, svc := range old.Services {
		for _, v := range svc.Volumes {
			if !mounted[v.Name] && !slices.Contains(out, v.Name) {
				out = append(out, v.Name)
			}
		}
	}
	return out
}

// droppedVolumeServers says on which server each dropped volume's data stays (volume name to server
// name), read from Nomad. Nothing is read when no volume was dropped, and a volume Nomad or the cluster
// can't place is left out: its warning says "its server". It never fails a deploy.
func (s *Service) droppedVolumeServers(ctx context.Context, old, next app.App) map[string]string {
	dropped := droppedVolumes(old, next)
	if len(dropped) == 0 {
		return nil
	}
	have, err := s.deployer.HostVolumes(ctx, old.ID)
	if err != nil {
		s.log.Warn("deploy: read the dropped volumes' servers", "app", old.ID, "error", err)
		return nil
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, name := range dropped {
		if node, ok := dir.byID(have[name].NodeID); ok && have[name].NodeID != "" {
			out[name] = node.Name
		}
	}
	return out
}

// unmountedVolumes warns about each volume the stored app has and the new
// one no longer mounts: its data stays, out of reach, on its server until
// the owner deletes it (Operator > Servers) or a service mounts it again.
// servers says where each one's data is (see droppedVolumeServers).
func unmountedVolumes(old, next app.App, servers map[string]string) []app.Warning {
	var out []app.Warning
	for _, name := range droppedVolumes(old, next) {
		where := "its server"
		if server := servers[name]; server != "" {
			where = "server " + server
		}
		out = append(out, app.Warning{Message: fmt.Sprintf(
			"volume %q is no longer mounted: its data stays on %s until you delete it under Operator › Servers", name, where)})
	}
	return out
}

// PlainBackupPasswords warns about each service backed up with a dump engine
// (postgres, mysql, mongodb) whose password is a plain environment variable
// (feature 010, QA #36; app.BackupPasswordNames lists the names per engine): the
// backup works, but a plain value is part of the app's definition, so it shows
// in the API's answers, the Nomad job and an export. A secret of the same name
// keeps it out of all three.
func PlainBackupPasswords(a app.App) []app.Warning {
	var out []app.Warning
	for i, svc := range a.Services {
		if svc.Backup == nil {
			continue
		}
		names := app.BackupPasswordNames(svc.Backup.Engine)
		for j, e := range svc.Env {
			if slices.Contains(names, e.Name) {
				out = append(out, app.Warning{
					Field: fmt.Sprintf("services[%d].env[%d]", i, j),
					Message: fmt.Sprintf("service %q is backed up with %s from its environment, "+
						"so the password shows in the app's definition, its Nomad job and exports; make it a secret instead", svc.Name, e.Name),
				})
			}
		}
	}
	return out
}

// OpenSearchRepositoryWarnings warns about each service backed up with the
// opensearch engine whose cluster isn't told to accept the repository folder
// (feature 061, D2): the service has no environment variable named path.repo
// and no file whose content mentions it. A snapshot into a folder outside
// path.repo is refused by OpenSearch itself, so the first run would fail with
// its sentence; the warning says so at deploy time. It can't read a secret
// file or an image's own settings, so it is a warning and never a refusal.
func OpenSearchRepositoryWarnings(a app.App) []app.Warning {
	var out []app.Warning
	for i, svc := range a.Services {
		if svc.Backup == nil || svc.Backup.Engine != app.BackupOpenSearch {
			continue
		}
		named := slices.ContainsFunc(svc.Env, func(e app.EnvVar) bool { return e.Name == "path.repo" }) ||
			slices.ContainsFunc(svc.Files, func(f app.File) bool { return strings.Contains(f.Content, "path.repo") })
		if !named {
			out = append(out, app.Warning{
				Field: fmt.Sprintf("services[%d].backup.repository", i),
				Message: fmt.Sprintf("service %q takes snapshots into %s, but sets no path.repo (an environment variable or a line of a file such as opensearch.yml) "+
					"that includes it; the cluster refuses a snapshot folder outside path.repo, so the backup will fail until it does", svc.Name, svc.Backup.Repository),
			})
		}
	}
	return out
}

// RemovedSecrets warns about each secret the stored app has and the new one
// doesn't: a deploy replaces the secrets whole, so its value is deleted.
func RemovedSecrets(old, next app.App) []app.Warning {
	kept := map[string]bool{}
	for _, svc := range next.Services {
		for _, sec := range svc.Secrets {
			kept[svc.Name+"/"+sec.Name] = true
		}
	}
	var out []app.Warning
	for _, svc := range old.Services {
		for _, sec := range svc.Secrets {
			if !kept[svc.Name+"/"+sec.Name] {
				out = append(out, app.Warning{Message: fmt.Sprintf(
					"service %q no longer has secret %q; its value is deleted", svc.Name, sec.Name)})
			}
		}
	}
	return out
}

// SecurityWarnings says, for each service of a hardened app that asks for more than the default, what it asks
// for (feature 067, plan D7). The words are Security.Exceptions', the ones Configure shows. An app with hardening
// off already runs with Docker's defaults, so it has none.
func SecurityWarnings(a app.App, hardened bool) []app.Warning {
	var out []app.Warning
	for i, svc := range a.Services {
		if ex := svc.Security.Exceptions(hardened); len(ex) > 0 {
			out = append(out, app.Warning{Field: fmt.Sprintf("services[%d].security", i),
				Message: fmt.Sprintf("service %q asks for more than the default: %s", svc.Name, strings.Join(ex, ", "))})
		}
	}
	return out
}

// Redeploy deploys the stored app again, exactly as Deploy would. An unknown
// app is store.ErrNotFound, and one with no services yet is ErrAppNotDefined,
// before anything is validated or recorded. Feature 004's webhook calls it.
func (s *Service) Redeploy(ctx context.Context, appID string, trigger app.Trigger) (store.DeploymentRecord, error) {
	return s.redeployIf(ctx, appID, trigger, Condition{})
}

// redeployIf is Redeploy with a condition on the stored app, for a caller that judged the app at a revision and
// must not act on a newer one (the pass that moves static sites, siteimage.go). With IfRevision set, an app that
// is no longer at that revision is ErrAppChanged before anything is validated, saved or deployed, also when the
// redeploy would save nothing: the owner's newer deploy is then not superseded. The save, when there is one, is
// conditional too, so a change made after the read can't be overwritten.
func (s *Service) redeployIf(ctx context.Context, appID string, trigger app.Trigger, cond Condition) (store.DeploymentRecord, error) {
	if err := s.Allow(ctx, NeedApp(LevelDeploy), Target{AppID: appID}); err != nil {
		return store.DeploymentRecord{}, err
	}
	rec, err := s.store.GetApp(ctx, appID)
	if err != nil {
		return store.DeploymentRecord{}, err
	}
	if cond.IfRevision != "" && rec.Revision != cond.IfRevision {
		return store.DeploymentRecord{}, fmt.Errorf("app %q is now at revision %s: %w", appID, rec.Revision, ErrAppChanged)
	}
	if !rec.App.Defined() {
		return store.DeploymentRecord{}, fmt.Errorf("app %q: %w", appID, ErrAppNotDefined)
	}
	if rec.StoppedAt != nil {
		return store.DeploymentRecord{}, fmt.Errorf("app %q: %w", appID, ErrAppStopped)
	}
	// The settings may have changed since the app was saved.
	if err := s.deployer.Validate(rec.App); err != nil {
		return store.DeploymentRecord{}, err
	}
	// The source of a built service needs its Git access and its registry entry still
	// (feature 050): refused before a deployment is recorded.
	if err := s.checkBuild(ctx, rec.App); err != nil {
		return store.DeploymentRecord{}, err
	}
	// An app saved before the console's address was refused as a domain is
	// refused here too, on its next redeploy (and so on its webhook's).
	if err := s.checkConsoleDomain(rec.App); err != nil {
		return store.DeploymentRecord{}, err
	}
	// A preview whose project got its password since the app was saved is Team only from this
	// deploy on (spec 049 D6); the stored app says so too.
	a, warnings := s.applyPreviewTeamOnly(ctx, rec.App)
	// A static site on one of Caravana's own images moves to the current one (feature 065, plan D4); the
	// stored app says so too.
	a, siteWarnings := s.followSiteImage(a)
	warnings = append(warnings, siteWarnings...)
	if len(warnings) > 0 {
		if err := s.saveApp(ctx, a, cond, rec.Compose); err != nil {
			return store.DeploymentRecord{}, err
		}
		s.appChanged(a.ID)
	}
	// The app isn't saved again otherwise, so its kept file stays; the deployment records
	// it too, so the history keeps the file this deploy came from.
	return recordOnly(s.deployWarned(ctx, a, trigger, made{file: rec.Compose, warnings: warnings, action: audit.ActionRedeployed}, nil))
}

// deploy runs one deploy of a, which was not made from a Compose file, with
// m's warnings. Only CreateApp uses it: a new app has no file yet.
func (s *Service) deploy(ctx context.Context, a app.App, trigger app.Trigger, m made) (store.DeploymentRecord, error) {
	return recordOnly(s.deployWarned(ctx, a, trigger, m, nil))
}

// deployWarned is deploy with m, what a was made from: its warnings (a
// Compose file's changed meanings) come first in the record, and its Compose
// file is the one the deployment records. pin is set for a redeploy of a past
// deployment.
//
// It makes the deployment's record and then deploys it (deployRecorded). A
// deployment of an app with a built service and no pinned version has to build
// first (feature 050): the record is made with its queued build, the call
// answers at once, and the build and the rest of the deploy run in the
// background (startBuild).
func (s *Service) deployWarned(ctx context.Context, a app.App, trigger app.Trigger, m made, pin *pinned) (DeployResult, error) {
	// The app's setting at this deploy is what the deployment ran with (feature 067): the translator reads it from
	// the deployment, so the export of a past deployment says what that deployment ran.
	hardened, err := s.store.AppHardened(ctx, a.ID)
	if err != nil {
		return DeployResult{}, err
	}
	dep := app.Deployment{ID: newDeploymentID(), Trigger: trigger, Digests: map[string]string{}, Origin: originFrom(ctx), TokenName: tokenNameFrom(ctx), Actor: callerEmail(ctx), Hardened: hardened}
	source := ""
	if pin != nil {
		source = pin.source
		dep.Refresh = pin.refresh
	}
	builtAt, builds := -1, false
	if pin == nil {
		builtAt, builds = a.BuiltService()
		if builds {
			if _, given := m.prepinned[a.Services[builtAt].Name]; given {
				builds = false // an update deploys the digest the built service runs: nothing to build
			}
		}
	}
	var rec store.DeploymentRecord
	var buildID string
	if builds {
		b := s.newBuildRecord(a, builtAt)
		buildID = b.ID
		rec, err = s.store.CreateDeploymentWithBuild(ctx, a.ID, dep, &a, m.file, source, b)
	} else {
		rec, err = s.store.CreateDeployment(ctx, a.ID, dep, &a, m.file, source)
	}
	if err != nil {
		// The app may have been stored by this very deploy: say so, with no record to link.
		if m.diff {
			s.noteDeploy(ctx, a, m, "")
		}
		return DeployResult{}, err
	}
	if m.imageUpdate != nil {
		if err := s.store.SetDeploymentImageUpdate(ctx, dep.ID, m.imageUpdate); err != nil {
			s.log.Error("record the image update of a deployment", "deployment", dep.ID, "error", err)
		} else {
			rec.ImageUpdate = m.imageUpdate
		}
	}
	s.noteDeploy(ctx, a, m, dep.ID)
	s.deploymentChanged(a.ID)
	state := s.markLatest(a.ID, dep.ID)
	if builds {
		s.startBuild(state, a, builtAt, rec, m, buildID)
		return DeployResult{DeploymentRecord: rec}, nil
	}
	return s.deployRecorded(ctx, state, rec, a, m, pin, nil)
}

// deployRecorded deploys the recorded deployment rec of a: from the app's lock to the
// watcher. built is the image a build pushed (nil for an app that didn't build). state is
// the app's state as markLatest returned it, so a delete that comes meanwhile is seen.
func (s *Service) deployRecorded(ctx context.Context, state *appState, rec store.DeploymentRecord, a app.App, m made, pin *pinned, built *builtImage) (res DeployResult, err error) {
	dep := rec.Deployment

	// From here on the deploy finishes even if the client goes away, on a budget
	// of its own (ownTime).
	req, budget := ctx, s.budgetAfter(ctx)
	ctx = ownTime(ctx)

	// sync.Mutex isn't first-come, first-served: a newer deploy may get the
	// lock before an older one. The latest check below is what keeps an
	// older deploy from ever registering after a newer one.
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.deleted {
		// DeleteApp ran while this deploy waited, and erased its record with the app.
		return DeployResult{}, fmt.Errorf("app %q was deleted: %w", a.ID, store.ErrNotFound)
	}
	// A stop that took the lock while this deploy waited for it: the check at
	// the door passed before the app was stopped. The record exists, so it ends
	// failed, saying why.
	if err := s.refuseIfStopped(ctx, a.ID); err != nil {
		return asResult(s.fail(rec, err))
	}
	// The budget starts once the lock is held, so waiting behind another
	// deploy of the same app doesn't eat into it (research R11).
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	// A deploy that waited out a Nomad that doesn't answer leaves the request no Nomad
	// time: what it answers next, with any password this deploy made, must not wait again.
	// (A deferred function runs as this one returns, before cancel above, and reads the
	// named result err.)
	defer func() { spendIfStalled(req, ctx, err) }()

	var (
		digests  map[string]string
		warnings []app.Warning
	)
	if pin != nil {
		digests = pin.digests
	} else if digests, warnings, err = s.deployer.ResolveWith(ctx, a, mergePrepinned(m.prepinned, built.prepinned())); err != nil {
		s.keepNewSecrets(ctx, a, dep.ID)
		return asResult(s.fail(rec, err))
	}
	if latest := s.latestOf(a.ID); latest != dep.ID {
		msg := fmt.Sprintf("replaced by deployment %s before it was registered", latest)
		if upd, err := s.write(dep.ID, store.DeploymentUpdate{Status: store.StatusSuperseded, Error: msg}); err == nil {
			rec = upd
			s.notifyDeploy(rec)
			s.siteDeploymentEnded(rec)
		} else {
			s.log.Error("record superseded deployment", "deployment", dep.ID, "error", err)
		}
		return DeployResult{DeploymentRecord: rec}, nil
	}

	// The image scanner's gate (feature 044): an image with a fixable critical
	// vulnerability fails the deploy before anything is replaced, and one that
	// couldn't be checked is a warning.
	gateWarnings, err := s.gateImages(ctx, a, digests)
	if err != nil {
		s.keepNewSecrets(ctx, a, dep.ID)
		return asResult(s.fail(rec, err))
	}
	warnings = append(warnings, gateWarnings...)

	// The secrets go live before Nomad gets the job, and only for the newest
	// deploy (the check above): the new copies read them when they start.
	// Running copies keep the env they started with.
	// A reference is read from its provider first: a provider that is down or
	// refuses fails this deploy before anything is replaced, so the values the
	// running copies have, and a restarted copy would start with, stay.
	resolved, err := s.resolveReferences(ctx, a)
	if err != nil {
		return asResult(s.fail(rec, err))
	}
	sets, changedSecrets, err := s.buildSecrets(ctx, a, resolved)
	if err != nil {
		return asResult(s.fail(rec, err))
	}
	if err := s.secrets.Replace(ctx, a.ID, dep.ID, sets); err != nil {
		s.restoreSecrets(ctx, a.ID, dep.ID) // Replace may have written some of them
		return asResult(s.fail(rec, err))
	}

	// The registries Caravana has credentials for: a service whose image is on
	// one pulls with them. Read from the store, as the export does.
	private, err := s.privateRegistries(ctx)
	if err != nil {
		s.restoreSecrets(ctx, a.ID, dep.ID)
		return asResult(s.fail(rec, err))
	}

	// Team-only domains (feature 023): each gets its password, if it has
	// none yet, and Traefik its middleware, before a router names it.
	shown, err := s.ensureTeamPasswords(ctx, a)
	if err != nil {
		s.restoreSecrets(ctx, a.ID, dep.ID)
		return asResult(s.fail(rec, err))
	}
	// The records that point the app's hosts here (feature 048), made before
	// the job so the hosts resolve as soon as the copies are up. What was made
	// before a failure stays owned (its rows are written at once).
	if err := s.ensureDNSRecords(ctx, a, m.dns); err != nil {
		s.restoreSecrets(ctx, a.ID, dep.ID)
		s.forgetTeamPasswords(ctx, shown)
		return asResult(s.fail(rec, err))
	}

	// The variable a static site's task reads its destination's key from (feature 064), before the job names it.
	if err := s.writeSiteVariables(ctx, a, s.destinationNamed); err != nil {
		s.restoreSecrets(ctx, a.ID, dep.ID)
		s.forgetTeamPasswords(ctx, shown)
		return asResult(s.fail(rec, err))
	}

	dep.Digests = digests
	run := registering{rec: rec, a: a, digests: digests, sets: sets, shown: shown,
		warnings: append(slices.Clone(m.warnings), warnings...)}
	reg, err := s.deployer.Register(ctx, a, dep, s.owns(a.ID), private, changedSecrets)
	if err != nil {
		// Nomad may have taken the job and answered after the deadline: look before
		// putting anything back (task tsc2).
		if sent, ok := deploy.RegisterUnanswered(err); ok {
			return s.registerUnanswered(ctx, state, run, sent, err)
		}
		s.restoreSecrets(ctx, a.ID, dep.ID)
		s.forgetTeamPasswords(ctx, shown)
		return asResult(s.fail(rec, err))
	}
	// Nomad has accepted the job: from now on nothing is returned as an
	// error. A failed write is logged, and the watcher brings the record up
	// to date (research R6).
	late := s.afterRegister(ctx, run, reg.Counts)
	running := store.DeploymentUpdate{Status: store.StatusRunning, JobVersion: reg.JobVersion, Digests: digests,
		Warnings: run.recordWarnings(reg.Warnings, late), Markers: reg.Markers}
	rec = s.markRunning(rec, running)
	s.startWatcher(a.ID, dep.ID, reg.JobVersion, running)
	return s.started(rec, shown), nil
}

// registering is what a deploy holds from the register call on, whether Nomad answered it or not:
// the steps after the register, and the record it writes, are made from it.
type registering struct {
	rec     store.DeploymentRecord
	a       app.App
	digests map[string]string
	sets    secrets.Sets
	// warnings are the ones known without Nomad: what the app was made from, the image
	// resolution and the scanner's gate.
	warnings []app.Warning
	// shown holds the Team-only passwords this deploy made, shown once.
	shown map[string]string
}

// recordWarnings is the warnings a deployment records: warnings, then Nomad's register warnings (sent),
// the backup jobs' and labels' (late), and the security ones. Never nil, so the record stores a list.
func (r registering) recordWarnings(sent, late []app.Warning) []app.Warning {
	w := slices.Concat(r.warnings, sent, late, SecurityWarnings(r.a, r.rec.Deployment.Hardened))
	if w == nil {
		w = []app.Warning{}
	}
	return w
}

// afterRegister does what follows Nomad having the job and talks to Nomad or DNS: the counts the scaled
// services were registered with (feature 043; a failed write is logged, the autoscaler reads the counts
// from Nomad on its next pass), the hosts that are no longer Team only or no longer this app's, which
// lose their password now that Nomad has the job without their middleware, the DNS records of hosts the
// app no longer has (a failure is logged and the row kept for the pass), and the backup jobs, which
// follow the app's definition with the image and secrets of this deploy. The app runs either way: it
// returns the warnings the last two give (backup jobs, restore labels).
func (s *Service) afterRegister(ctx context.Context, r registering, counts map[string]int) []app.Warning {
	s.storeCounts(r.a.ID, counts)
	if err := s.pruneTeamPasswords(ctx, &r.a); err != nil {
		s.log.Warn("delete the passwords of domains no longer Team only; the next deploy tries again", "app", r.a.ID, "error", err)
	}
	s.pruneDNSRecords(ctx, r.a)
	late := s.syncBackups(ctx, r.a, r.digests, r.sets)
	return append(late, s.restoreLabelWarnings(ctx, r.a)...)
}

// markRunning writes the update that marks rec running, and returns the record as it is then. One try
// only: the watcher retries this write, and the client shouldn't wait on a struggling store.
func (s *Service) markRunning(rec store.DeploymentRecord, running store.DeploymentUpdate) store.DeploymentRecord {
	writeCtx, cancelWrite := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelWrite()
	upd, err := s.store.UpdateDeployment(writeCtx, rec.Deployment.ID, running)
	if err != nil {
		s.log.Error("record running deployment; the watcher will retry", "deployment", rec.Deployment.ID, "error", err)
		rec.Status, rec.JobVersion, rec.Deployment.Digests, rec.Warnings, rec.Markers = store.StatusRunning, running.JobVersion, running.Digests, running.Warnings, running.Markers
		return rec
	}
	s.deploymentChanged(rec.AppID)
	return upd
}

// started is the answer of a deploy whose job Nomad has, or may have (rec running or pending).
func (s *Service) started(rec store.DeploymentRecord, shown map[string]string) DeployResult {
	if len(shown) > 0 {
		s.domainsChanged(rec.AppID)
	}
	return DeployResult{DeploymentRecord: rec, TeamPasswords: shown}
}

// mergePrepinned is the images given to ResolveWith: what an update of images pinned and what a
// build pushed. The build's wins, though the two never name the same service.
func mergePrepinned(given, built map[string]string) map[string]string {
	if len(given) == 0 {
		return built
	}
	if len(built) == 0 {
		return given
	}
	out := maps.Clone(given)
	maps.Copy(out, built)
	return out
}

// fail records a deploy that failed before Nomad accepted the job and
// returns the error for the client.
func (s *Service) fail(rec store.DeploymentRecord, cause error) (store.DeploymentRecord, error) {
	id := rec.Deployment.ID
	if upd, err := s.write(id, store.DeploymentUpdate{Status: store.StatusFailed, Error: cause.Error()}); err == nil {
		rec = upd
		s.notifyDeploy(rec)
		s.siteDeploymentEnded(rec)
		s.imageUpdateEnded(rec)
	} else {
		s.log.Error("record failed deployment", "deployment", id, "error", err)
	}
	return rec, &DeployError{AppID: rec.AppID, DeploymentID: id, Err: cause}
}

// startWatcher follows the rollout in the background and records how it
// ends. running is the update that marks the record running; the watcher
// writes it again first, in case the deploy's own write failed.
func (s *Service) startWatcher(appID, deploymentID string, version *uint64, running store.DeploymentUpdate) {
	ctx := s.watchContext(appID)
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		s.follow(ctx, appID, deploymentID, version, running)
	}()
}

// follow makes sure the record is running with its job version, waits for
// the rollout to end and records the outcome. If ctx ends first (shutdown),
// the record stays running and the next start resumes it.
func (s *Service) follow(ctx context.Context, appID, deploymentID string, version *uint64, running store.DeploymentUpdate) {
	s.mu.Lock()
	state := s.stateLocked(appID)
	state.following++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		state.following--
		s.mu.Unlock()
	}()
	if version == nil {
		v, found := s.findVersion(ctx, appID, deploymentID)
		if !found && ctx.Err() == nil {
			var markers map[string]string
			if v, markers, found = s.unchangedVersion(ctx, appID, deploymentID); found {
				running.Markers = markers
			}
		}
		if !found {
			if ctx.Err() == nil {
				s.finish(appID, deploymentID, store.StatusFailed, noVersionMessage)
			}
			return
		}
		version = &v
	}
	running.JobVersion = version
	if _, err := s.update(ctx, deploymentID, running); err != nil {
		if !errors.Is(err, store.ErrInvalidTransition) {
			s.log.Error("record running deployment", "deployment", deploymentID, "error", err)
			return
		}
		// Already final (a restart raced us): nothing left to follow.
		return
	}

	out, refused, err := s.awaitRollout(ctx, appID, *version)
	if err != nil {
		return // shutdown
	}
	status := map[deploy.Result]store.Status{
		deploy.OutcomeHealthy:    store.StatusHealthy,
		deploy.OutcomeFailed:     store.StatusFailed,
		deploy.OutcomeReverted:   store.StatusReverted,
		deploy.OutcomeSuperseded: store.StatusSuperseded,
	}[out.Result]
	msg := out.Message
	switch status {
	case store.StatusHealthy:
		msg = "" // error holds why it didn't work; a healthy rollout has none
	case store.StatusFailed, store.StatusReverted:
		msg = s.withRefusedHints(ctx, deploymentID, msg, refused)
	}
	s.finish(appID, deploymentID, status, msg)
}

// defaultRolloutResync is the longest a rollout goes without being read: the
// safety net under Nomad's events, which say at once when it moved.
const defaultRolloutResync = 30 * time.Second

// awaitRollout reads the rollout of version until it has ended, and returns how.
// It reads again when Nomad's event stream says the app's rollout moved
// (wakes), after rolloutResync at the latest, and never twice within
// rolloutMinGap, so a stream that fires at once can't make it a busy loop. A
// failed read is retried with backoff for as long as it takes: a lost
// connection never ends a rollout. It returns an error only when ctx ends.
//
// While the rollout goes it also reads the copies' health checks (refusedWatch), and
// returns the services whose checks last said the connection was refused.
func (s *Service) awaitRollout(ctx context.Context, appID string, version uint64) (deploy.Outcome, map[string]bool, error) {
	backoff := s.retryGap
	var watch refusedWatch
	for {
		start := time.Now()
		// The wake is taken before the read, so a change that lands while Nomad
		// answers is not missed.
		woken := s.wakes.channel(rolloutKey(appID))
		out, done, err := s.deployer.RolloutOutcome(ctx, appID, version)
		switch {
		case ctx.Err() != nil:
			return deploy.Outcome{}, nil, ctx.Err()
		case err != nil:
			s.log.Warn("read the rollout; retrying", "app", appID, "job_version", version, "error", err)
			sleepCtx(ctx, backoff)
			if ctx.Err() != nil {
				return deploy.Outcome{}, nil, ctx.Err()
			}
			backoff = min(2*backoff, 30*time.Second)
			continue
		case done:
			return out, watch.refused, nil
		}
		backoff = s.retryGap
		watch.observe(ctx, s, appID, version)

		timer := time.NewTimer(s.rolloutResync)
		select {
		case <-woken:
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		sleepCtx(ctx, s.rolloutMinGap-time.Since(start))
		if ctx.Err() != nil {
			return deploy.Outcome{}, nil, ctx.Err()
		}
	}
}

// noVersionMessage is a running deployment's error when Nomad accepted its job
// but Caravana can't tell which job version it made.
const noVersionMessage = "Nomad accepted the job, but Caravana couldn't tell which job version this deployment made"

// unchangedVersion is the version a running deployment follows when no job
// version carries its marker (task sg56): a deploy that changed no service made
// no version of its own, and Caravana stopped (or couldn't read Nomad's versions)
// before it recorded the live one. It is that live version, with its groups'
// markers, when the live job is Stable and every one of its markers names an
// earlier deployment of this app: then the job runs what was live before, and
// nothing this deployment could have changed is left to wait for. A marker of a
// deployment created after this one means a newer deploy registered since, so it
// doesn't count. found is false
// otherwise, and the caller records the deployment failed. Only a running
// deployment may take it: a pending one may never have reached Nomad.
func (s *Service) unchangedVersion(ctx context.Context, appID, deploymentID string) (version uint64, markers map[string]string, found bool) {
	live, ok, err := s.deployer.Live(ctx, appID)
	if err != nil || !ok || !live.Stable || len(live.Markers) == 0 {
		return 0, nil, false
	}
	self, err := s.store.GetDeployment(ctx, deploymentID)
	if err != nil {
		return 0, nil, false
	}
	markers = map[string]string{}
	for group, id := range live.Markers {
		if id == "" || id == deploymentID {
			return 0, nil, false
		}
		// Each marker must be an earlier deployment of this app: a newer one that
		// registered since would make the live version its own, not this one's.
		rec, err := s.store.GetDeployment(ctx, id)
		if err != nil || rec.AppID != appID || !rec.CreatedAt.Before(self.CreatedAt) {
			return 0, nil, false
		}
		if group != "" {
			markers[group] = id
		}
	}
	if len(markers) == 0 {
		// A job from before the markers moved: it doesn't say what each group ran.
		markers = nil
	}
	return live.Version, markers, true
}

// findVersion asks Nomad for the job version carrying deploymentID until it
// answers (it retries while Nomad is unreachable). found is false when Nomad
// answers that no version has it, or ctx ends.
func (s *Service) findVersion(ctx context.Context, appID, deploymentID string) (uint64, bool) {
	gap := s.retryGap
	for {
		v, found, err := s.deployer.FindVersion(ctx, appID, deploymentID)
		if err == nil {
			return v, found
		}
		s.log.Warn("look up job version; retrying", "deployment", deploymentID, "error", err)
		select {
		case <-time.After(gap):
			gap = min(2*gap, 30*time.Second)
		case <-ctx.Done():
			return 0, false
		}
	}
}

// finish records a final status, even during shutdown, then settles the
// deployment's secrets. Settling is safe to repeat, so it runs even when the
// record couldn't be written (the next start resumes the deployment and
// settles it again).
func (s *Service) finish(appID, deploymentID string, status store.Status, msg string) {
	if rec, err := s.write(deploymentID, store.DeploymentUpdate{Status: status, Error: msg}); errors.Is(err, store.ErrNotFound) {
		// The app was deleted while its rollout ended: nothing is left to
		// record, and its secrets went with it.
		s.log.Info("deployment gone before its outcome was recorded", "deployment", deploymentID, "status", status)
		return
	} else if err != nil {
		s.log.Error("record deployment outcome", "deployment", deploymentID, "status", status, "error", err)
	} else {
		// Only the write that ended the record tells the owner: a resumed
		// deployment that was already final fails the write and says nothing.
		s.notifyDeploy(rec)
		s.siteDeploymentEnded(rec)
		s.imageUpdateEnded(rec)
		// A new image is scanned once the deploy that brought it is healthy (feature 044).
		if status == store.StatusHealthy {
			s.scanAfterDeploy(rec)
		}
	}
	s.settleSecrets(appID, deploymentID, status)
}

// write records a deployment change whatever the request or shutdown is
// doing, with its own short deadline, so an outcome already known is never
// lost.
func (s *Service) write(id string, u store.DeploymentUpdate) (store.DeploymentRecord, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.update(ctx, id, u)
}

// owns reports whether deploymentID is a deployment of appID this Caravana
// recorded: the test for "is this Nomad job ours" (research R7).
func (s *Service) owns(appID string) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, deploymentID string) (bool, error) {
		rec, err := s.store.GetDeployment(ctx, deploymentID)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return rec.AppID == appID, nil
	}
}

// stateOf returns appID's state, creating it on first use.
func (s *Service) stateOf(appID string) *appState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateLocked(appID)
}

// stateLocked is stateOf for a caller that holds s.mu.
func (s *Service) stateLocked(appID string) *appState {
	st := s.apps[appID]
	if st == nil {
		st = &appState{}
		s.apps[appID] = st
	}
	return st
}

// markLatest records deploymentID as appID's newest deploy and returns the
// app's state.
func (s *Service) markLatest(appID, deploymentID string) *appState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stateLocked(appID)
	st.latest = deploymentID
	return st
}

// latestOf is the newest deployment requested for appID, or "" when the app
// has no state (it was deleted).
func (s *Service) latestOf(appID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.apps[appID]; st != nil {
		return st.latest
	}
	return ""
}

// watchContext is the context appID's rollout watchers run under. It lives
// as long as the process, or until DeleteApp stops the app's watchers.
func (s *Service) watchContext(appID string) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stateLocked(appID)
	if st.watch == nil {
		st.watch, st.stopWatchers = context.WithCancel(s.bg)
	}
	return st.watch
}

// newDeploymentID returns 26 random lowercase base32 characters.
func newDeploymentID() string {
	return strings.ToLower(rand.Text())
}
