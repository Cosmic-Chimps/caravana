package deploy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// Backups (feature 010). The job shapes are in nomadjob; this file registers
// them, writes the variables they read, and reads what their runs did.

// BackupCredentials are what a dump logs in with. Database is Postgres's only:
// the MySQL and MongoDB dumps take every database the login sees.
type BackupCredentials struct {
	User, Password, Database string
}

// items are the variable items that carry the credentials into the backup and
// restore jobs: Postgres' own PG* names, DB_USER and DB_PASSWORD for the others
// (the engines' scripts read them, feature 046).
func (c BackupCredentials) items(engine string) map[string]string {
	if engine == app.BackupPostgres {
		return map[string]string{"PGUSER": c.User, "PGPASSWORD": c.Password, "PGDATABASE": c.Database}
	}
	return map[string]string{"DB_USER": c.User, "DB_PASSWORD": c.Password}
}

// BackupDestination is where backups go: an S3-compatible bucket. Name is the
// destination's name (feature 052); the jobs it feeds print it, so a run says
// where it went.
type BackupDestination struct {
	Name                                                           string
	Endpoint, Region, Bucket, Prefix, AccessKeyID, SecretAccessKey string
}

// Statuses of a backup run or a restore, as Nomad's record of the job says.
const (
	RunRunning   = "running"
	RunSucceeded = "succeeded"
	RunFailed    = "failed"
	// RunMissing is RestoreStatus' answer for a job Nomad doesn't have; no record holds it.
	RunMissing = "missing"
)

// BackupRun is one run of a backup job, as Nomad records it.
type BackupRun struct {
	JobID   string    // <job>/periodic-<ts>
	Started time.Time // from <ts>
	Status  string    // RunRunning, RunSucceeded or RunFailed
	Object  string    // bucket path of the dump, on success
	Bytes   int64
	Expired []string // dump files retention deleted, by name ("<ts>.dump", "<ts>.sql.gz", "<ts>.archive.gz")
	// Destination is the name of the destination the run uploaded to, as the
	// job's variable named it ("" for a run made before jobs said so).
	Destination string
	Message     string // why it failed
}

// DestinationSecretPath is where a new destination's secret key is kept: a
// destination's secret key lives in a Nomad Variable that its row names
// (constitution VII). The destination that existed before feature 052 keeps its
// key at "caravana/backup-destination", which migration 0042 gives as the secret
// path of "main".
func DestinationSecretPath(name string) string { return "caravana/backup-destinations/" + name }

// BackupSecret returns the secret key kept at path, or "" when none is kept.
func (d *Deployer) BackupSecret(ctx context.Context, path string) (string, error) {
	ctx, done := limitRead(ctx)
	defer done()
	v, _, err := d.nomad.Variables().Read(path, (&api.QueryOptions{}).WithContext(ctx))
	if errors.Is(err, api.ErrVariablePathNotFound) {
		return "", nil
	}
	if err != nil {
		return "", d.volumeError("read the backup destination's secret", err)
	}
	return v.Items["secretAccessKey"], nil
}

// SaveBackupSecret keeps a destination's secret key at path.
func (d *Deployer) SaveBackupSecret(ctx context.Context, path, secret string) error {
	return d.writeVariable(ctx, path, map[string]string{"secretAccessKey": secret})
}

// DeleteBackupSecret removes the secret key kept at path. One that isn't there
// is done.
func (d *Deployer) DeleteBackupSecret(ctx context.Context, path string) error {
	return d.deleteVariable(ctx, path)
}

// remoteKeys are the variable items that point rclone's remote at dest: the
// credentials and how to reach the bucket. remote is the remote's name in
// upper case, "DEST" for the jobs of a backup; the items are
// RCLONE_CONFIG_<remote>_*.
func remoteKeys(remote string, dest BackupDestination) map[string]string {
	prefix := "RCLONE_CONFIG_" + remote + "_"
	items := map[string]string{
		prefix + "TYPE":              "s3",
		prefix + "PROVIDER":          "Other",
		prefix + "ENDPOINT":          dest.Endpoint,
		prefix + "REGION":            dest.Region,
		prefix + "ACCESS_KEY_ID":     dest.AccessKeyID,
		prefix + "SECRET_ACCESS_KEY": dest.SecretAccessKey,
		prefix + "FORCE_PATH_STYLE":  "true",
		// The bucket exists: the owner made it. Without this rclone tries to
		// create it, which a key limited to one bucket (Cloudflare R2's, say)
		// may not do, and the upload fails.
		prefix + "NO_CHECK_BUCKET": "true",
	}
	if isGCS(dest.Endpoint) {
		// Google Cloud Storage rewrites the Accept-Encoding header after rclone
		// signs it, so with the provider Other every call failed with
		// SignatureDoesNotMatch (rclone issue 6670). rclone's GCS provider
		// leaves that header out of the signature; the two settings say the
		// same for any rclone that reads them.
		items[prefix+"PROVIDER"] = "GCS"
		items[prefix+"SIGN_ACCEPT_ENCODING"] = "false"
		items[prefix+"USE_ACCEPT_ENCODING_GZIP"] = "false"
	}
	return items
}

// isGCS says whether endpoint is Google Cloud Storage's S3-compatible API,
// written with or without a scheme, port or path.
func isGCS(endpoint string) bool {
	host := strings.ToLower(strings.TrimSpace(endpoint))
	if _, after, ok := strings.Cut(host, "://"); ok {
		host = after
	}
	if i := strings.IndexAny(host, "/:"); i >= 0 {
		host = host[:i]
	}
	return host == "storage.googleapis.com"
}

// destinationBase is the bucket and the owner's prefix in it, "bucket/prefix":
// where every path Caravana writes starts.
func destinationBase(dest BackupDestination) string {
	path := dest.Bucket
	if p := strings.Trim(dest.Prefix, "/"); p != "" {
		path += "/" + p
	}
	return path
}

// backupDestinationItem is the item that names the destination, which the
// upload script prints in its done line.
const backupDestinationItem = "BACKUP_DESTINATION"

// destinationItems are the variable items that point rclone at dest, for
// the dumps of one service, and name the destination.
func destinationItems(appID, service string, dest BackupDestination) map[string]string {
	items := remoteKeys("DEST", dest)
	items["BACKUP_PATH"] = destinationBase(dest) + "/" + appID + "/" + service
	if dest.Name != "" {
		items[backupDestinationItem] = dest.Name
	}
	return items
}

// SyncBackups makes a's backup jobs match its definition: for every service
// with a dump engine's backup policy, its job's variable (credentials and destination)
// and its periodic job, dumping with the service's pinned image from
// digests; every other backup job of the app is purged with its runs and its
// variable. creds and dests (the destination each service's backups go to) are
// by service name. private is the set of registry hosts
// Caravana holds credentials for (as for nomadjob.Translate): a service whose
// image is on one of them has its pull credentials added to its job's variable,
// for the dump task's docker auth block. pins lists, by service name, the
// timestamps of the pinned backups (each "<unix seconds>"), which the upload
// task's retention keeps: it is the item BACKUP_PINNED, left out when the
// service has none.
func (d *Deployer) SyncBackups(ctx context.Context, a app.App, digests map[string]string,
	creds map[string]BackupCredentials, dests map[string]BackupDestination, private map[string]bool, pins map[string][]string) error {
	want := map[string]bool{}
	for _, svc := range a.Services {
		// Only the dump engines' backups are Nomad jobs. A volume backup runs
		// inside the service's own copy (volumerun.go), so a service whose
		// engine became "volume" falls through to the purge below.
		if svc.Backup == nil || !svc.Backup.Dumps() {
			continue
		}
		id := nomadjob.BackupJobID(a.ID, svc.Name)
		want[id] = true
		items := destinationItems(a.ID, svc.Name, dests[svc.Name])
		maps.Copy(items, creds[svc.Name].items(svc.Backup.Engine))
		if len(pins[svc.Name]) > 0 {
			items[backupPinnedItem] = pinList(pins[svc.Name])
		}
		items, err := d.withPullCredentials(ctx, items, digests[svc.Name], private)
		if err != nil {
			return err
		}
		if err := d.writeVariable(ctx, nomadjob.BackupVariablePath(id), items); err != nil {
			return err
		}
		job := nomadjob.BackupJob(a.ID, svc, digests[svc.Name], d.settings, private)
		if _, _, err := d.nomad.Jobs().Register(job, (&api.WriteOptions{}).WithContext(ctx)); err != nil {
			return d.registerError(id, err)
		}
	}

	stubs, err := d.listJobs(ctx, nomadjob.AppJobPrefix(a.ID))
	if err != nil {
		return err
	}
	for _, s := range stubs {
		parent := s.ID
		if s.ParentID != "" {
			parent = s.ParentID
		}
		if strings.HasSuffix(parent, "_backup") && !want[parent] {
			if err := d.purgeJob(ctx, s.ID); err != nil {
				return err
			}
			if s.ParentID == "" {
				if err := d.deleteVariable(ctx, nomadjob.BackupVariablePath(s.ID)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// backupPinnedItem is the item of a dump engine's backup job's variable that
// lists its pinned backups' timestamps.
const backupPinnedItem = "BACKUP_PINNED"

// SetBackupPins rewrites the pin list of service's dump backup job, keeping
// every other item of its variable: stamps are the timestamps of the pinned
// backups, none removes the item. A service with no backup variable has no job
// yet (its first deploy writes the list), so there is nothing to do.
func (d *Deployer) SetBackupPins(ctx context.Context, appID, service string, stamps []string) error {
	path := nomadjob.BackupVariablePath(nomadjob.BackupJobID(appID, service))
	items, found, err := d.readVariableIfAny(ctx, path)
	if err != nil || !found {
		return err
	}
	if len(stamps) > 0 {
		items[backupPinnedItem] = pinList(stamps)
	} else {
		delete(items, backupPinnedItem)
	}
	return d.writeVariable(ctx, path, items)
}

// PointBackups points service's backups at dest, from their next run: it
// rewrites the destination items of the service's dump job variable, when it has
// one, and of its caravana-volumes variable, when that holds a destination,
// keeping every other item (the credentials, the pins, a volume run's request).
// No job changes, so nothing is deployed. A caravana-volumes variable without a
// destination belongs to a service that isn't backed up: it doesn't get the
// secret key.
func (d *Deployer) PointBackups(ctx context.Context, appID, service string, dest BackupDestination) error {
	items := destinationItems(appID, service, dest)
	for _, path := range []string{
		nomadjob.BackupVariablePath(nomadjob.BackupJobID(appID, service)),
		nomadjob.VolumeVariablePath(appID, service),
	} {
		have, found, err := d.readVariableIfAny(ctx, path)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		if _, backedUp := have["BACKUP_PATH"]; !backedUp && path == nomadjob.VolumeVariablePath(appID, service) {
			continue
		}
		merged := maps.Clone(have)
		maps.Copy(merged, items)
		if dest.Name == "" {
			delete(merged, backupDestinationItem)
		}
		if maps.Equal(have, merged) {
			continue // already pointed there: no write
		}
		if err := d.writeVariable(ctx, path, merged); err != nil {
			return err
		}
	}
	return nil
}

// splitBackupJobID reads "<app>_<service>_backup" (or _restore) back.
func splitBackupJobID(jobID string) (appID, service string, ok bool) {
	parts := strings.Split(jobID, "_")
	if len(parts) != 3 || (parts[2] != "backup" && parts[2] != "restore") {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// ForceBackup starts a run of service's backup job now and returns the
// run's job ID.
func (d *Deployer) ForceBackup(ctx context.Context, appID, service string) (string, error) {
	ctx, done := limitWrite(ctx)
	defer done()
	id := nomadjob.BackupJobID(appID, service)
	evalID, _, err := d.nomad.Jobs().PeriodicForce(id, (&api.WriteOptions{}).WithContext(ctx))
	if err != nil {
		return "", sent(d.volumeError("start a backup of "+appID+"/"+service, err), err)
	}
	eval, _, err := d.nomad.Evaluations().Info(evalID, (&api.QueryOptions{}).WithContext(ctx))
	if err != nil {
		// The run has started by now, whatever this read says.
		return "", Mark(d.callError("read the backup's evaluation", err), ErrMayHaveLanded)
	}
	return eval.JobID, nil
}

// BackupRuns returns the runs of service's backup job that Nomad still
// remembers, with the outcome of the finished ones.
func (d *Deployer) BackupRuns(ctx context.Context, appID, service string) ([]BackupRun, error) {
	ctx, done := limitRead(ctx)
	defer done()
	stubs, err := d.listJobs(ctx, nomadjob.BackupJobID(appID, service)+"/periodic-")
	if err != nil {
		return nil, err
	}
	var out []BackupRun
	for _, s := range stubs {
		ts, err := strconv.ParseInt(s.ID[strings.LastIndex(s.ID, "-")+1:], 10, 64)
		if err != nil {
			continue
		}
		run := BackupRun{JobID: s.ID, Started: time.Unix(ts, 0).UTC(), Status: RunRunning}
		if s.Status == "dead" {
			outcome, err := d.batchOutcome(ctx, s.ID, "upload")
			if err != nil {
				return nil, err
			}
			run.Status, run.Message = outcome.status, outcome.message
			for _, line := range outcome.stdout {
				switch {
				case strings.HasPrefix(line, nomadjob.BackupDoneMarker+" "):
					for _, field := range strings.Fields(line)[1:] {
						k, v, _ := strings.Cut(field, "=")
						switch k {
						case "key":
							run.Object = v
						case "bytes":
							run.Bytes, _ = strconv.ParseInt(v, 10, 64)
						case "dest":
							run.Destination = v
						}
					}
				case strings.HasPrefix(line, nomadjob.BackupExpiredMarker+" "):
					run.Expired = append(run.Expired, strings.TrimSpace(strings.TrimPrefix(line, nomadjob.BackupExpiredMarker)))
				}
			}
		}
		out = append(out, run)
	}
	return out, nil
}

// outcome is how a finished batch job ended.
type outcome struct {
	status  string
	message string
	stdout  []string // the main task's output, on success
}

// batchOutcome reads how a dead batch job ended: its copy complete means it
// succeeded (mainTask's stdout is kept); failed means the message is the
// last line the failed task wrote to stderr, else its last event.
func (d *Deployer) batchOutcome(ctx context.Context, jobID, mainTask string) (outcome, error) {
	allocs, _, err := d.nomad.Jobs().Allocations(jobID, true, (&api.QueryOptions{}).WithContext(ctx))
	if err != nil {
		return outcome{}, d.callError("read the copies of "+jobID, err)
	}
	if len(allocs) == 0 {
		return outcome{status: RunFailed, message: "Nomad has no copy of this run: it never started"}, nil
	}
	a := allocs[0]
	if a.ClientStatus == "complete" {
		lines, err := d.taskOutput(ctx, a.ID, mainTask, LogStdout)
		return outcome{status: RunSucceeded, stdout: lines}, err
	}
	for name, st := range a.TaskStates {
		if st == nil || !st.Failed {
			continue
		}
		lines, err := d.taskOutput(ctx, a.ID, name, LogStderr)
		if err != nil {
			return outcome{}, err
		}
		for i := len(lines) - 1; i >= 0; i-- {
			if l := strings.TrimSpace(lines[i]); l != "" && !strings.Contains(l, "rclone.conf\" not found") {
				return outcome{status: RunFailed, message: name + ": " + l}, nil
			}
		}
		if n := len(st.Events); n > 0 {
			return outcome{status: RunFailed, message: name + ": " + st.Events[n-1].DisplayMessage}, nil
		}
		return outcome{status: RunFailed, message: name + " failed"}, nil
	}
	return outcome{status: RunFailed, message: "the run's copy ended " + a.ClientStatus + ": " + a.ClientDescription}, nil
}

// taskOutput is the last 16 KiB of one task's stream, as lines.
func (d *Deployer) taskOutput(ctx context.Context, copyID, task string, stream LogStream) ([]string, error) {
	lines := make(chan LogLine, 64)
	errCh := make(chan error, 1)
	go func() {
		errCh <- d.Logs(ctx, copyID, task, stream, 16<<10, false, lines)
		close(lines)
	}()
	var out []string
	for l := range lines {
		out = append(out, l.Text)
	}
	return out, <-errCh
}

// DeleteAppJobs purges every job of appID other than its own (backup jobs,
// their runs, restore jobs; purging a periodic job leaves its runs, so each
// goes by name), and deletes their variables and the app's list of its own
// names (nomadjob.NamesVariablePath).
func (d *Deployer) DeleteAppJobs(ctx context.Context, appID string) error {
	stubs, err := d.listJobs(ctx, nomadjob.AppJobPrefix(appID))
	if err != nil {
		return err
	}
	for _, s := range stubs {
		if err := d.purgeJob(ctx, s.ID); err != nil {
			return err
		}
	}
	metas, _, err := d.nomad.Variables().PrefixList("nomad/jobs/"+nomadjob.AppJobPrefix(appID), (&api.QueryOptions{}).WithContext(ctx))
	if err != nil {
		return d.volumeError("list the variables of "+appID+"'s jobs", err)
	}
	for _, m := range metas {
		if err := d.deleteVariable(ctx, m.Path); err != nil {
			return err
		}
	}
	return d.deleteVariable(ctx, nomadjob.NamesVariablePath(appID))
}

// listJobs lists the jobs whose IDs start with prefix.
func (d *Deployer) listJobs(ctx context.Context, prefix string) ([]*api.JobListStub, error) {
	stubs, _, err := d.nomad.Jobs().List((&api.QueryOptions{Prefix: prefix}).WithContext(ctx))
	if err != nil {
		return nil, d.callError("list jobs "+prefix+"*", err)
	}
	var out []*api.JobListStub
	for _, s := range stubs {
		if strings.HasPrefix(s.ID, prefix) {
			out = append(out, s)
		}
	}
	return out, nil
}

// purgeJob stops and erases one job; one Nomad no longer has is done.
func (d *Deployer) purgeJob(ctx context.Context, jobID string) error {
	ctx, done := limitWrite(ctx)
	defer done()
	_, _, err := d.nomad.Jobs().Deregister(jobID, true, (&api.WriteOptions{}).WithContext(ctx))
	if err != nil && statusOf(err) != http.StatusNotFound {
		return d.callError("purge job "+jobID, err)
	}
	return nil
}

func (d *Deployer) readVariable(ctx context.Context, path string) (map[string]string, error) {
	ctx, done := limitRead(ctx)
	defer done()
	v, _, err := d.nomad.Variables().Read(path, (&api.QueryOptions{}).WithContext(ctx))
	if errors.Is(err, api.ErrVariablePathNotFound) {
		return nil, fmt.Errorf("%w: variable %s is gone", ErrNomadRejected, path)
	}
	if err != nil {
		return nil, d.volumeError("read "+path, err)
	}
	return v.Items, nil
}

func (d *Deployer) writeVariable(ctx context.Context, path string, items map[string]string) error {
	if err := d.putVariable(ctx, path, items); err != nil {
		return d.volumeError("write "+path, err)
	}
	return nil
}

// writeVariableSent is writeVariable for a write whose caller must know whether Nomad may have taken it
// (ErrMayHaveLanded).
func (d *Deployer) writeVariableSent(ctx context.Context, path string, items map[string]string) error {
	if err := d.putVariable(ctx, path, items); err != nil {
		return sent(d.volumeError("write "+path, err), err)
	}
	return nil
}

// putVariable writes a variable and returns the client's own error.
func (d *Deployer) putVariable(ctx context.Context, path string, items map[string]string) error {
	ctx, done := limitWrite(ctx)
	defer done()
	_, _, err := d.nomad.Variables().Create(&api.Variable{Path: path, Items: items}, (&api.WriteOptions{}).WithContext(ctx))
	return err
}

func (d *Deployer) deleteVariable(ctx context.Context, path string) error {
	ctx, done := limitWrite(ctx)
	defer done()
	if _, err := d.nomad.Variables().Delete(path, (&api.WriteOptions{}).WithContext(ctx)); err != nil && statusOf(err) != http.StatusNotFound {
		return d.volumeError("delete "+path, err)
	}
	return nil
}
