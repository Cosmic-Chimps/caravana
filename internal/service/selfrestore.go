package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// After a restore of Caravana's own backup (feature 063, plan D10 to D12), Caravana starts on a database that
// says which apps existed and a Nomad that has none of their jobs. This file is what it does about that:
//
//   - at Start, a pending restore becomes running and a goroutine redeploys the apps, one at a time, each
//     from its live version with the digests pinned (RedeployVersion), each a self_restore_items row;
//   - the owner may then ask for the data step: each service with a backup policy gets its newest backup
//     restored, one at a time, once its app is back. Volumes come up empty and databases fresh, and a restore
//     of a database the app has started writing to is the owner's call, so it is never automatic.

// The timing of a restore. Tests shorten the gaps.
const (
	// defaultRestorePoll is how often a goroutine looks at a deployment or a restore it waits for.
	defaultRestorePoll = 2 * time.Second
	// restoreItemLimit is the longest one app's redeploy is waited for (D10).
	restoreItemLimit = 15 * time.Minute
	// restoreDataLimit is the longest one service's data restore is waited for.
	restoreDataLimit = 60 * time.Minute
	// selfRestoreShownFor is how long after it ended a restore is still drawn on the page.
	selfRestoreShownFor = 30 * 24 * time.Hour
)

// The refusals of the restore calls (errors.Is).
var (
	// ErrSelfRestoreNotFound: this installation was never restored from a backup, or the ID isn't the restore's.
	ErrSelfRestoreNotFound = errors.New("this installation was not restored from a backup of Caravana")
	// ErrSelfRestoreDataRunning: the data step is already going.
	ErrSelfRestoreDataRunning = errors.New("the data of the services is already being restored")
	// ErrNoRestorableData: no service has a backup to restore.
	ErrNoRestorableData = errors.New("no service has a backup to restore")
)

// selfRestoreState is what the service keeps in memory about the restore it follows.
type selfRestoreState struct {
	poll time.Duration
	// mu guards the two flags: a goroutine for each stage runs at most once.
	mu            sync.Mutex
	redeploying   bool
	restoringData bool
}

func newSelfRestoreState() selfRestoreState { return selfRestoreState{poll: defaultRestorePoll} }

// SelfRestoreItem is one thing the restore does: redeploy an app, or restore a service's data.
type SelfRestoreItem = store.SelfRestoreItem

// RestoreDataCandidate is a service whose newest backup the data step would restore.
type RestoreDataCandidate struct {
	App, Service, Engine string
	BackupID             string
	BackupAt             time.Time
	Bytes                int64
}

// SelfRestoreView is the restore of this installation as the page and the API show it.
type SelfRestoreView struct {
	Restore store.SelfRestore
	Items   []SelfRestoreItem
	// Data is what the data step would restore now: empty while a data step has items waiting or running.
	Data []RestoreDataCandidate
	// Shown says the restore is running or ended within 30 days: the console draws its panel then.
	Shown bool
}

// SelfRestoreLatest reads the latest restore of this installation. An admin only. ErrSelfRestoreNotFound when
// it was never restored.
func (s *Service) SelfRestoreLatest(ctx context.Context) (SelfRestoreView, error) {
	if err := s.Allow(ctx, NeedAdmin(), Target{}); err != nil {
		return SelfRestoreView{}, err
	}
	return s.selfRestoreView(ctx)
}

func (s *Service) selfRestoreView(ctx context.Context) (SelfRestoreView, error) {
	r, ok, err := s.store.LatestSelfRestore(ctx)
	if err != nil {
		return SelfRestoreView{}, err
	}
	if !ok {
		return SelfRestoreView{}, ErrSelfRestoreNotFound
	}
	items, err := s.store.ListSelfRestoreItems(ctx, r.ID)
	if err != nil {
		return SelfRestoreView{}, err
	}
	v := SelfRestoreView{Restore: r, Items: items,
		Shown: r.Status != store.SelfRestoreDone || s.clock.Now().Sub(r.EndedAt) < selfRestoreShownFor}
	if !dataStepOpen(items) {
		if v.Data, err = s.restoreDataCandidates(ctx); err != nil {
			return SelfRestoreView{}, err
		}
	}
	return v, nil
}

func dataStepOpen(items []SelfRestoreItem) bool {
	return slices.ContainsFunc(items, func(it SelfRestoreItem) bool {
		return it.Kind == store.RestoreItemData && (it.Status == store.RestoreItemWaiting || it.Status == store.RestoreItemRunning)
	})
}

// restoreDataCandidates lists each service with a backup policy and its newest backup that is still somewhere.
func (s *Service) restoreDataCandidates(ctx context.Context) ([]RestoreDataCandidate, error) {
	apps, err := s.store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	var out []RestoreDataCandidate
	for _, rec := range apps {
		if rec.StoppedAt != nil {
			continue
		}
		var backups []store.BackupRecord
		for _, svc := range rec.App.Services {
			if svc.Backup == nil {
				continue
			}
			if backups == nil {
				if backups, err = s.store.ListBackups(ctx, rec.App.ID, 0); err != nil {
					return nil, err
				}
			}
			for _, b := range backups { // newest first
				if b.Service == svc.Name && b.Status == store.BackupSucceeded && !b.Gone() && b.Engine == svc.Backup.Engine {
					out = append(out, RestoreDataCandidate{App: rec.App.ID, Service: svc.Name, Engine: b.Engine, BackupID: b.ID,
						BackupAt: b.StartedAt, Bytes: b.Bytes})
					break
				}
			}
		}
	}
	return out, nil
}

// startSelfRestore is Start's part of a restore: a pending one becomes running and its apps are planned, and
// whatever a previous process left (apps still to redeploy, a data step still going) goes on.
func (s *Service) startSelfRestore(ctx context.Context) error {
	r, ok, err := s.store.LatestSelfRestore(ctx)
	if err != nil {
		return fmt.Errorf("read the restore: %w", err)
	}
	if !ok {
		return nil
	}
	if r.Status == store.SelfRestorePending {
		if err := s.planRestore(ctx, r); err != nil {
			return err
		}
		if err := s.store.SetSelfRestoreStatus(ctx, r.ID, store.SelfRestoreRunning, s.clock.Now().UTC()); err != nil {
			return fmt.Errorf("start the restore: %w", err)
		}
		s.log.Info("restore: this installation was restored from a backup; redeploying its apps", "restore", r.ID)
		s.publish(Change{What: ChangeSelfBackup})
		r.Status = store.SelfRestoreRunning
	}
	if r.Status == store.SelfRestoreRunning {
		s.goRestore(ctx, r.ID, s.runRestoreRedeploys)
	}
	if items, err := s.store.ListSelfRestoreItems(ctx, r.ID); err != nil {
		return fmt.Errorf("read the restore's items: %w", err)
	} else if dataStepOpen(items) {
		s.goRestore(ctx, r.ID, s.runRestoreData)
	}
	return nil
}

// goRestore runs one stage of a restore in the background, once at a time.
func (s *Service) goRestore(ctx context.Context, id string, stage func(context.Context, string)) {
	s.backupWatcher.Add(1)
	go func() {
		defer s.backupWatcher.Done()
		stage(ctx, id)
	}()
}

// planRestore writes one redeploy item per app, in the order of their IDs: waiting for an app that isn't stopped
// and has a live version with a recorded definition, skipped, with the reason, for the others (D10).
func (s *Service) planRestore(ctx context.Context, r store.SelfRestore) error {
	if items, err := s.store.ListSelfRestoreItems(ctx, r.ID); err != nil {
		return err
	} else if len(items) > 0 {
		return nil // planned by an earlier start that stopped before it marked the restore running
	}
	apps, err := s.store.ListApps(ctx)
	if err != nil {
		return fmt.Errorf("plan the restore: %w", err)
	}
	slices.SortFunc(apps, func(a, b store.AppRecord) int {
		switch {
		case a.App.ID < b.App.ID:
			return -1
		case a.App.ID > b.App.ID:
			return 1
		}
		return 0
	})
	var items []SelfRestoreItem
	for _, rec := range apps {
		it := SelfRestoreItem{Kind: store.RestoreItemRedeploy, App: rec.App.ID, Status: store.RestoreItemWaiting}
		if reason := s.restoreSkipReason(ctx, rec); reason != "" {
			it.Status, it.Reason, it.EndedAt = store.RestoreItemSkipped, reason, s.clock.Now().UTC()
		}
		items = append(items, it)
	}
	if err := s.store.AddSelfRestoreItems(ctx, r.ID, items); err != nil {
		return fmt.Errorf("plan the restore: %w", err)
	}
	return nil
}

// restoreSkipReason says why an app isn't redeployed by the restore, "" when it is.
func (s *Service) restoreSkipReason(ctx context.Context, rec store.AppRecord) string {
	switch {
	case rec.StoppedAt != nil:
		return "it was stopped when the backup was made. Start deploys its last version."
	case !rec.App.Defined():
		return "it has no definition yet, so there is nothing to deploy."
	}
	live, err := s.store.LatestHealthyDeployment(ctx, rec.App.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "it has no healthy deployment to bring back."
	case err != nil:
		return "its deployments couldn't be read."
	case live.Definition == nil:
		return "its last deployment has no recorded definition."
	}
	return ""
}

// runRestoreRedeploys redeploys the apps whose items are waiting, one at a time, and ends the restore. Only one
// runs at once.
func (s *Service) runRestoreRedeploys(ctx context.Context, id string) {
	s.selfRestore.mu.Lock()
	if s.selfRestore.redeploying {
		s.selfRestore.mu.Unlock()
		return
	}
	s.selfRestore.redeploying = true
	s.selfRestore.mu.Unlock()
	defer func() {
		s.selfRestore.mu.Lock()
		s.selfRestore.redeploying = false
		s.selfRestore.mu.Unlock()
	}()

	items, err := s.store.ListSelfRestoreItems(ctx, id)
	if err != nil {
		s.log.Warn("restore: the items couldn't be read", "error", err)
		return
	}
	for _, it := range items {
		if it.Kind != store.RestoreItemRedeploy || (it.Status != store.RestoreItemWaiting && it.Status != store.RestoreItemRunning) {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		s.redeployForRestore(ctx, id, it)
	}
	if ctx.Err() != nil {
		return
	}
	if err := s.store.SetSelfRestoreStatus(ctx, id, store.SelfRestoreDone, s.clock.Now().UTC()); err != nil {
		s.log.Warn("restore: it couldn't be marked done", "error", err)
		return
	}
	s.log.Info("restore: every app was handled", "restore", id)
	s.publish(Change{What: ChangeSelfBackup})
	s.publish(Change{What: ChangeAttention})
}

// redeployForRestore redeploys one app from its live version and records how it went.
func (s *Service) redeployForRestore(ctx context.Context, restoreID string, it SelfRestoreItem) {
	now := func() time.Time { return s.clock.Now().UTC() }
	set := func(status, ref, reason string, started, ended time.Time) {
		if err := s.store.UpdateSelfRestoreItem(ctx, restoreID, it.Seq, status, ref, reason, started, ended); err != nil && ctx.Err() == nil {
			s.log.Warn("restore: an item couldn't be recorded", "app", it.App, "error", err)
		}
		s.publish(Change{What: ChangeSelfBackup})
	}
	rec, err := s.store.GetApp(ctx, it.App)
	if err != nil {
		set(store.RestoreItemSkipped, "", "the app is gone.", time.Time{}, now())
		return
	}
	if reason := s.restoreSkipReason(ctx, rec); reason != "" {
		set(store.RestoreItemSkipped, "", reason, time.Time{}, now())
		return
	}

	// An item a previous process left running may have started its deployment: follow that one.
	depID := ""
	if it.Status == store.RestoreItemRunning {
		depID = s.restoreDeploymentSince(ctx, it)
	}
	if depID == "" {
		live, err := s.store.LatestHealthyDeployment(ctx, it.App)
		if err != nil {
			set(store.RestoreItemFailed, "", "its live version couldn't be read.", time.Time{}, now())
			return
		}
		set(store.RestoreItemRunning, "", "", now(), time.Time{})
		started, err := s.RedeployVersion(ctx, it.App, live.Deployment.ID, app.TriggerRestore)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, ErrAppStopped):
			set(store.RestoreItemSkipped, "", "it was stopped when the backup was made. Start deploys its last version.", time.Time{}, now())
			return
		case err != nil:
			set(store.RestoreItemFailed, "", truncateBytes(err.Error(), 300), time.Time{}, now())
			return
		}
		depID = started.Deployment.ID
		set(store.RestoreItemRunning, depID, "", time.Time{}, time.Time{})
	}

	final, err := s.awaitRestoreDeploy(ctx, depID, restoreItemLimit)
	switch {
	case ctx.Err() != nil:
		return
	case err != nil:
		set(store.RestoreItemFailed, depID, err.Error(), time.Time{}, now())
	case final.Status == store.StatusHealthy:
		set(store.RestoreItemDone, depID, "", time.Time{}, now())
	default:
		reason := "the deployment " + string(final.Status)
		if final.Error != "" {
			reason += ": " + truncateBytes(final.Error, 240)
		}
		set(store.RestoreItemFailed, depID, reason, time.Time{}, now())
	}
}

// restoreDeploymentSince is the ID of the deployment a restore made for the app after the item started, "" when none.
func (s *Service) restoreDeploymentSince(ctx context.Context, it SelfRestoreItem) string {
	recs, err := s.store.ListDeployments(ctx, it.App, 5)
	if err != nil {
		return ""
	}
	for _, r := range recs { // newest first
		if r.Deployment.Trigger == app.TriggerRestore && !r.CreatedAt.Before(it.StartedAt) {
			return r.Deployment.ID
		}
	}
	return ""
}

// awaitRestoreDeploy waits until a deployment has a final status, or limit passes.
func (s *Service) awaitRestoreDeploy(ctx context.Context, id string, limit time.Duration) (store.DeploymentRecord, error) {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	tick := time.NewTicker(s.selfRestore.poll)
	defer tick.Stop()
	for {
		rec, err := s.store.GetDeployment(ctx, id)
		if err != nil {
			return store.DeploymentRecord{}, fmt.Errorf("the deployment couldn't be read")
		}
		switch rec.Status {
		case store.StatusHealthy, store.StatusFailed, store.StatusReverted, store.StatusSuperseded:
			return rec, nil
		}
		select {
		case <-ctx.Done():
			return rec, ctx.Err()
		case <-deadline.C:
			return rec, fmt.Errorf("it didn't end within %s (it goes on)", limit)
		case <-tick.C:
		}
	}
}

// RestoreSelfRestoreData starts the data step: each service with a backup policy gets its newest backup restored,
// one at a time, once its app is back. An admin only, and only for the installation's latest restore (id).
// It answers at once with the items, waiting; the restores go on in the background.
func (s *Service) RestoreSelfRestoreData(ctx context.Context, id string) (SelfRestoreView, error) {
	if err := s.Allow(ctx, NeedAdmin(), Target{}); err != nil {
		return SelfRestoreView{}, err
	}
	r, ok, err := s.store.LatestSelfRestore(ctx)
	if err != nil {
		return SelfRestoreView{}, err
	}
	if !ok || r.ID != id {
		return SelfRestoreView{}, fmt.Errorf("restore %q: %w", id, ErrSelfRestoreNotFound)
	}
	items, err := s.store.ListSelfRestoreItems(ctx, r.ID)
	if err != nil {
		return SelfRestoreView{}, err
	}
	if dataStepOpen(items) {
		return SelfRestoreView{}, ErrSelfRestoreDataRunning
	}
	cands, err := s.restoreDataCandidates(ctx)
	if err != nil {
		return SelfRestoreView{}, err
	}
	if len(cands) == 0 {
		return SelfRestoreView{}, ErrNoRestorableData
	}
	// The backup chosen now is the one restored: a scheduled backup of the fresh, empty database may be
	// newer by the time the app is back, and must not take its place. Ref holds it while the item waits.
	data := make([]SelfRestoreItem, 0, len(cands))
	for _, c := range cands {
		data = append(data, SelfRestoreItem{Kind: store.RestoreItemData, App: c.App, Service: c.Service, Status: store.RestoreItemWaiting, Ref: c.BackupID})
	}
	if err := s.store.AddSelfRestoreItems(ctx, r.ID, data); err != nil {
		return SelfRestoreView{}, err
	}
	s.noteSetting(ctx, audit.ActionRequested, settingsResource("self-backup"), nil,
		audit.Change{Path: "restoreData", Op: audit.OpAdded, To: plural(len(cands), "service")})
	s.publish(Change{What: ChangeSelfBackup})
	s.goRestore(s.bgContext(), r.ID, s.runRestoreData)
	return s.selfRestoreView(ctx)
}

// bgContext is the context of the process: what a background stage lives by.
func (s *Service) bgContext() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bg == nil {
		return context.Background()
	}
	return s.bg
}

// runRestoreData restores the services' data, one item at a time. Only one runs at once.
func (s *Service) runRestoreData(ctx context.Context, id string) {
	s.selfRestore.mu.Lock()
	if s.selfRestore.restoringData {
		s.selfRestore.mu.Unlock()
		return
	}
	s.selfRestore.restoringData = true
	s.selfRestore.mu.Unlock()
	defer func() {
		s.selfRestore.mu.Lock()
		s.selfRestore.restoringData = false
		s.selfRestore.mu.Unlock()
	}()

	items, err := s.store.ListSelfRestoreItems(ctx, id)
	if err != nil {
		s.log.Warn("restore: the items couldn't be read", "error", err)
		return
	}
	for _, it := range items {
		if it.Kind != store.RestoreItemData || (it.Status != store.RestoreItemWaiting && it.Status != store.RestoreItemRunning) {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		s.restoreDataOf(ctx, id, it)
	}
}

// restoreDataOf restores one service's data once its app's redeploy item is done.
func (s *Service) restoreDataOf(ctx context.Context, restoreID string, it SelfRestoreItem) {
	now := func() time.Time { return s.clock.Now().UTC() }
	set := func(status, ref, reason string, started, ended time.Time) {
		if err := s.store.UpdateSelfRestoreItem(ctx, restoreID, it.Seq, status, ref, reason, started, ended); err != nil && ctx.Err() == nil {
			s.log.Warn("restore: an item couldn't be recorded", "app", it.App, "service", it.Service, "error", err)
		}
		s.publish(Change{What: ChangeSelfBackup})
	}
	if reason, ok := s.waitForAppBack(ctx, restoreID, it.App); !ok {
		if ctx.Err() == nil {
			set(store.RestoreItemSkipped, "", reason, time.Time{}, now())
		}
		return
	}

	// A restore a previous process started: its record is the item's ref once it has one.
	restoreRecID := ""
	if it.Status == store.RestoreItemRunning && it.Ref != "" {
		if recs, err := s.store.ListRestores(ctx, it.App, 20); err == nil {
			if i := slices.IndexFunc(recs, func(r store.RestoreRecord) bool { return r.ID == it.Ref }); i >= 0 {
				restoreRecID = it.Ref
			}
		}
	}
	if restoreRecID == "" {
		b, err := s.store.GetBackup(ctx, it.App, it.Ref)
		if err != nil || b.Status != store.BackupSucceeded || b.Gone() {
			set(store.RestoreItemSkipped, "", "the backup it was going to restore is gone.", time.Time{}, now())
			return
		}
		set(store.RestoreItemRunning, it.Ref, "", now(), time.Time{})
		rec, err := s.restoreBackup(ctx, it.App, b, store.RestoreTriggerOwner, "", "", 0)
		switch {
		case ctx.Err() != nil:
			return
		case rec.ID == "":
			set(store.RestoreItemFailed, "", truncateBytes(err.Error(), 300), time.Time{}, now())
			return
		}
		restoreRecID = rec.ID
		set(store.RestoreItemRunning, restoreRecID, "", time.Time{}, time.Time{})
	}

	final, err := s.awaitRestoreEnd(ctx, it.App, restoreRecID, restoreDataLimit)
	switch {
	case ctx.Err() != nil:
		return
	case err != nil:
		set(store.RestoreItemFailed, restoreRecID, err.Error(), time.Time{}, now())
	case final.Status == store.BackupSucceeded:
		set(store.RestoreItemDone, restoreRecID, "", time.Time{}, now())
	default:
		reason := "the restore " + final.Status
		if final.Message != "" {
			reason += ": " + truncateBytes(final.Message, 240)
		}
		set(store.RestoreItemFailed, restoreRecID, reason, time.Time{}, now())
	}
}

// waitForAppBack waits until the app's redeploy item is done. It says false, with the reason, when the item was
// skipped or failed, or the restore's redeploys ended without it. An app with no item (one made after the
// restore) is taken as back.
func (s *Service) waitForAppBack(ctx context.Context, restoreID, appID string) (reason string, ok bool) {
	tick := time.NewTicker(s.selfRestore.poll)
	defer tick.Stop()
	deadline := time.NewTimer(restoreItemLimit * 4)
	defer deadline.Stop()
	for {
		items, err := s.store.ListSelfRestoreItems(ctx, restoreID)
		if err == nil {
			found := false
			for _, it := range items {
				if it.Kind != store.RestoreItemRedeploy || it.App != appID {
					continue
				}
				found = true
				switch it.Status {
				case store.RestoreItemDone:
					return "", true
				case store.RestoreItemSkipped, store.RestoreItemFailed:
					return "its app isn't back, so there is nothing to restore into. The app's own row above says why.", false
				}
			}
			if !found {
				return "", true
			}
		}
		select {
		case <-ctx.Done():
			return "", false
		case <-deadline.C:
			return "the app wasn't back in time", false
		case <-tick.C:
		}
	}
}

// awaitRestoreEnd waits until a service's restore record has ended, or limit passes.
func (s *Service) awaitRestoreEnd(ctx context.Context, appID, id string, limit time.Duration) (store.RestoreRecord, error) {
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	tick := time.NewTicker(s.selfRestore.poll)
	defer tick.Stop()
	for {
		s.recordRestores(ctx) // what Nomad knows first, as a read of the Backups tab does
		recs, err := s.store.ListRestores(ctx, appID, 20)
		if err != nil {
			return store.RestoreRecord{}, fmt.Errorf("the restore couldn't be read")
		}
		if i := slices.IndexFunc(recs, func(r store.RestoreRecord) bool { return r.ID == id }); i >= 0 && recs[i].Status != store.BackupRunning {
			return recs[i], nil
		}
		select {
		case <-ctx.Done():
			return store.RestoreRecord{}, ctx.Err()
		case <-deadline.C:
			return store.RestoreRecord{}, fmt.Errorf("it didn't end within %s (it goes on)", limit)
		case <-tick.C:
		}
	}
}
