// Package service is Caravana's business logic: deploying apps, following
// their rollouts and reading them back. The HTTP API calls it, and so will
// the webhook (feature 004) and the web UI (007): no feature exists only in
// one of them (constitution V).
package service

import (
	"context"
	crand "crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/dns"
	"github.com/cosmic-chimps/caravana/internal/hostos"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Service deploys apps and records what happens. It is safe for concurrent
// use.
type Service struct {
	store    *store.Store
	deployer *deploy.Deployer
	secrets  secrets.Provider
	log      *slog.Logger

	// auth holds the sign-in limit and the password hashing that accepting an invite uses (SetAuth);
	// peopleMu serializes the changes to people, so the last owner can't be lost to two at once
	// (people.go).
	auth     *Auth
	peopleMu sync.Mutex

	mu   sync.Mutex
	apps map[string]*appState // per app ID, see deploy.go
	bg   context.Context      // lives as long as the process; set by Start

	// watchers counts the goroutines following rollouts, so Wait can let
	// them finish on shutdown (like awaiting background Tasks in C#).
	watchers sync.WaitGroup
	// backupWatcher counts the goroutines that live as long as Start's context,
	// apart from the rollout watchers: the one recording backup runs, the volume
	// backup scheduler and the notifier (and the sender, see sender.go).
	backupWatcher sync.WaitGroup

	changes changeHub // live notices for open pages, see changes.go

	// Nomad's event stream (events.go) wakes the watchers; each also polls on its own,
	// slowly, as a safety net. wakes holds what they wait on.
	wakes         wakeHub
	eventsLost    atomic.Bool   // the stream failed and hasn't connected again
	resyncs       atomic.Int64  // how many times a connection of the stream has been handled; tests wait for the first
	rolloutResync time.Duration // the longest a rollout goes without reading Nomad
	rolloutMinGap time.Duration // the shortest time between two reads of a rollout

	budget     time.Duration // for one deploy's registry and Nomad work
	retryGap   time.Duration // between retries of a store write
	backupPoll time.Duration // the longest between two passes of the backup watcher (an event makes one sooner)

	// A delete waits up to deleteLockWait for the app's lock, runs its Nomad and secret store steps within
	// deleteBudget (plus its copies' stop time) and the steps that only log within deleteCleanup.
	deleteLockWait time.Duration
	// runLockWait is how long the owner's backup or restore waits for a deploy that has the app.
	runLockWait   time.Duration
	deleteBudget  time.Duration
	deleteCleanup time.Duration
	// beforeDeleteRead, when set (tests only), runs just before a delete's first read of the app.
	beforeDeleteRead func()
	// teamHash makes the hash of a Team-only domain's password: deploy.TeamPasswordHash. Tests set a cheap one,
	// so bcrypt's cost (seconds under -race on a loaded machine) never eats a deploy's short test budget.
	teamHash func(password string) (string, error)

	// registerLook is the one look a deploy takes at Nomad's job versions when its register ran out of time (deployunanswered.go).
	registerLook time.Duration
	// registerWindow is how long, from the moment its register ran out of time, a deploy is
	// still looked for before a "no such version" fails it, and registerRecheck how long the background waits
	// between two looks inside it (deployunanswered.go).
	registerWindow  time.Duration
	registerRecheck time.Duration

	// Volume runs and their scheduler (feature 016), see volumebackup.go and
	// schedule.go.
	clock       clock         // the time, for the scheduler and run IDs
	scheduleGap time.Duration // between two passes of the volume backup scheduler
	volume      volumeTiming

	// Notifications (feature 018), see notifications.go.
	// publicURL is the console's address for links (empty: no links). It is atomic because tests set it
	// after a deploy has started watchers that read it; read it through PublicURL.
	publicURL      atomic.Pointer[string]
	runningVersion string        // the running Caravana's version; empty (tests) records no version event
	resolveAfter   time.Duration // how long a problem must be gone before "resolved" is sent
	notifyClient   *http.Client  // what deliveries go through; tests may replace it
	pushoverAPI    string        // Pushover's server; empty is Pushover's own (tests point it at a fake)
	notifyGap      time.Duration // between two checks of the needs-you list, see notifier.go
	senderGap      time.Duration // between two looks for due deliveries, see sender.go
	queue          *deliveryQueue

	// App actions (feature 020.5), see actions.go.
	commandTimeout time.Duration // how long a command may run
	// commands counts the Run a command calls in flight, so Wait lets the stop of a command whose
	// request ended with Caravana finish before the process exits. commandMu makes the check
	// "no new call once Wait began" and the Add one step (beginCommand), so an Add never races
	// with Wait.
	commandMu      sync.Mutex
	commandsClosed bool
	commands       sync.WaitGroup
	restartWait    time.Duration // how long a restart waits for one copy to come back

	// Schedules (feature 022), see schedules.go, schedulerun.go,
	// scheduleclock.go and schedulewatch.go.
	scheduleScanGap       time.Duration // between two passes of the schedules' clock
	scheduleWatchGap      time.Duration // the longest between two passes of the run watcher (an event or a due time makes one sooner)
	scheduleStartDeadline time.Duration // how long a run's task may take to start
	scheduleLimit         atomic.Int64  // when positive, every run's stop-after in nanoseconds (the lab's shortcut); atomic since the lab changes it while runs go
	// runMu is held while a run is checked against the ones going and its
	// row is written, so two starts can't both take the last place. It also
	// guards starting, unpurged and stalled.
	runMu    sync.Mutex
	starting map[string]bool // runs startRun is registering; the watcher leaves them alone
	unpurged map[string]bool // run jobs whose purge or start failed; the watcher purges them, trying again until it works
	// stalled holds the run jobs whose register Nomad didn't answer in time, by the time it
	// stalled; the watcher purges them on every pass for stalledPurgeWindow (schedulerun.go).
	stalled map[string]time.Time
	// copyRuns holds the cancel function of each schedule run going in a running
	// copy (feature 040, schedulecopy.go), guarded by runMu: stopping the run,
	// the app or the schedule cancels its exec.
	copyRuns map[string]context.CancelFunc

	// Terminals (feature 020.6), see terminal.go.
	termMu        sync.Mutex
	terminalsOpen int           // sessions open now
	maxTerminals  int           // sessions that may be open at once
	terminalIdle  time.Duration // how long a session may go without input
	terminalLimit time.Duration // how long a session may stay open

	// Logs (feature 024), see logsread.go.
	logSem      chan struct{} // holds one token per environment read going; its size is logReadsAtOnce
	logDeadline time.Duration // how long one page read may take
	downloading atomic.Bool   // a download is going, see logsdownload.go
	logWatch    logWatcher    // the places Live pages watch, see live.go
	// Requests (feature 047), see requests.go and requestslive.go.
	requestWatch logWatcher // the places Live Requests pages watch

	// nomadReadLimit is the Nomad time one marked request may use (readlimit.go).
	nomadReadLimit time.Duration
	// keepTryingTiming is how the background puts right what an unanswered write may have left (keeptrying.go).
	keepTryingTiming keepTryingTiming

	// Domains (feature 023), see domains.go and domainwatch.go.
	domainMu        sync.Mutex     // guards edgeCfg, the two gaps, domainsWatching, acmeReadErr and lastNudge
	acmeReadErr     string         // the last failed read of Traefik's log for failed orders, logged once
	lastNudge       time.Time      // when orderNow last changed Traefik's configuration (zero: not since start)
	edgeCfg         domainSettings // the checks' resolver, dialer and settings
	hostAddrs       hostAddressCache
	domainIdleGap   time.Duration // between two checks of every domain
	domainWatchGap  time.Duration // between two checks while a domains page is watched
	domainsWatching int           // domains pages open now, see MarkDomainsWatched
	// teamMu is held while team_passwords and the variable nomad/jobs/traefik
	// change, so two writers never leave the variable behind the table (see
	// teamonly.go).
	teamMu sync.Mutex

	// Monitoring (feature 025), see sampler.go.
	metricsGap time.Duration // between two ticks of the sampler
	hostRoot   fs.FS         // the host's OS files the sampler reads (feature 027), see hostosstate.go
	sampler    samplerState
	// hostIO is each server's newest I/O counters and rates, from the agents' syncs (feature 055, hostio.go).
	hostIO hostIOState
	// serverSecurity is each server's newest security block, from the agents' syncs (feature 069,
	// serversecurity.go).
	serverSecurity serverSecurityState

	// aliasFailing is true while reading the versions that scale steps made
	// fails, so the failure is logged once (feature 043, see autoscale.go).
	aliasFailing atomic.Bool

	// Updates (feature 027 page 3), see updates.go.
	releaseURL         string        // what the release check asks; tests give a fake server
	releaseDownloadURL string        // where a release's install.sh is read from, for its pins
	releaseRawURL      string        // where its traefik.nomad.hcl is
	releaseGap         time.Duration // between two release checks
	releaseClient      *http.Client
	pro                ProRunner // reads package names; nil means there is no pro command
	apt                AptRunner // lists waiting updates on a host without Ubuntu's file; nil means it isn't asked
	updates            updatesState
	// Templates (feature 035), see templates.go.
	templatesURL string        // where the catalog check reads SHA256SUMS and catalog.json; tests give a fake server
	templatesGap time.Duration // between two catalog checks
	templateRand io.Reader     // where generated secrets come from; crypto/rand, a test gives a sentinel
	templates    templatesState
	updater      updaterState // update runs and the root updater's files (feature 030), see updaterun.go

	// secretSources builds a provider's Source (feature 037), see secretproviders.go.
	secretSources atomic.Pointer[SourceFactory]

	// DNS providers (feature 048), see dnszones.go and dnspass.go: dnsFactory builds a zone's provider
	// from its token, dnsGap is the time between two passes that remove records nobody needs.
	dnsFactory atomic.Pointer[dns.Factory]
	dnsGap     time.Duration

	// serverMu serializes the servers' calls that read the rows and then change them: a join, a sync,
	// a removal and the choice of Nomad servers (feature 031), see servers.go. Nomad is asked before it
	// is taken, never while it is held: a Nomad that stalls must not hold up every server's sync. (The
	// removal of a server that joins at that very moment is the one exception.)
	serverMu sync.Mutex
	// issuerInFlight holds the Nomad servers handed a new issuer and when, so they take it one at a
	// time (issuerFor). In memory: a restart forgets it. Guarded by serverMu.
	issuerInFlight map[string]time.Time

	// Placement and drain (feature 042), see serverlabels.go and servermove.go.
	labelMu  sync.Mutex    // held while a server's labels are written to its node: a save and the reconcile never interleave
	labelGap time.Duration // between two reconciles of every node's labels
	// moveMu serializes the starts of moves, so two can't both pass "no move going"; moveRunsMu guards
	// moveRuns, the moves whose goroutine is going.
	moveMu     sync.Mutex
	moveRunsMu sync.Mutex
	moveRuns   map[string]*moveRun
	move       moveTiming

	// Builds from Git (feature 050), see build.go.
	build buildState

	// Image scanning (feature 044), see scanner.go and addons.go.
	scan scanState

	// Reclaiming space (feature 045), see cleanups.go and orphans.go.
	cleanupGap time.Duration // between two passes of the clean-ups' clock
	// copyMu makes the passes that start and settle backup copies (feature 052) one at a time.
	copyMu sync.Mutex

	// volumeDeleteLimit is what the delete of an archived volume gets, in the background.
	volumeDeleteLimit time.Duration
	// spaceMu guards deleting, the volumes whose deletion is going: one at a time per volume.
	spaceMu  sync.Mutex
	deleting map[string]bool

	// Console address (feature 051), see consoleaddress.go.
	consoleAddr consoleAddressState

	// Certificates (feature 034), see certissuer.go and uploadedcerts.go: acmeClient reads a custom
	// issuer's directory (nil: the default), issuerCA is the issuer's CA for the domain checks,
	// certRecheck is how long after an upload or removal the covered hosts are checked again, and
	// certMu makes the uploads and removals one at a time.
	acmeClient  atomic.Pointer[func(ca string) *http.Client]
	issuerCA    issuerCAState
	certRecheck time.Duration
	certMu      sync.Mutex
	// certDrop is the timing and the in-flight restarts of the drops of earlier certificates (feature 056),
	// see certificatedrops.go.
	certDrop certDropState

	// Previews (feature 049), see previews.go.
	previewGap    time.Duration // between two passes of the reaper
	previewExpiry atomic.Int64  // when positive, how long every preview may sit idle, in nanoseconds (the lab's shortcut)

	// Caravana's own backup (feature 063), see selfbackup.go.
	selfBackup  selfBackupState
	selfRestore selfRestoreState

	// Static sites (feature 064), see sites.go and sitearchives.go: siteSem holds one token per upload being
	// normalized, and siteGrace is how old an archive must be before the clean-up may delete it.
	siteSem   chan struct{}
	siteGrace atomic.Int64 // nanoseconds; atomic because a clean-up after a deployment reads it while a test changes it
	// Caravana's own images (feature 065), see ownimages.go and siteimage.go: ownImage says whether an image is
	// one of Caravana's (nomadjob.OwnImageOf; tests name past pins), and it counts only under a static site's service
	// (ownServiceImage). A static site follows Caravana's current static image; siteFollowDelay is how long
	// after Start the one pass runs and siteFollowWait and siteFollowPoll how long it waits for each redeploy
	// to end, and how often it looks. siteJudged is set only by tests: it runs after the pass judged an app
	// and before it redeploys it, so a test can change the app in that gap.
	ownImage        func(string) (nomadjob.OwnImage, bool)
	siteFollowDelay time.Duration
	siteFollowWait  time.Duration
	siteFollowPoll  time.Duration
	siteJudged      func(appID string)

	// The audit log (feature 057), see audit.go and auditlog.go: when the prune pass first runs after
	// Start, and how often after that.
	auditFirstGap, auditGap time.Duration
}

// volumeTiming holds the waits of a volume run, so tests can shorten them.
type volumeTiming struct {
	limit    time.Duration // how long a run may take (CARAVANA_VOLUME_BACKUP_TIMEOUT)
	grace    time.Duration // how long past the limit Caravana waits for the result
	poll     time.Duration // between two reads of the result file
	comeBack time.Duration // how long to wait for the service's task to start again
}

// DeployError is returned by Deploy and Redeploy once a deployment record
// exists, so callers can point at it. Err is the cause.
type DeployError struct {
	AppID, DeploymentID string
	Err                 error
}

func (e *DeployError) Error() string { return e.Err.Error() }
func (e *DeployError) Unwrap() error { return e.Err }

const (
	// DefaultBudget is the time one deploy's registry and Nomad work gets, and the time the
	// write that settles a run or an action gets once its command has been stopped.
	DefaultBudget = 25 * time.Second
	// DeleteLockWait is how long a delete waits for the app's lock: a deploy holds it for at most DefaultBudget
	// and, when Nomad answered its register late, registerLookTimeout and registerNoteTimeout more, so a delete
	// behind a deploy waits it out, with 2 s to spare (35 s). Only a volume backup or restore, which holds the lock
	// for minutes, or a deploy queued behind another, still holds it after that: ErrAppBusy. That covers a
	// deploy's usual longest hold (its budget, the look and the note when Nomad answered its register late). A
	// deploy whose resolve or gate failed at its budget still keeps its new secrets (keepNewSecrets, at most
	// secretsAfterBudget more) and writes its failure under the lock, which fits too.
	DeleteLockWait = DefaultBudget + registerLookTimeout + registerNoteTimeout + 2*time.Second
	// DeleteBudget is the time a delete's Nomad and secret store steps get once it holds the lock, for an app
	// without volumes; an app's copies with volumes add the time they take to stop (deploy.VolumeStopWait),
	// which Nomad makes the delete of their volumes wait for. DeleteCleanupBudget is the time the steps that
	// only log get. An app without volumes answers within 35 + 15 + 5 = 55 s, plus 5 s for the store and the
	// page (60 s): past the server's 30 s WriteTimeout (cmd/caravana/main.go) when it was behind a deploy.
	// One with volumes adds its stop wait, at most deploy.MaxVolumeStopWait (35 s). The handlers always extend
	// their write deadline (DeleteAnswerWithin).
	DeleteBudget = 15 * time.Second
	// DeleteCleanupBudget is the one time a delete's steps that only log (DNS records,
	// Team-only passwords, scans) get, after the steps above, used up or not.
	DeleteCleanupBudget = 5 * time.Second
	// WaitPingTimeout is the longest Wait waits for the store's answer at its end.
	WaitPingTimeout = 5 * time.Second
)

// New returns a Service. sec holds the apps' secret values (deploy.Variables
// in production). Call Start before deploying.
func New(st *store.Store, d *deploy.Deployer, sec secrets.Provider, log *slog.Logger) *Service {
	s := &Service{
		store:         st,
		deployer:      d,
		secrets:       sec,
		log:           log,
		apps:          map[string]*appState{},
		bg:            context.Background(),
		rolloutResync: defaultRolloutResync,
		rolloutMinGap: time.Second,
		budget:        DefaultBudget,
		registerLook:  registerLookTimeout,
		teamHash:      deploy.TeamPasswordHash,
		// A register Nomad takes late is followed for two minutes after it ran out of time, asking every five seconds.
		registerWindow:  registerFollowWindow,
		registerRecheck: registerRecheckGap,
		retryGap:        time.Second,
		backupPoll:      2 * time.Minute,

		runLockWait:    runLockWait,
		deleteLockWait: DeleteLockWait,
		deleteBudget:   DeleteBudget,
		deleteCleanup:  DeleteCleanupBudget,

		clock:       realClock{},
		scheduleGap: 30 * time.Second,
		volume: volumeTiming{
			limit:    deploy.DefaultVolumeLimit,
			grace:    5 * time.Minute,
			poll:     2 * time.Second,
			comeBack: time.Minute,
		},

		resolveAfter: defaultResolveAfter,
		notifyClient: defaultNotifyClient(),
		notifyGap:    30 * time.Second,
		senderGap:    defaultSenderGap,
		queue:        newDeliveryQueue(),

		commandTimeout: defaultCommandTimeout,
		restartWait:    defaultRestartWait,

		scheduleScanGap:       defaultScheduleScanGap,
		scheduleWatchGap:      defaultScheduleWatchGap,
		scheduleStartDeadline: defaultScheduleStartDeadline,
		starting:              map[string]bool{},
		unpurged:              map[string]bool{},
		stalled:               map[string]time.Time{},
		copyRuns:              map[string]context.CancelFunc{},

		maxTerminals:  defaultMaxTerminals,
		terminalIdle:  defaultTerminalIdle,
		terminalLimit: defaultTerminalLimit,

		domainIdleGap:  defaultDomainIdleGap,
		domainWatchGap: defaultDomainWatchGap,

		logSem:      make(chan struct{}, logReadsAtOnce),
		logDeadline: logReadDeadline,

		nomadReadLimit:   NomadReadLimit,
		keepTryingTiming: defaultKeepTrying,

		metricsGap: defaultMetricsGap,
		sampler:    samplerState{offset: defaultSamplerOffset},
		hostRoot:   hostos.Root(),

		releaseURL:         DefaultReleaseURL,
		releaseDownloadURL: defaultReleaseDownloadURL,
		releaseRawURL:      defaultReleaseRawURL,
		releaseGap:         defaultReleaseGap,
		releaseClient:      newReleaseClient(),

		templatesURL: DefaultTemplatesURL,
		templatesGap: defaultReleaseGap,
		templateRand: crand.Reader,

		updater: updaterState{gap: defaultUpdateWatchGap},

		labelGap: defaultLabelReconcileGap,
		moveRuns: map[string]*moveRun{},
		move:     defaultMoveTiming(),

		build:      newBuildState(),
		scan:       newScanState(),
		cleanupGap: defaultCleanupGap,
		dnsGap:     defaultDNSPassGap,
		deleting:   map[string]bool{},

		volumeDeleteLimit: archivedDeleteLimit,

		previewGap: defaultPreviewReapGap,

		certRecheck: defaultCertRecheck,
		certDrop:    newCertDropState(),

		consoleAddr: newConsoleAddressState(),

		selfBackup:  newSelfBackupState(),
		selfRestore: newSelfRestoreState(),

		siteSem: make(chan struct{}, siteNormalizations),

		ownImage:        nomadjob.OwnImageOf,
		siteFollowDelay: time.Minute,
		siteFollowWait:  5 * time.Minute,
		siteFollowPoll:  time.Second,

		auditFirstGap: defaultAuditFirstGap,
		auditGap:      defaultAuditGap,
	}
	s.siteGrace.Store(int64(defaultSiteGrace))
	// Copies show the deployment's version where Nomad's is a scale step's
	// (feature 043, see autoscale.go).
	if d != nil {
		d.VersionAliases = s.versionAliases
	}
	return s
}

// defaultResolveAfter is how long a problem must be gone from the needs-you
// list before a notification says it is resolved.
const defaultResolveAfter = 5 * time.Minute

// SetPublicURL sets the console's own address (CARAVANA_PUBLIC_URL), which
// notifications use to link to the page about an event. Empty means messages
// carry no links. Safe to call at any time.
func (s *Service) SetPublicURL(u string) {
	u = strings.TrimRight(u, "/")
	s.publicURL.Store(&u)
}

// SetVersion tells the service which Caravana version is running (the build's
// version, "dev" for a plain go build), so Start can record a version change
// in the host's history. Empty records nothing. Call it before Start.
func (s *Service) SetVersion(v string) { s.runningVersion = strings.TrimSpace(v) }

// PublicURL is the console's own address as SetPublicURL was given it, without
// a trailing slash, or "" when none was set.
func (s *Service) PublicURL() string {
	if u := s.publicURL.Load(); u != nil {
		return *u
	}
	return ""
}

// SetNotifyResolveAfter sets how long a problem must be gone before "resolved"
// is sent (CARAVANA_NOTIFY_RESOLVE_AFTER, 5 minutes by default). Call it
// before Start; a value that isn't positive keeps the default.
func (s *Service) SetNotifyResolveAfter(d time.Duration) {
	if d > 0 {
		s.resolveAfter = d
	}
}

// SetVolumeBackupTimeout sets how long a volume backup or restore may take
// before Caravana gives it up (CARAVANA_VOLUME_BACKUP_TIMEOUT, 30 minutes by
// default). The service stays stopped while a run lasts, so it bounds that
// too. Call it before Start; a value that isn't positive keeps the default.
func (s *Service) SetVolumeBackupTimeout(d time.Duration) {
	if d > 0 {
		s.volume.limit = d
	}
}

// The schedules' timing (feature 022).
const (
	// defaultScheduleScanGap is how often the clock looks for due slots: a
	// run starts within this of its time (SC-002 asks for a minute).
	defaultScheduleScanGap = 10 * time.Second
	// defaultScheduleWatchGap is the safety gap of the run watcher: it reads the
	// runs going when Nomad's events say one changed or one is due, and at least
	// this often.
	defaultScheduleWatchGap = 30 * time.Second
	// defaultScheduleStartDeadline is how long a run's task may take to start
	// (an image pull, a copy Nomad can't place) before the run is given up.
	defaultScheduleStartDeadline = 5 * time.Minute
)

// SetScheduleScanGap sets how often the schedules' clock looks for due slots
// (10 s by default); the lab shortens it. Call it before Start; a value that
// isn't positive keeps the default.
func (s *Service) SetScheduleScanGap(d time.Duration) {
	if d > 0 {
		s.scheduleScanGap = d
	}
}

// SetScheduleWatchGap sets the safety gap of the run watcher (30 s by default):
// the longest it goes without reading the runs going. Nomad's events and a run's
// due time make it read sooner. Call it before Start; a value that isn't
// positive keeps the default.
func (s *Service) SetScheduleWatchGap(d time.Duration) {
	if d > 0 {
		s.scheduleWatchGap = d
	}
}

// SetScheduleStartDeadline sets how long a run's task may take to start
// before the run is given up (5 minutes by default). Call it before Start; a
// value that isn't positive keeps the default.
func (s *Service) SetScheduleStartDeadline(d time.Duration) {
	if d > 0 {
		s.scheduleStartDeadline = d
	}
}

// WaitAppIdleForTests waits until no rollout watcher of the app is running and
// the app's lock is free, or ctx ends. A watcher writes a deployment's outcome
// and then still commits or restores the app's secrets under the lock, so a
// test that saw a deploy end and then stops, starts, restarts, pins or unpins
// (all of which take the lock with TryLock) is sometimes told the app is busy.
// A real caller in that gap is rightly told so; a test waits here first.
func (s *Service) WaitAppIdleForTests(ctx context.Context, appID string) error {
	for {
		s.mu.Lock()
		// Not stateLocked: waiting must not bring back the state of a deleted app.
		state := s.apps[appID]
		watched := state != nil && state.following > 0
		s.mu.Unlock()
		if state == nil {
			return nil // no state: no watcher and no lock
		}
		if !watched && state.mu.TryLock() {
			state.mu.Unlock()
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("app %q still busy: %w", appID, ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
}

// HoldAppLockForTests takes the app's lock, as a deploy or a volume run in progress does, and returns the
// function that lets it go. It waits for the lock like any other caller.
func (s *Service) HoldAppLockForTests(appID string) (unlock func()) {
	state := s.stateOf(appID)
	state.mu.Lock()
	return state.mu.Unlock
}

// SetScheduleLimitForTests makes d every run's stop-after, in place of each
// schedule's own (300 s at the least), so the lab can see a run stopped at its
// limit in seconds. Zero gives the schedules theirs back. Call it before Start.
func (s *Service) SetScheduleLimitForTests(d time.Duration) {
	s.scheduleLimit.Store(int64(max(d, 0)))
}

// Start resumes every deployment a previous run left unfinished (research
// R10), each in the background, and keeps ctx for the watchers deploys start
// later. Cancelling ctx stops every watcher; Wait then returns. Start never
// waits for Nomad.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	s.bg = ctx
	s.mu.Unlock()
	// A restart or a command that was running when the last process ended has
	// nobody left to finish it.
	if err := s.failInterruptedActions(ctx); err != nil {
		return err
	}
	s.recordVersion(ctx) // a failure is logged: the history is not worth stopping for
	// A build the last process left has nobody to finish it, and its pending
	// deployment must not be resumed as a rollout: settle both first.
	if err := s.recoverBuilds(ctx); err != nil {
		return err
	}
	if err := s.resume(ctx); err != nil {
		return err
	}
	if err := s.resumeVolumeRuns(ctx); err != nil {
		return err
	}
	// A deletion of an orphan volume that was going has nobody left to finish it.
	if err := s.failInterruptedDeletions(ctx); err != nil {
		return err
	}
	// A move of work off a server that was going goes on from the copies still there.
	if err := s.resumeMoves(ctx); err != nil {
		return err
	}
	// A backup of Caravana itself that the last process left running has nobody to finish it.
	if err := s.failInterruptedSelfBackups(ctx); err != nil {
		return err
	}
	// A scan or an install the last process left has nobody to finish it.
	if err := s.recoverScans(ctx); err != nil {
		return err
	}
	// A change of the console's address that a previous process left is settled before anything serves,
	// and the route's cache the redirect and the app checks read is filled (feature 051).
	s.consoleAddressPass(ctx)
	// The backup jobs' destination settings are written at a deploy or a destination's save; a release
	// that changes how a destination is reached (Google Cloud Storage's, say) reaches the jobs already
	// deployed here, once. PointBackups writes only a variable that differs, so a normal start writes
	// nothing. It reads Nomad, so it runs beside the start, and a failure is only logged.
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		if err := s.repointBackups(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("point the backup jobs at their destinations at start", "error", err)
		}
	}()
	// Nomad's events, first: they wake the watchers below.
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.followEvents(ctx)
	}()
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.watchBackups(ctx, s.backupPoll)
	}()
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.scheduleVolumeBackups(ctx, s.scheduleGap)
	}()
	// Schedules: the watcher first, so the runs a previous process left are
	// settled before the clock counts the ones going.
	settled := make(chan struct{})
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.watchScheduleRuns(ctx, s.scheduleWatchGap, settled)
	}()
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		select {
		case <-settled:
		case <-ctx.Done():
			return
		}
		s.runScheduleClock(ctx, s.scheduleScanGap)
	}()
	// The audit log's prune pass (feature 057).
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runAuditPrune(ctx, s.auditFirstGap, s.auditGap)
	}()
	// The notifier starts no watchers, so it can live in the same group.
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runNotifier(ctx, s.notifyGap)
	}()
	// Messages queued before a restart are sent by the first pass.
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runSender(ctx, s.senderGap)
	}()
	// The domain checks dial out, so they live in the same group.
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.watchDomains(ctx)
	}()
	// The sampler reads Traefik and Nomad once a gap and starts no watchers,
	// so it lives in the same group.
	sampleGap := s.metricsGap // read here: tests set the field after Start to drive ticks themselves
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runSampler(ctx, sampleGap)
	}()
	// The release check asks GitHub about once a day (and never, with the owner's
	// setting off or a build that isn't a release); it starts no watchers.
	releaseGap := s.releaseGap // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runReleaseCheck(ctx, releaseGap)
	}()
	// The template catalog check asks the catalog repository about once a day (and
	// never, with the owner's setting off); it starts no watchers.
	templateGap := s.templatesGap // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runTemplateCheck(ctx, templateGap)
	}()
	// The updater's run is followed across Caravana's own restart: the first pass picks up a run the
	// last process left, and it starts no watchers either.
	updateGap := s.updater.gap
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.watchUpdates(ctx, updateGap)
	}()
	// Each server's node metadata is made to match its stored labels, at start and every few minutes
	// (feature 042); it starts no watchers.
	labelGap := s.labelGap // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runLabelReconcile(ctx, labelGap)
	}()
	// The image scanner's queue (feature 044) runs one scan at a time; it idles
	// while the add-on isn't installed.
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runScanner(ctx)
	}()
	// Clean-ups of a server's unused images (feature 045): the ones that never got going or never reported
	// are given up, and the day's clean-up is requested; it starts no watchers.
	cleanupGap := s.cleanupGap // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runCleanupPass(ctx, cleanupGap)
	}()
	// Records Caravana made at a DNS provider for hosts nobody has any more are removed, at start and every
	// few minutes (feature 048); it starts no watchers.
	dnsGap := s.dnsGap // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runDNSPass(ctx, dnsGap)
	}()
	// Previews nobody closed expire (feature 049): the reaper closes them, the first pass one gap after
	// start; it starts no watchers.
	previewGap := s.previewGap // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runPreviewReaper(ctx, previewGap)
	}()
	// The console address pass keeps Traefik's console route right and settles a change the agent
	// reported (feature 051); the first one ran above.
	consoleGap := s.consoleAddr.passGap // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runConsoleAddressPass(ctx, consoleGap)
	}()
	// Drops of the earlier certificates an upload covers (feature 056): the ones that never got going or
	// never ended are given up, and a restart of Traefik that didn't finish is driven, from the first
	// pass at start (a drop a restart of Caravana interrupted goes on).
	dropGap := s.certDrop.gap // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runCertificateDropPass(ctx, dropGap)
	}()
	// A static site on an earlier image of Caravana's moves to the current one, once, a minute after start
	// (feature 065).
	followDelay := s.siteFollowDelay // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runSiteImageFollow(ctx, followDelay)
	}()
	// The daily backup of Caravana itself (feature 063).
	selfGap := s.selfBackup.gap // read here: tests set the field after Start
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		s.runSelfBackupPass(ctx, selfGap)
	}()
	// A restore of Caravana's own backup (feature 063): its apps are redeployed from the database it brought, one
	// at a time, and a restore a previous process left goes on. Last, so Nomad's events and the watchers a
	// deploy needs are running before the first redeploy starts.
	if err := s.startSelfRestore(ctx); err != nil {
		return err
	}
	return nil
}

// Wait blocks until every watcher has returned. Call it after cancelling
// Start's context. The backup scheduler goes first: it can start volume runs,
// which are watchers, so none can be added once it has stopped.
//
// Every goroutine Start launches is counted in one of the two groups (see
// Start). One thing still outlives them: a store write cut off by the
// cancellation. database/sql rolls such a transaction back and discards its
// connection in a goroutine of its own after the caller has returned, and
// SQLite checkpoints and deletes its -wal file when that connection closes. So
// Wait ends by asking the store a question (Ping): with the store's single
// connection it is answered only once the old one is gone, which makes closing
// the store right after Wait safe (and a temp dir removable).
//
// It also waits for the Run a command calls in flight, each of which stops its command
// (deploy.RunCommand) when its request ends, and refuses the ones that come after (ErrStopping).
func (s *Service) Wait() {
	s.backupWatcher.Wait()
	s.watchers.Wait()
	s.commandMu.Lock()
	s.commandsClosed = true
	s.commandMu.Unlock()
	s.commands.Wait()
	if s.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), WaitPingTimeout)
		defer cancel()
		// The error doesn't matter: a store that is already closed, or one
		// that can't answer in time, has nothing left for Wait to protect.
		_ = s.store.Ping(ctx)
	}
}

// GetApp returns the stored app, or store.ErrNotFound.
func (s *Service) GetApp(ctx context.Context, id string) (store.AppRecord, error) {
	return s.store.GetApp(ctx, id)
}

// ListDeployments returns an app's newest deployments, newest first, at most
// limit of them (all when limit <= 0). An unknown app is store.ErrNotFound.
func (s *Service) ListDeployments(ctx context.Context, appID string, limit int) ([]store.DeploymentRecord, error) {
	return s.store.ListDeployments(ctx, appID, limit)
}

// GetDeployment returns one deployment of an app. A deployment that belongs
// to another app is store.ErrNotFound too.
func (s *Service) GetDeployment(ctx context.Context, appID, deploymentID string) (store.DeploymentRecord, error) {
	rec, err := s.store.GetDeployment(ctx, deploymentID)
	if err != nil {
		return store.DeploymentRecord{}, err
	}
	if rec.AppID != appID {
		return store.DeploymentRecord{}, fmt.Errorf("deployment %q of app %q: %w", deploymentID, appID, store.ErrNotFound)
	}
	return rec, nil
}

// background is the context watchers run under.
func (s *Service) background() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bg
}

// update writes a deployment change, retrying until it succeeds or ctx ends.
// A change the store refuses (the record already ended) isn't retried.
func (s *Service) update(ctx context.Context, id string, u store.DeploymentUpdate) (store.DeploymentRecord, error) {
	for {
		rec, err := s.store.UpdateDeployment(ctx, id, u)
		if err == nil {
			s.deploymentChanged(rec.AppID)
			return rec, nil
		}
		if errors.Is(err, store.ErrInvalidTransition) || errors.Is(err, store.ErrNotFound) {
			return rec, err
		}
		s.log.Warn("deployment update failed; retrying", "deployment", id, "status", u.Status, "error", err)
		select {
		case <-time.After(s.retryGap):
		case <-ctx.Done():
			return store.DeploymentRecord{}, err
		}
	}
}
