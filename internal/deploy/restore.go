package deploy

import (
	"context"
	"maps"
	"net/http"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// Restore loads the dump at object into svc of appID, as a one-off batch
// job running image (the service's current pinned image). The job gets its
// own copy of the backup job's variable first: a job can't read another
// job's variable, and its copy would wait for one forever instead of
// failing. An earlier restore job of the service is purged.
//
// private is the set of registry hosts Caravana holds credentials for (as for
// nomadjob.Translate). The restore task runs image, so the copy's pull
// credentials are those of image's registry, whatever the backup job's variable
// held.
//
// source is the destination the object is read from (feature 052): the backup
// job's variable names the destination its backups go to now, which isn't always
// where a given backup is, so the restore's copy of the variable gets source's
// keys in its place.
//
// record is called after the earlier job is purged and right before the new one
// is registered, so that the caller's record of the restore is there whether or
// not Nomad answers, and an earlier restore's end is never read as this one's.
// When it fails, nothing is registered. The variable's write and the register
// that may have reached Nomad are ErrMayHaveLanded.
func (d *Deployer) Restore(ctx context.Context, appID string, svc app.Service, image, object string, private map[string]bool, source BackupDestination, record func() error) error {
	items, err := d.readVariable(ctx, nomadjob.BackupVariablePath(nomadjob.BackupJobID(appID, svc.Name)))
	if err != nil {
		return err
	}
	maps.Copy(items, destinationItems(appID, svc.Name, source))
	if items, err = d.withPullCredentials(ctx, items, image, private); err != nil {
		return err
	}
	id := nomadjob.RestoreJobID(appID, svc.Name)
	if err := d.purgeJob(ctx, id); err != nil {
		return err
	}
	if err := d.writeVariableSent(ctx, nomadjob.BackupVariablePath(id), items); err != nil {
		return err
	}
	job := nomadjob.RestoreJob(appID, svc, image, object, d.settings, private)
	if err := record(); err != nil {
		return err
	}
	if _, _, err := d.nomad.Jobs().Register(job, (&api.WriteOptions{}).WithContext(ctx)); err != nil {
		return sent(d.registerError(id, err), err)
	}
	return nil
}

// RestoreStatus reads how service's restore job is doing: RunRunning until
// Nomad says it is dead, then RunSucceeded or RunFailed with the tool's last
// line. A job Nomad doesn't have is RunMissing: it is not registered yet, or
// Nomad has forgotten it.
func (d *Deployer) RestoreStatus(ctx context.Context, appID, service string) (status, message string, err error) {
	ctx, done := limitRead(ctx)
	defer done()
	id := nomadjob.RestoreJobID(appID, service)
	job, _, err := d.nomad.Jobs().Info(id, (&api.QueryOptions{}).WithContext(ctx))
	if statusOf(err) == http.StatusNotFound {
		return RunMissing, "Nomad has no record of this restore", nil
	}
	if err != nil {
		return "", "", d.callError("read job "+id, err)
	}
	if job.Status == nil || *job.Status != "dead" {
		return RunRunning, "", nil
	}
	o, err := d.batchOutcome(ctx, id, "restore")
	if err != nil {
		return "", "", err
	}
	return o.status, o.message, nil
}
