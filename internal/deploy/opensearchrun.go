package deploy

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// OpenSearch runs (feature 061). A service with an opensearch backup has the
// idle caravana-upload sidecar in its copy, with the snapshot folder's volume.
// This file runs the scripts of package nomadjob with Nomad's alloc exec, one
// function per step, as sqliterun.go does for sqlite: the API calls in the
// service's own task, the folder's cleaning, archiving and extracting in the
// sidecar. The service is never stopped or restarted. Package service decides
// when, holds the app's lock and records the outcome.
//
// The destination's credentials and the cluster's login travel on the command's
// standard input and nowhere else. Neither is in any error text this file makes.

// OpenSearchLogin is the account the snapshot and restore calls log in with.
// Both empty means no login: a cluster with its security plugin off.
type OpenSearchLogin struct {
	User, Password string
}

// lines is the standard input of the snapshot and restore scripts: one
// "OPENSEARCH_USER=" and one "OPENSEARCH_PASSWORD=" line, or nothing for no
// login. A value with a line break would end its line early, so it is refused,
// without saying what the value was.
func (l OpenSearchLogin) lines() (string, error) {
	if l.User == "" && l.Password == "" {
		return "", nil
	}
	if strings.ContainsAny(l.User+l.Password, "\r\n") {
		return "", fmt.Errorf("the OpenSearch login has a line break; fix it in the service's environment or secrets")
	}
	return "OPENSEARCH_USER=" + l.User + "\nOPENSEARCH_PASSWORD=" + l.Password + "\n", nil
}

// secrets are the login's values that must stay out of error text.
func (l OpenSearchLogin) secrets() []string {
	var out []string
	if l.Password != "" {
		out = append(out, l.Password)
	}
	return out
}

// openSearchRepository finds where the snapshot folder of svc is and the
// service's port, or says why the service can't be backed up this way.
func openSearchRepository(svc app.Service) (volume app.Volume, inVolume string, port int, err error) {
	vol, in, ok := svc.OpenSearchRepository()
	if !ok || len(svc.Ports) == 0 {
		return app.Volume{}, "", 0, fmt.Errorf("service %s has no opensearch snapshot folder and port to back up", svc.Name)
	}
	return vol, in, svc.Ports[0].ContainerPort, nil
}

// OpenSearchPrepare makes the snapshot repository folder in the service's own
// task, as the cluster's own user, and returns that user as "uid:gid" (digits
// only). The steps that run as root in caravana-upload give what they make to
// it, so no folder on the volume is world-writable (feature 061, plan
// "Deviations (review)"). There is no result file at this point (the work
// directory doesn't exist yet), so the user's marker on the standard output is
// the proof that the script ran (runStepAgain); the script is idempotent and
// lingers a second after its marker.
func (d *Deployer) OpenSearchPrepare(ctx context.Context, copyID string, svc app.Service) (string, error) {
	if _, _, _, err := openSearchRepository(svc); err != nil {
		return "", err
	}
	cmd := nomadjob.OpenSearchCommand(nomadjob.OpenSearchPrepareScript, svc.Backup.Repository)
	out, err := d.runStepAgain(ctx, copyID, svc.Name, "prepare", cmd, "", nil,
		func(_ context.Context, out nomadjob.SQLiteOutput) (nomadjob.SQLiteOutput, bool, error) {
			return out, out.Owner != "", nil
		})
	return out.Owner, err
}

// OpenSearchClean empties the "caravana-*" folders earlier runs left in the
// snapshot repository, in the copy's caravana-upload task, and gives the work
// directory to owner, the user OpenSearchPrepare reported. fresh is the first
// clean of a run, which also empties the work directory of its result files;
// the last clean of a restore passes false so the results stay readable. The
// script prints a marker as its last act, which is the proof that it ran
// (runStepAgain).
func (d *Deployer) OpenSearchClean(ctx context.Context, copyID string, svc app.Service, owner string, fresh bool) error {
	if !nomadjob.ValidOwner(owner) {
		return &SQLiteError{Message: "clean: the service's user is not usable"}
	}
	vol, in, _, err := openSearchRepository(svc)
	if err != nil {
		return err
	}
	mode := "keep"
	if fresh {
		mode = "fresh"
	}
	cmd := nomadjob.OpenSearchCommand(nomadjob.OpenSearchCleanScript, nomadjob.OpenSearchRepositoryDir(vol.Name, in), nomadjob.OpenSearchWorkDir, mode, owner)
	_, err = d.runStepAgain(ctx, copyID, app.UploadTaskName, "clean", cmd, "", nil,
		func(_ context.Context, out nomadjob.SQLiteOutput) (nomadjob.SQLiteOutput, bool, error) {
			return out, out.Cleaned, nil
		})
	return err
}

// OpenSearchSnapshot takes the snapshot of the run named request, timestamped ts,
// in the service's own task: every index whose name doesn't start with a dot,
// into <repository>/caravana-<request>. The output has the number of indices,
// which the script's marker gives on its standard output and in its result file
// (0 is an answer too); a run with neither is asked again (runStepAgain).
func (d *Deployer) OpenSearchSnapshot(ctx context.Context, copyID string, svc app.Service, request, ts string, login OpenSearchLogin) (nomadjob.SQLiteOutput, error) {
	_, _, port, err := openSearchRepository(svc)
	if err != nil {
		return nomadjob.SQLiteOutput{}, err
	}
	stdin, err := login.lines()
	if err != nil {
		return nomadjob.SQLiteOutput{}, err
	}
	cmd := nomadjob.OpenSearchCommand(nomadjob.OpenSearchSnapshotScript, svc.Backup.Repository, request, ts, fmt.Sprint(port), seconds(ctx),
		nomadjob.OpenSearchResultPath(request, "snapshot"))
	return d.runStepAgain(ctx, copyID, svc.Name, "snapshot", cmd, stdin, login.secrets(),
		d.indicesAnswer(copyID, nomadjob.OpenSearchResultFile(request, "snapshot")))
}

// OpenSearchUpload tars the run's snapshot folder and uploads it to the
// destination as <backup path>/<ts>.opensearch.tar.gz, in the copy's
// caravana-upload task, then deletes the oldest backups beyond keep, as
// SQLiteUpload does (pinned keeps the pinned ones). The output has the object,
// its size, what retention deleted and its warning. The folder is removed
// whatever the outcome. It isn't asked again, since it moves data: an exit 0
// with no marker anywhere is the error noAnswerError words (see runStepAgain
// for why).
func (d *Deployer) OpenSearchUpload(ctx context.Context, copyID, request, appID string, svc app.Service,
	dest BackupDestination, ts string, keep int, pinned []string) (nomadjob.SQLiteOutput, error) {
	vol, in, _, err := openSearchRepository(svc)
	if err != nil {
		return nomadjob.SQLiteOutput{}, err
	}
	stdin, err := destinationLines(dest)
	if err != nil {
		return nomadjob.SQLiteOutput{}, err
	}
	folder := nomadjob.OpenSearchRepositoryDir(vol.Name, in) + "/" + nomadjob.OpenSearchFolderName(request)
	cmd := nomadjob.OpenSearchCommand(nomadjob.OpenSearchUploadScript,
		folder, destinationItems(appID, svc.Name, dest)["BACKUP_PATH"], ts, keepArg(keep), seconds(ctx), pinList(pinned),
		nomadjob.OpenSearchResultPath(request, "upload"))
	out, err := d.runStep(ctx, copyID, app.UploadTaskName, "upload", cmd, strings.NewReader(stdin), destSecrets(&dest))
	if err != nil {
		return out, err
	}
	out, err = d.sqliteResult(ctx, copyID, nomadjob.OpenSearchResultFile(request, "upload"), out, hasObject)
	if err != nil {
		return out, err
	}
	if out.Object == "" {
		if !out.HasMarker() {
			return out, noAnswerError("upload", 0)
		}
		return out, &SQLiteError{Message: "upload: the object of the backup is unreadable"}
	}
	return out, nil
}

// OpenSearchDownload downloads the backup at object (its key in the
// destination, as OpenSearchUpload reported it) in the copy's caravana-upload
// task and extracts it to <repository>/caravana-<request>, which must hold a
// snapshot and is given to owner. The output has the number of files. It isn't
// asked again, as OpenSearchUpload isn't.
func (d *Deployer) OpenSearchDownload(ctx context.Context, copyID, request, object string, svc app.Service, dest BackupDestination, owner string) (nomadjob.SQLiteOutput, error) {
	if !nomadjob.ValidOwner(owner) {
		return nomadjob.SQLiteOutput{}, &SQLiteError{Message: "download: the service's user is not usable"}
	}
	vol, in, _, err := openSearchRepository(svc)
	if err != nil {
		return nomadjob.SQLiteOutput{}, err
	}
	stdin, err := destinationLines(dest)
	if err != nil {
		return nomadjob.SQLiteOutput{}, err
	}
	folder := nomadjob.OpenSearchRepositoryDir(vol.Name, in) + "/" + nomadjob.OpenSearchFolderName(request)
	cmd := nomadjob.OpenSearchCommand(nomadjob.OpenSearchDownloadScript, object, folder, seconds(ctx),
		nomadjob.OpenSearchResultPath(request, "download"), owner)
	out, err := d.runStep(ctx, copyID, app.UploadTaskName, "download", cmd, strings.NewReader(stdin), destSecrets(&dest))
	if err != nil {
		return out, err
	}
	out, err = d.sqliteResult(ctx, copyID, nomadjob.OpenSearchResultFile(request, "download"), out, hasFiles)
	if err != nil {
		return out, err
	}
	if out.Files <= 0 {
		if !out.HasMarker() {
			return out, noAnswerError("download", 0)
		}
		return out, &SQLiteError{Message: "download: the number of files extracted is unreadable"}
	}
	return out, nil
}

// OpenSearchRestore restores the snapshot in <repository>/caravana-<request>
// into the running cluster, in the service's own task: the snapshot's indices
// are closed where they exist, restored, and opened. The output has the number
// of indices, read and asked again as OpenSearchSnapshot's is.
func (d *Deployer) OpenSearchRestore(ctx context.Context, copyID string, svc app.Service, request string, login OpenSearchLogin) (nomadjob.SQLiteOutput, error) {
	_, _, port, err := openSearchRepository(svc)
	if err != nil {
		return nomadjob.SQLiteOutput{}, err
	}
	stdin, err := login.lines()
	if err != nil {
		return nomadjob.SQLiteOutput{}, err
	}
	cmd := nomadjob.OpenSearchCommand(nomadjob.OpenSearchRestoreScript, svc.Backup.Repository, request, fmt.Sprint(port), seconds(ctx),
		nomadjob.OpenSearchResultPath(request, "restore"))
	return d.runStepAgain(ctx, copyID, svc.Name, "restore", cmd, stdin, login.secrets(),
		d.indicesAnswer(copyID, nomadjob.OpenSearchResultFile(request, "restore")))
}

// execNoAnswer is why a step that exited 0 with nothing to show for it is
// refused; runStepAgain and the upload and download steps word their errors
// with it.
const execNoAnswer = "Nomad reported the command ended before it gave any output or result"

// noAnswerError is the error of a step whose command Nomad answered with an
// exit 0 and no marker, after tries tries; 0 is a step that isn't asked again.
func noAnswerError(step string, tries int) error {
	switch tries {
	case 0:
		return &SQLiteError{Message: step + ": no answer from the container (" + execNoAnswer + ")"}
	case 1:
		return &SQLiteError{Message: step + ": no answer from the container after 1 try (" + execNoAnswer + ")"}
	}
	return &SQLiteError{Message: fmt.Sprintf("%s: no answer from the container after %d tries (%s)", step, tries, execNoAnswer)}
}

// runStepAgain runs a step that is safe to run again (prepare, clean, snapshot
// and restore) until its answer proves that the script ran. Nomad's Docker
// driver inspects an exec right after attaching to it, and before the process
// has started Docker says it isn't running with exit code 0, so Nomad answers
// "exit 0", with no output, and closes the streams: the script never ran, ran
// without its standard input, or was stopped part-way when Docker saw its
// connection close (lab, 2026-12-05: a restore that restored nothing was
// recorded as a success). An exit 0 alone proves nothing. The scripts are
// written so that a later try either completes the work or fails loudly: the
// snapshot reuses its timestamp, so a snapshot an earlier try finished is
// refused as already there, and the restore closes indices that may already be
// closed, then restores them again. answer says whether the output holds what the step reports and
// gives the output to return (SQLiteOutput has more than one source, see
// sqliteResult); an error of it is final.
//
// A step that failed (a *SQLiteError from its exit status or time, a copy that
// is gone, Nomad refusing) is returned at once and never asked again. An
// unanswered one waits the next of Timing.UnansweredWaits and runs again, with
// the same standard input, until they are used up: then the step fails with
// noAnswerError. A context that ends during a wait ends the step with its
// error. stdin is a string so that each try can send it again.
func (d *Deployer) runStepAgain(ctx context.Context, copyID, task, step string, cmd []string, stdin string, secrets []string,
	answer func(context.Context, nomadjob.SQLiteOutput) (nomadjob.SQLiteOutput, bool, error)) (nomadjob.SQLiteOutput, error) {
	waits := d.Timing.withDefaults().UnansweredWaits
	for tries := 1; ; tries++ {
		out, err := d.runStep(ctx, copyID, task, step, cmd, strings.NewReader(stdin), secrets)
		if err != nil {
			return out, err
		}
		out, ok, err := answer(ctx, out)
		if err != nil {
			return out, err
		}
		if ok {
			return out, nil
		}
		if tries > len(waits) {
			return nomadjob.SQLiteOutput{}, noAnswerError(step, tries)
		}
		select {
		case <-ctx.Done():
			return nomadjob.SQLiteOutput{}, ctx.Err()
		case <-time.After(waits[tries-1]):
		}
	}
}

// indicesAnswer is the answer function of snapshot and restore: the marker with
// the number of indices, from the result file the script wrote or else from its
// standard output (sqliteResult). A file that can't be read is the error when
// the standard output has no marker either.
func (d *Deployer) indicesAnswer(copyID, file string) func(context.Context, nomadjob.SQLiteOutput) (nomadjob.SQLiteOutput, bool, error) {
	return func(ctx context.Context, stdout nomadjob.SQLiteOutput) (nomadjob.SQLiteOutput, bool, error) {
		out, err := d.sqliteResult(ctx, copyID, file, stdout, hasIndices)
		return out, err == nil && hasIndices(out), err
	}
}
