package deploy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// metaDeployment is the meta key that carries a deployment ID. Since the
// marker moved to the task groups (nomadjob.MetaDeployment) only jobs
// registered before that carry it on the job itself; both count as Caravana's.
const metaDeployment = nomadjob.MetaDeployment

// Registered is what Register returns once Nomad has accepted the job.
type Registered struct {
	// JobVersion is the new job version. nil means Nomad accepted the job but
	// its version couldn't be read back yet; FindVersion learns it later.
	JobVersion *uint64
	// Warnings are Nomad's register warnings, if any.
	Warnings []app.Warning
	// Counts is the count Register gave each scaled service (feature 043):
	// the count it already had, kept within Min to Max, or its starting count.
	// Unscaled services are not in it. The service stores them, so the app's
	// status counts the copies the service has now.
	Counts map[string]int
	// Markers is the deployment ID each service's group was registered with:
	// this deployment's for a group that changed, the live group's for one
	// that didn't. The service records it with the deployment, so an export
	// of it carries the same markers.
	Markers map[string]string
	// Unchanged says Nomad took the job as it already was and made no new
	// version: nothing changed, and JobVersion is the live version.
	Unchanged bool
}

// Register translates the app and registers it as a new version of its Nomad
// job (research R6). A scaled service keeps the count its group has now
// (feature 043): the job is made from a copy of the app whose scaled services
// have Replicas set to Service.CountFor of that count, and the stored app keeps
// its starting count. Every deploy path goes through here, so a deploy, a
// redeploy, a rollback, a promotion and a webhook all keep the count.
//
// An existing job that isn't stopped must be Caravana's: one of its deployment
// markers (the job's, for jobs from before the markers moved to the groups, or
// a group's) must be a deployment owns recognizes, or Register fails with
// ErrJobConflict and registers nothing (R7). The write enforces the job's
// modify index, so a change between the check and the write fails too, instead
// of being overwritten.
//
// A deploy rolls only the services that changed. Each group carries the ID of
// the deployment that last changed it: this deployment's when its translated
// spec differs from the live group's (a group without the spec hash, from
// before, counts as changed), when its secret values changed (changed names
// those services) or when the live job can't be trusted to be running the
// version it says (forced, below); the live group's ID otherwise. Nomad
// compares the groups' meta, so a group with its old marker keeps its copies.
// A deploy that changes nothing makes no new version (Registered.Unchanged).
//
// forced: no live job, a stopped one, or a live version that isn't Stable and
// has no rollout going (it failed, or was reverted away from): then nothing
// says its copies match its spec, so every group rolls.
//
// A service the deploy removes stays in the job for that deploy at count 0
// (keepRemovedGroups), and goes at the next one.
//
// private is the set of registry hosts Caravana holds credentials for (as for
// nomadjob.Translate): a service whose image comes from one pulls with them,
// and gets its pull-credentials variable written before the job is.
func (d *Deployer) Register(ctx context.Context, a app.App, dep app.Deployment,
	owns func(ctx context.Context, deploymentID string) (bool, error), private map[string]bool,
	changed map[string]bool) (Registered, error) {
	var modifyIndex uint64 // 0 with EnforceIndex means "only if the job is new"
	forced := true
	current, _, err := d.nomad.Jobs().Info(a.ID, (&api.QueryOptions{}).WithContext(ctx))
	switch {
	case statusOf(err) == http.StatusNotFound:
		current = nil
	case err != nil:
		return Registered{}, d.callError("read job "+a.ID, err)
	default:
		stopped := current.Stop != nil && *current.Stop
		if !stopped {
			ours, err := ownedBy(ctx, current, owns)
			if err != nil {
				return Registered{}, fmt.Errorf("check who owns job %q: %w", a.ID, err)
			}
			if !ours {
				return Registered{}, fmt.Errorf("%w: Nomad already runs a job %q that Caravana didn't create; stop it, or deploy under another app ID",
					ErrJobConflict, a.ID)
			}
			if forced, err = d.mustRoll(ctx, current); err != nil {
				return Registered{}, err
			}
		}
		if current.JobModifyIndex != nil {
			modifyIndex = *current.JobModifyIndex
		}
	}

	// The job, with each scaled service at the count it runs now.
	scaled, counts := withCurrentCounts(a, current)
	res, err := nomadjob.Translate(scaled, dep, d.settings, private)
	if err != nil {
		return Registered{}, fmt.Errorf("translate %q: %w", a.ID, err)
	}
	markers := groupMarkers(res.Job, current, dep.ID, forced, changed)
	nomadjob.WithMarkers(res.Job, markers)
	keepRemovedGroups(res.Job, current)

	// A published port needs a server that can open it (spec 041): ask first,
	// so a refusal creates nothing.
	public, err := d.checkPublicNetwork(ctx, a)
	if err != nil {
		return Registered{}, err
	}
	// A placement rule no server fits is refused the same way (spec 042).
	if err := d.checkPlacement(ctx, res.Job, a); err != nil {
		return Registered{}, err
	}
	// After the ownership check, so a conflict creates nothing; before the
	// job, so Nomad can place the copies on the node that has the volumes.
	if err := d.ensureVolumes(ctx, a, public); err != nil {
		return Registered{}, err
	}
	// The caravana-volumes tasks read their variable before the service
	// starts, so it has to exist before the job does.
	if err := d.ensureVolumeVariables(ctx, a); err != nil {
		return Registered{}, err
	}
	// Likewise the task of a private image reads its login before it pulls.
	if err := d.ensureRegistryVariables(ctx, a, dep, private); err != nil {
		return Registered{}, err
	}
	// The names sidecars read the app's own names from it.
	if err := d.ensureNamesVariable(ctx, a, current); err != nil {
		return Registered{}, err
	}

	resp, _, err := d.nomad.Jobs().RegisterOpts(res.Job,
		&api.RegisterOptions{EnforceIndex: true, ModifyIndex: modifyIndex},
		(&api.WriteOptions{}).WithContext(ctx))
	if err != nil {
		rerr := d.registerError(a.ID, err)
		var cut *cutShortError
		if errors.As(rerr, &cut) && errors.Is(cut.ctxErr, context.DeadlineExceeded) {
			// Nomad may have taken the job and answered after the deadline: the caller
			// looks for it (RegisterUnanswered), and needs what this register sent.
			return Registered{}, &unansweredRegister{err: rerr, sent: Registered{Warnings: res.Warnings, Counts: counts, Markers: markers}}
		}
		return Registered{}, rerr
	}

	out := Registered{Warnings: res.Warnings, Counts: counts, Markers: markers}
	if w := strings.TrimSpace(resp.Warnings); w != "" {
		out.Warnings = append(out.Warnings, app.Warning{Message: "nomad: " + w})
	}
	out.JobVersion, out.Unchanged = d.versionAfterRegister(ctx, a.ID, resp.JobModifyIndex, current)
	return out, nil
}

// unansweredRegister is the error of a register call whose deadline ran out before Nomad
// answered. It says what cutShort says, and keeps what the call sent: Nomad may have taken
// the job all the same, and then the deploy is a started one that needs those markers.
type unansweredRegister struct {
	err  error
	sent Registered
}

func (e *unansweredRegister) Error() string { return e.err.Error() }
func (e *unansweredRegister) Unwrap() error { return e.err }

// RegisterUnanswered says whether err is a register that Caravana's deadline cut short, and
// returns what the call sent (its counts, markers and the translator's warnings; JobVersion
// is nil). Only the register call itself counts: a deadline during an earlier call (reading
// the job, the volumes) reached Nomad with nothing registered, and a refusal Nomad answered
// is an answer.
func RegisterUnanswered(err error) (Registered, bool) {
	var u *unansweredRegister
	if errors.As(err, &u) {
		return u.sent, true
	}
	return Registered{}, false
}

// ensureNamesVariable writes the app's own names (nomadjob.NamesVariablePath),
// the services of a and of the live job: a service the deploy removes stays
// listed until the next deploy, so the copies of a rollout that fails and is
// reverted still find it. A name listed for a service that is gone resolves
// to nothing. An app with no service has no variable (Nomad refuses one
// without items), and the sidecars then render no own names. A list that is
// already right is not written.
func (d *Deployer) ensureNamesVariable(ctx context.Context, a app.App, live *api.Job) error {
	want := nomadjob.OwnNames(a)
	for name, reg := range nomadjob.JobOwnNames(live) {
		if _, ok := want[name]; !ok {
			want[name] = reg
		}
	}
	path := nomadjob.NamesVariablePath(a.ID)
	have, found, err := d.readVariableIfAny(ctx, path)
	switch {
	case err != nil:
		return err
	case len(want) == 0 && found:
		return d.deleteVariable(ctx, path)
	case len(want) == 0 || found && maps.Equal(have, want):
		return nil
	}
	return d.writeVariable(ctx, path, want)
}

// ownedBy says whether one of job's deployment markers is a deployment owns
// recognizes. The job's own marker is from before the markers moved to the
// groups; every group's is checked too.
func ownedBy(ctx context.Context, job *api.Job, owns func(ctx context.Context, deploymentID string) (bool, error)) (bool, error) {
	for _, id := range jobMarkers(job) {
		ours, err := owns(ctx, id)
		if err != nil || ours {
			return ours, err
		}
	}
	return false, nil
}

// jobMarkers lists the distinct, non-empty deployment markers of job: the
// job's own (jobs from before the markers moved) and every group's.
func jobMarkers(job *api.Job) []string {
	var ids []string
	add := func(id string) {
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	add(job.Meta[metaDeployment])
	for _, g := range job.TaskGroups {
		add(g.Meta[metaDeployment])
	}
	return ids
}

// statusInitializing is Nomad's status of a rollout that is starting; the api
// package doesn't export it.
const statusInitializing = "initializing"

// mustRoll says every group of the live job has to roll with this deploy,
// whether or not its spec changed: its latest rollout didn't end well, so its
// copies may not match its spec. A Stable version ended well. One that isn't
// stable is trusted only while its own rollout is still going. Nomad keeps
// no rollout for a version it garbage collected, which also reads as "can't
// tell", the safe side.
func (d *Deployer) mustRoll(ctx context.Context, live *api.Job) (bool, error) {
	if live.Stable != nil && *live.Stable {
		return false, nil
	}
	latest, _, err := d.nomad.Jobs().LatestDeployment(*live.ID, (&api.QueryOptions{}).WithContext(ctx))
	if err != nil && statusOf(err) != http.StatusNotFound {
		return false, d.callError("read the rollout of job "+*live.ID, err)
	}
	if latest == nil || live.Version == nil || latest.JobVersion != *live.Version {
		return true, nil
	}
	switch latest.Status {
	case api.DeploymentStatusRunning, api.DeploymentStatusPending, api.DeploymentStatusPaused,
		api.DeploymentStatusBlocked, api.DeploymentStatusUnblocking, statusInitializing:
		return false, nil
	}
	return true, nil
}

// groupMarkers is the deployment marker for each of job's (just translated)
// groups, by service name: depID for a group that changed, the live group's
// own for one that didn't (see Register). A live group at count 0 (a removed
// service, keepRemovedGroups) runs nothing, so a service added back under its
// name starts copies: it counts as changed.
func groupMarkers(job, live *api.Job, depID string, forced bool, changed map[string]bool) map[string]string {
	liveGroups := map[string]*api.TaskGroup{}
	if live != nil {
		for _, g := range live.TaskGroups {
			if g.Count != nil && *g.Count == 0 {
				continue
			}
			liveGroups[*g.Name] = g
		}
	}
	markers := make(map[string]string, len(job.TaskGroups))
	for _, g := range job.TaskGroups {
		name := *g.Name
		old, existed := liveGroups[name]
		same := existed && old.Meta[nomadjob.MetaSpec] != "" && old.Meta[nomadjob.MetaSpec] == g.Meta[nomadjob.MetaSpec]
		if forced || changed[name] || !same || old.Meta[metaDeployment] == "" {
			markers[name] = depID
			continue
		}
		markers[name] = old.Meta[metaDeployment]
	}
	return markers
}

// keepRemovedGroups adds to job, at count 0, each group of the live job that
// job no longer has and that still has copies (a count above 0), and returns
// their names. Its copies stop; the group goes at the next deploy, when the
// live group is at 0 and so isn't kept again.
//
// Without it, removing a service replaces the copies of every service with a
// single-writer host volume on the node of the removed service's copies.
// Nomad's scheduler (scheduler/feasible/feasible.go, hostVolumeIsAvailable)
// looks up the group of every copy on the node in the new job, to see whether
// it writes the volume, and treats the volume as unavailable when the group
// is missing; the in-place update of the volume's service then fails its fit
// check and Nomad replaces the copy instead (task 423s, lab, observed). A
// group at count 0 is found, and doesn't write the volume (it keeps its own
// volumes, if it had any). It is a copy of the live group with its meta, so
// its marker is an earlier deployment's and Registered.Markers doesn't name
// it. It wants no canaries (it starts no copy), and auto-promotion goes with
// them, since Nomad refuses auto-promotion without canaries.
//
// A stopped live job has no copies, so nothing is kept.
func keepRemovedGroups(job, live *api.Job) []string {
	if live == nil || (live.Stop != nil && *live.Stop) {
		return nil
	}
	have := map[string]bool{}
	for _, g := range job.TaskGroups {
		have[*g.Name] = true
	}
	var kept []string
	for _, g := range live.TaskGroups {
		if g == nil || g.Name == nil || have[*g.Name] || g.Count == nil || *g.Count == 0 {
			continue
		}
		zero := *g
		zero.Count = new(0)
		u := api.UpdateStrategy{}
		if g.Update != nil {
			u = *g.Update
		}
		u.Canary, u.AutoPromote = new(0), new(false)
		zero.Update = &u
		job.TaskGroups = append(job.TaskGroups, &zero)
		kept = append(kept, *g.Name)
	}
	return kept
}

// versionAfterRegister reads back the job version a register made, by the
// modify index Nomad answered, with a few retries. Nomad answers a job that is
// identical to the live one with the live job's modify index and makes no new
// version: then no version has it and the live version (current) is the answer,
// with unchanged true (also when the version found is the live one). A job
// that was new always has its version, so a missing one is retried. nil means
// the versions couldn't be read: the job is accepted anyway.
func (d *Deployer) versionAfterRegister(ctx context.Context, appID string, jobModifyIndex uint64, current *api.Job) (version *uint64, unchanged bool) {
	retries := d.Timing.withDefaults().VersionRetries
	for attempt := 0; ; attempt++ {
		v, found, err := d.versionByIndex(ctx, appID, jobModifyIndex)
		switch {
		case err == nil && found:
			return &v, current != nil && current.Version != nil && *current.Version == v
		case err == nil && current != nil && current.Version != nil:
			return new(*current.Version), true
		}
		if attempt >= len(retries) || !sleep(ctx, retries[attempt]) {
			return nil, false
		}
	}
}

// versionByIndex finds the job version whose modify index is jobModifyIndex.
func (d *Deployer) versionByIndex(ctx context.Context, appID string, jobModifyIndex uint64) (version uint64, found bool, err error) {
	versions, _, _, err := d.nomad.Jobs().Versions(appID, false, (&api.QueryOptions{}).WithContext(ctx))
	if statusOf(err) == http.StatusNotFound {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, d.callError("read versions of job "+appID, err)
	}
	for _, v := range versions {
		if v.JobModifyIndex != nil && *v.JobModifyIndex == jobModifyIndex && v.Version != nil {
			return *v.Version, true, nil
		}
	}
	return 0, false, nil
}

// LiveJob is what UnchangedVersion's caller needs of the live job: its version,
// whether that version is Stable, and each group's deployment marker by service.
type LiveJob struct {
	Version uint64
	Stable  bool
	// Markers is each group's MetaDeployment by group name; a job from before the
	// markers moved to the groups has its job-level marker under "".
	Markers map[string]string
}

// Live reads appID's job as it runs now. found is false when Nomad has no job,
// or a stopped one.
func (d *Deployer) Live(ctx context.Context, appID string) (live LiveJob, found bool, err error) {
	ctx, done := limitRead(ctx)
	defer done()
	job, _, err := d.nomad.Jobs().Info(appID, (&api.QueryOptions{}).WithContext(ctx))
	if statusOf(err) == http.StatusNotFound {
		return LiveJob{}, false, nil
	}
	if err != nil {
		return LiveJob{}, false, d.callError("read job "+appID, err)
	}
	if (job.Stop != nil && *job.Stop) || job.Version == nil {
		return LiveJob{}, false, nil
	}
	live = LiveJob{Version: *job.Version, Stable: job.Stable != nil && *job.Stable, Markers: map[string]string{}}
	if id := job.Meta[metaDeployment]; id != "" {
		live.Markers[""] = id
	}
	for _, g := range job.TaskGroups {
		if g.Name != nil {
			live.Markers[*g.Name] = g.Meta[metaDeployment]
		}
	}
	return live, true, nil
}

// FindVersion looks for the job version deployment deploymentID registered:
// the oldest version in which a group (or, for a job from before the markers
// moved, the job) carries it. Later versions carry the markers of the groups
// they didn't change, so the newest match would be a later deployment's
// version. found is false when no version carries it: a deploy that changed
// nothing has none.
func (d *Deployer) FindVersion(ctx context.Context, appID, deploymentID string) (version uint64, found bool, err error) {
	versions, _, _, err := d.nomad.Jobs().Versions(appID, false, (&api.QueryOptions{}).WithContext(ctx))
	if statusOf(err) == http.StatusNotFound {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, d.callError("read versions of job "+appID, err)
	}
	for _, v := range versions {
		if v.Version == nil || !slices.Contains(jobMarkers(v), deploymentID) {
			continue
		}
		if !found || *v.Version < version {
			version, found = *v.Version, true
		}
	}
	return version, found, nil
}

// registerError turns a failed register into one of our errors, with what
// Nomad said.
func (d *Deployer) registerError(jobID string, err error) error {
	var ure api.UnexpectedResponseError
	if !errors.As(err, &ure) {
		return d.callError("register job "+jobID, err)
	}
	body := strings.TrimSpace(ure.Body())
	switch {
	case ure.StatusCode() == http.StatusForbidden:
		return d.callError("register job "+jobID, err)
	case strings.Contains(body, "conflicting job modify index"):
		return fmt.Errorf("%w: the Nomad job %q changed while deploying; try again", ErrJobConflict, jobID)
	default:
		return fmt.Errorf("%w: Nomad answered %d: %s", ErrNomadRejected, ure.StatusCode(), body)
	}
}

// callError turns a failed Nomad call (other than a rejected job) into
// ErrNomadUnavailable. Nothing in it can hold the token: the client sends
// it in a header, which neither Nomad's answers nor net errors repeat.
func (d *Deployer) callError(action string, err error) error {
	var ure api.UnexpectedResponseError
	if errors.As(err, &ure) {
		if ure.StatusCode() == http.StatusForbidden {
			return fmt.Errorf("%w: Nomad refused the token (%s); check NOMAD_TOKEN", ErrNomadUnavailable, action)
		}
		return fmt.Errorf("%w: %s: Nomad answered %d: %s", ErrNomadUnavailable, action, ure.StatusCode(), strings.TrimSpace(ure.Body()))
	}
	if short := cutShort(action, "Nomad at "+d.nomad.Address(), err); short != nil {
		return fmt.Errorf("%w: %w", ErrNomadUnavailable, short)
	}
	return fmt.Errorf("%w: Nomad is unreachable at %s (%s): %v", ErrNomadUnavailable, d.nomad.Address(), action, err)
}

// cutShort is the error of a Nomad call that its context ended before Nomad
// answered, or nil when err is another failure. It unwraps to the context's
// error, so errors.Is tells a cancelled or timed-out call from a Nomad that
// can't be reached, and it doesn't say that Nomad is unreachable. A deadline
// that ran out says that Nomad didn't answer in time, which is what a Nomad
// that stalls past one of Caravana's own limits did; a cancellation says so,
// as the caller went away (a closed request, Caravana stopping). nomad names
// the Nomad asked ("Nomad at <address>"). The callers keep matching
// ErrNomadUnavailable as well, so the status and records they give it stay.
//
// A dial that ran out of its own time (the transport's connect timeout) also
// matches context.DeadlineExceeded, with the caller's context still live: Go's
// net package says so of every timeout. That is a Nomad that can't be
// reached, so it is left to the caller's unreachable words.
func cutShort(action, nomad string, err error) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" && !errors.Is(err, context.Canceled) {
		return nil
	}
	switch {
	case errors.Is(err, context.Canceled):
		return &cutShortError{action + ": cancelled before " + nomad + " answered", context.Canceled}
	case errors.Is(err, context.DeadlineExceeded):
		return &cutShortError{action + ": " + nomad + " didn't answer in time", context.DeadlineExceeded}
	}
	return nil
}

// cutShortError is cutShort's error: its words, and the context's error for
// errors.Is, whose own text ("context canceled") would only repeat them.
type cutShortError struct {
	words  string
	ctxErr error
}

func (e *cutShortError) Error() string { return e.words }
func (e *cutShortError) Unwrap() error { return e.ctxErr }

// statusOf is the HTTP status of a Nomad error, or 0.
func statusOf(err error) int {
	var ure api.UnexpectedResponseError
	if errors.As(err, &ure) {
		return ure.StatusCode()
	}
	return 0
}

// sleep waits for d or until ctx ends, and reports whether it waited fully.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
