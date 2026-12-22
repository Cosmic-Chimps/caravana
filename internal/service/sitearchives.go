package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/s3"
	"github.com/cosmic-chimps/caravana/internal/site"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The archives of static sites in their backup destinations (feature 064, plan D2, D8 and D9). One site's
// archives are <prefix>/_sites/<app ID>/<sha256>.tar.gz of the destination; the SHA-256 is Site.Archive, so a
// key names the exact files. Only names that match archiveNameRE are ever deleted.

const (
	// siteBucketTimeout bounds one set of bucket calls of a deploy: an upload may be 50 MB.
	siteBucketTimeout = 5 * time.Minute
	// siteMaintenanceTimeout bounds the background work on an app's archives: the clean-up after a deployment,
	// and the delete of them after the app was deleted.
	siteMaintenanceTimeout = 2 * time.Minute
	// defaultSiteGrace is how old an archive must be before the clean-up may delete it. An upload is put in the
	// bucket a moment before the app that names it is saved, so a clean-up running in between could otherwise
	// remove what the deploy is about to need.
	defaultSiteGrace = 10 * time.Minute
	// siteDeploymentsRead is how many of an app's newest deployments the clean-up reads to find which
	// destinations the app has used.
	siteDeploymentsRead = 500
)

// archiveNameRE is the name of one archive in an app's folder: the SHA-256 of the archive and ".tar.gz".
var archiveNameRE = regexp.MustCompile(`^[0-9a-f]{64}\.tar\.gz$`)

// siteFolder is the folder of appID's archives in the destination: the key of every one starts with it.
func siteFolder(dest deploy.BackupDestination, appID string) string {
	folder := deploy.SiteArchivePrefix(appID) + "/"
	if p := strings.Trim(dest.Prefix, "/"); p != "" {
		folder = p + "/" + folder
	}
	return folder
}

// siteKey is the key of the archive sha of appID in the destination.
func siteKey(dest deploy.BackupDestination, appID, sha string) string {
	return siteFolder(dest, appID) + sha + ".tar.gz"
}

// siteArchiveThere reports whether the destination holds the archive of the site: an object at its key of the
// size the definition says. A bucket that can't be asked is a *SiteStoreError.
func (s *Service) siteArchiveThere(ctx context.Context, dest deploy.BackupDestination, appID string, st *app.Site) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, siteBucketTimeout)
	defer cancel()
	key := siteKey(dest, appID, st.Archive)
	objs, err := s.selfBackup.client(dest).List(ctx, key)
	if err != nil {
		return false, siteStoreError(dest.Name, "check the site in", err)
	}
	for _, o := range objs {
		if o.Key == key && o.Size == st.Size {
			return true, nil
		}
	}
	return false, nil
}

// putSiteArchive puts the archive in the destination under appID's folder, unless the object is already there.
func (s *Service) putSiteArchive(ctx context.Context, dest deploy.BackupDestination, appID string, a site.Archive) error {
	there, err := s.siteArchiveThere(ctx, dest, appID, &app.Site{Archive: a.SHA256, Size: a.Size})
	if err != nil || there {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, siteBucketTimeout)
	defer cancel()
	if err := s.selfBackup.client(dest).Put(ctx, siteKey(dest, appID, a.SHA256), bytes.NewReader(a.Bytes), a.Size); err != nil {
		return siteStoreError(dest.Name, "store the site in", err)
	}
	return nil
}

// siteCopy is an archive a promotion or a copy brings from one app's folder to another's.
type siteCopy struct {
	service  string
	site     app.Site // the archive, as the target will have it: its Destination is the target's
	fromApp  string
	fromDest string // the source's destination, by name
}

// copySiteArchive copies the archive of c from the source app's folder to the target's (plan D8), so each app's
// folder holds every archive it uses and retention and delete stay per app. It goes through Caravana (at most
// 50 MB) and is checked against its SHA-256 on the way. A source that no longer holds it is
// ErrSiteArchiveMissing.
func (s *Service) copySiteArchive(ctx context.Context, toApp string, c siteCopy) error {
	from, ok, err := s.destinationNamed(ctx, c.fromDest)
	if err != nil {
		return err
	}
	if !ok {
		return &SiteArchiveMissingError{Destination: c.fromDest, Keep: s.siteKeep(ctx)}
	}
	to, ok, err := s.destinationNamed(ctx, c.site.Destination)
	if err != nil {
		return err
	}
	if !ok {
		return app.NewFieldError("destination", "%q is not a backup destination", c.site.Destination)
	}
	if there, err := s.siteArchiveThere(ctx, to, toApp, &c.site); err != nil || there {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, siteBucketTimeout)
	defer cancel()
	body, err := s.selfBackup.client(from).Get(ctx, siteKey(from, c.fromApp, c.site.Archive))
	if s3.IsNotFound(err) {
		return &SiteArchiveMissingError{Destination: from.Name, Keep: s.siteKeep(ctx)}
	}
	if err != nil {
		return siteStoreError(from.Name, "read the site from", err)
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, app.MaxSiteBytes+1))
	if err != nil {
		return siteStoreError(from.Name, "read the site from", err)
	}
	sum := sha256.Sum256(data)
	if int64(len(data)) != c.site.Size || hex.EncodeToString(sum[:]) != c.site.Archive {
		// The object under a SHA-256's name isn't that archive: never serve it from another app.
		return fmt.Errorf("the site archive in %s doesn't match its checksum", from.Name)
	}
	if err := s.selfBackup.client(to).Put(ctx, siteKey(to, toApp, c.site.Archive), bytes.NewReader(data), c.site.Size); err != nil {
		return siteStoreError(to.Name, "store the site in", err)
	}
	return nil
}

// siteKeep is how many deployments keep their archives (the clean-up settings', which also say how many keep
// their images).
func (s *Service) siteKeep(ctx context.Context) int {
	if c, err := s.store.CleanupSettings(ctx); err == nil {
		return c.KeepDeployments
	}
	return 3
}

// checkSiteArchives is the check of a rollback or a redeploy of a past version (plan D8): every site the
// definition serves is still in its destination. A missing one is a *SiteArchiveMissingError, and a bucket that
// can't be asked a *SiteStoreError. A destination that is gone counts as missing.
func (s *Service) checkSiteArchives(ctx context.Context, a app.App) error {
	for _, svc := range a.Services {
		if svc.Site == nil {
			continue
		}
		dest, ok, err := s.destinationNamed(ctx, svc.Site.Destination)
		if err != nil {
			return err
		}
		if !ok {
			return &SiteArchiveMissingError{Destination: svc.Site.Destination, Keep: s.siteKeep(ctx)}
		}
		there, err := s.siteArchiveThere(ctx, dest, a.ID, svc.Site)
		if err != nil {
			return err
		}
		if !there {
			return &SiteArchiveMissingError{Destination: dest.Name, Keep: s.siteKeep(ctx)}
		}
	}
	return nil
}

// checkNamedSiteArchives is the check of a deploy of a definition (plan D8, review): a service whose site names an
// archive, or a destination, other than the stored app's serves is checked against the bucket before anything is
// saved, so a typo or a pruned archive is refused naming the field instead of failing the copies' download. An
// upload brings its own archive and a rollback checks its own, so neither comes here.
func (s *Service) checkNamedSiteArchives(ctx context.Context, a app.App) error {
	stored := map[string]*app.Site{}
	if rec, err := s.store.GetApp(ctx, a.ID); err == nil {
		for _, svc := range rec.App.Services {
			stored[svc.Name] = svc.Site
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	for i, svc := range a.Services {
		if svc.Site == nil {
			continue
		}
		if old := stored[svc.Name]; old != nil && old.Archive == svc.Site.Archive && old.Destination == svc.Site.Destination {
			continue
		}
		err := s.checkSiteArchives(ctx, app.App{ID: a.ID, Services: []app.Service{svc}})
		var missing *SiteArchiveMissingError
		if errors.As(err, &missing) {
			missing.Named, missing.Field = true, fmt.Sprintf("services[%d].site.archive", i)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// writeSiteVariables writes, for every service of a that serves a site, the variable its caravana-site task
// reads: the destination's key and the archive's folder. It runs before the job is registered, on every deploy
// (also when nothing changed), so a rotated key reaches the next start.
func (s *Service) writeSiteVariables(ctx context.Context, a app.App, destination destinationReader) error {
	for _, svc := range a.Services {
		if svc.Site == nil {
			continue
		}
		dest, ok, err := destination(ctx, svc.Site.Destination)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the site of service %q is kept in the backup destination %q, which doesn't exist: %w",
				svc.Name, svc.Site.Destination, ErrDestinationNotFound)
		}
		if err := s.deployer.WriteSiteVariable(ctx, a.ID, svc.Name, dest); err != nil {
			return err
		}
	}
	return nil
}

// siteKept is what the clean-up of an app's archives must keep: a set of "destination/sha" and the
// destinations the app has used.
type siteKept struct {
	archives     map[string]bool
	destinations []string
}

func (k *siteKept) use(st *app.Site, keep bool) {
	if st == nil {
		return
	}
	if !slices.Contains(k.destinations, st.Destination) {
		k.destinations = append(k.destinations, st.Destination)
	}
	if keep {
		k.archives[st.Destination+"/"+st.Archive] = true
	}
}

func (k *siteKept) useApp(a app.App, keep bool) {
	for _, svc := range a.Services {
		k.use(svc.Site, keep)
	}
}

// sitesOf reads what the clean-up of appID's archives needs (plan D9): the destinations the stored app and its
// recorded definitions name, and the archives to keep, which are the stored app's, those of every deployment
// still pending or running, and those of the newest healthy deployments that recorded their definition (as many
// as the clean-up settings keep, 045's rule). found is false when the app is gone.
func (s *Service) sitesOf(ctx context.Context, appID string) (kept siteKept, found bool, err error) {
	kept = siteKept{archives: map[string]bool{}}
	stored, err := s.store.GetApp(ctx, appID)
	if errors.Is(err, store.ErrNotFound) {
		return kept, false, nil
	}
	if err != nil {
		return kept, false, err
	}
	kept.useApp(stored.App, true)
	deployments, err := s.store.ListDeployments(ctx, appID, siteDeploymentsRead)
	if err != nil {
		return kept, false, err
	}
	healthy, n := 0, s.siteKeep(ctx)
	for _, d := range deployments { // newest first
		if d.Definition == nil {
			continue
		}
		keep := false
		switch d.Status {
		case store.StatusPending, store.StatusRunning:
			keep = true
		case store.StatusHealthy:
			if healthy < n {
				healthy++
				keep = true
			}
		}
		kept.useApp(*d.Definition, keep)
	}
	return kept, true, nil
}

// siteDeploymentEnded cleans up the archives of the app of rec once its deployment has ended, healthy or not
// (plan D9). It does nothing for an app that never served a site. The bucket calls run in the background: a
// deployment ends inside the deploy flow (a failure under the app's deploy lock) and in the watcher, and neither
// waits on a bucket. A failure is logged: the next deployment's clean-up does it again, and a deploy never fails
// over it.
func (s *Service) siteDeploymentEnded(rec store.DeploymentRecord) {
	if rec.Definition == nil || !rec.Definition.HasSite() {
		if stored, err := s.store.GetApp(context.Background(), rec.AppID); err != nil || !stored.App.HasSite() {
			return
		}
	}
	bg := context.WithoutCancel(s.background())
	go func() {
		ctx, cancel := context.WithTimeout(bg, siteMaintenanceTimeout)
		defer cancel()
		if err := s.pruneSiteArchives(ctx, rec.AppID); err != nil {
			s.log.Warn("delete the site archives an app no longer needs", "app", rec.AppID, "error", err)
		}
	}()
}

// pruneSiteArchives deletes, in each destination the app has used, the archives under its folder that nothing
// keeps (see sitesOf). Only names that read as an archive's SHA-256 are touched, and an archive younger than the
// grace period is left (an upload may be about to be saved). A failure to delete one is returned joined with the
// others, after trying them all.
func (s *Service) pruneSiteArchives(ctx context.Context, appID string) error {
	kept, found, err := s.sitesOf(ctx, appID)
	if err != nil || !found {
		return err
	}
	return s.deleteSiteArchives(ctx, appID, kept, func(destination, sha string) bool { return kept.archives[destination+"/"+sha] },
		time.Duration(s.siteGrace.Load()), time.Time{})
}

// deleteAppSiteArchives deletes every archive of the app, in every destination it has used. It reads what the
// app used from the store on ctx, so it runs before the app's record goes, and then deletes the archives in the
// background, on a context of its own within siteMaintenanceTimeout that ends when Caravana stops (Wait waits for
// the goroutine; what is left then stays, and is logged): the buckets' calls may be slow, and a delete of the app
// has no reason to wait for them. The goroutine reads only the destinations, which are not the app's, so the
// app's record is not needed after this returns. A failure is logged and never stops the delete of the app.
//
// The goroutine may list the folder after an app of the same ID was created again and uploaded a site into
// it, so it deletes only what was there when the app was deleted: an archive the bucket says changed after the
// moment taken here is left (see deleteSiteArchives).
func (s *Service) deleteAppSiteArchives(ctx context.Context, appID string) {
	kept, found, err := s.sitesOf(ctx, appID)
	if err != nil {
		s.log.Warn("delete the site archives of a deleted app", "app", appID, "error", err)
		return
	}
	if !found {
		return
	}
	cutoff := s.clock.Now()
	bg := s.background()
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		ctx, cancel := context.WithTimeout(bg, siteMaintenanceTimeout)
		defer cancel()
		if err := s.deleteSiteArchives(ctx, appID, kept, func(string, string) bool { return false }, 0, cutoff); err != nil {
			s.log.Warn("delete the site archives of a deleted app", "app", appID, "error", err)
		}
	}()
}

// deleteSiteArchives lists the folder of appID in each destination of kept and deletes the archives that keep
// says no to, that are older than grace, and, when before is not zero, that the bucket didn't report as changed
// at or after before. before is compared with the bucket's own times (Caravana's clock against the bucket's,
// so a skew of the two shifts it, as it does the grace period), cut to whole seconds because a bucket may
// report no finer: an archive that changed in the second of before is left, never deleted.
func (s *Service) deleteSiteArchives(ctx context.Context, appID string, kept siteKept, keep func(destination, sha string) bool, grace time.Duration, before time.Time) error {
	var errs []error
	now := s.clock.Now()
	before = before.Truncate(time.Second)
	for _, name := range kept.destinations {
		dest, ok, err := s.destinationNamed(ctx, name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !ok {
			continue // the destination is gone: nothing there to reach
		}
		client := s.selfBackup.client(dest)
		folder := siteFolder(dest, appID)
		objs, err := client.List(ctx, folder)
		if err != nil {
			errs = append(errs, siteStoreError(name, "list the site archives in", err))
			continue
		}
		for _, o := range objs {
			base, direct := strings.CutPrefix(o.Key, folder)
			if !direct || !archiveNameRE.MatchString(base) {
				continue
			}
			if keep(name, strings.TrimSuffix(base, ".tar.gz")) || (grace > 0 && now.Sub(o.LastModified) < grace) ||
				(!before.IsZero() && !o.LastModified.Before(before)) {
				continue
			}
			if err := client.Delete(ctx, o.Key); err != nil {
				errs = append(errs, siteStoreError(name, "delete a site archive from", err))
			}
		}
	}
	return errors.Join(errs...)
}

// siteUses lists, for each destination name, the stored apps that serve a site kept there: a destination such an
// app uses can't be removed under it (plan D9).
func siteUses(apps []store.AppRecord) map[string][]DestinationUse {
	uses := map[string][]DestinationUse{}
	for _, rec := range apps {
		for _, svc := range rec.App.Services {
			if svc.Site != nil {
				uses[svc.Site.Destination] = append(uses[svc.Site.Destination], DestinationUse{App: rec.App.ID, Service: svc.Name, Role: UseSite})
			}
		}
	}
	return uses
}
