package deploy

import (
	"context"
	"fmt"
	"strings"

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
// The input of the four steps that read it ends with a line of its own
// (nomadjob.StepInput), which tells a script that got its input from one
// that was started without it. Every step keeps a result file and is told which
// try it is (nomadjob.StepTryArg), so that what a try wrote there is never read
// as the answer of another. runStepAgain, which does this for the sqlite engine
// too, is in steprun.go.

// OpenSearchLogin is the account the snapshot and restore calls log in with.
// Both empty means no login: a cluster with its security plugin off.
type OpenSearchLogin struct {
	User, Password string
}

// lines is the standard input of the snapshot and restore scripts, before the
// end line: one "OPENSEARCH_USER=" and one "OPENSEARCH_PASSWORD=" line, or nothing
// for no login. A value with a line break would end its line early, so it is refused,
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
// "Deviations (review)"). Its result file is beside the work directory, which
// doesn't exist yet (nomadjob.OpenSearchStepResultPath); the script is
// idempotent, and runStepAgain follows the file as it does for every step.
func (d *Deployer) OpenSearchPrepare(ctx context.Context, copyID string, svc app.Service, request string) (string, error) {
	if _, _, _, err := openSearchRepository(svc); err != nil {
		return "", err
	}
	cmd := nomadjob.OpenSearchCommand(nomadjob.OpenSearchPrepareScript, svc.Backup.Repository,
		nomadjob.OpenSearchStepResultPath(request, "prepare"))
	out, err := d.runStepAgain(ctx, copyID, svc.Name, "prepare", cmd, "", nil,
		nomadjob.OpenSearchStepResultFile(request, "prepare"),
		func(out nomadjob.SQLiteOutput) bool { return out.Owner != "" })
	if err == nil && out.Owner == "" {
		// An answer with another marker but not this one: never a success.
		return "", &SQLiteError{Message: "prepare: the service's user could not be read"}
	}
	return out.Owner, err
}

// OpenSearchClean empties the "caravana-*" folders earlier runs left in the
// snapshot repository, in the copy's caravana-upload task, and gives the work
// directory to owner, the user OpenSearchPrepare reported. fresh is the first
// clean of a run, which also empties the work directory of its result files and
// removes the step result files of earlier runs; the last clean of a restore
// passes false so the results stay readable. The two cleans of a run have result
// files of their own, and the script's marker is the proof that it ran
// (runStepAgain).
func (d *Deployer) OpenSearchClean(ctx context.Context, copyID string, svc app.Service, request, owner string, fresh bool) error {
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
	result := nomadjob.OpenSearchStepResultPath(request, "clean-"+mode)
	file := nomadjob.OpenSearchStepResultFile(request, "clean-"+mode)
	cmd := nomadjob.OpenSearchCommand(nomadjob.OpenSearchCleanScript, nomadjob.OpenSearchRepositoryDir(vol.Name, in), nomadjob.OpenSearchWorkDir, mode, owner, result)
	out, err := d.runStepAgain(ctx, copyID, app.UploadTaskName, "clean", cmd, "", nil, file,
		func(out nomadjob.SQLiteOutput) bool { return out.Cleaned })
	if err == nil && !out.Cleaned {
		// An answer with another marker but not this one: never a success.
		return &SQLiteError{Message: "clean: the command gave no sign that it ran"}
	}
	return err
}

// OpenSearchSnapshot takes the snapshot of the run named request, timestamped ts,
// in the service's own task: every index whose name doesn't start with a dot,
// into <repository>/caravana-<request>. The output has the number of indices,
// which the script's marker gives on its standard output and in its result file
// (0 is an answer too); a run with neither is followed in its result file, and run
// again only when it never started or never got its input (runStepAgain).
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
	out, err := d.runStepAgain(ctx, copyID, svc.Name, "snapshot", cmd, nomadjob.StepInput(stdin), login.secrets(),
		nomadjob.OpenSearchResultFile(request, "snapshot"), hasIndices)
	if err == nil && !out.IndicesRead {
		// An answer with another marker but not this one: never a success.
		return out, &SQLiteError{Message: "snapshot: the number of indices is unreadable"}
	}
	return out, err
}

// OpenSearchUpload tars the run's snapshot folder and uploads it to the
// destination as <backup path>/<ts>.opensearch.tar.gz, in the copy's
// caravana-upload task, then deletes the oldest backups beyond keep, as
// SQLiteUpload does (pinned keeps the pinned ones). The output has the object,
// its size, what retention deleted and its warning. The folder is removed
// when the upload ends, whatever the outcome. It moves data, so it is run
// again only when the script never started or never got its destination's
// credentials, which is when it has done nothing (runStepAgain). An upload is
// read only once the script printed its done line, after retention
// (nomadjob.OpenSearchUploadScript): an answer with the object but no done line
// is refused, never taken for a finished upload.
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
	out, err := d.runStepAgain(ctx, copyID, app.UploadTaskName, "upload", cmd, nomadjob.StepInput(stdin), destSecrets(&dest),
		nomadjob.OpenSearchResultFile(request, "upload"), hasUploaded)
	if err != nil {
		return out, err
	}
	if out.Object == "" {
		return out, &SQLiteError{Message: "upload: the object of the backup is unreadable"}
	}
	if !out.Uploaded {
		// The object line comes before retention: without the done line the run
		// may not have ended, and its expired lines would be lost.
		return out, &SQLiteError{Message: "upload: the command gave no sign that it ended"}
	}
	return out, nil
}

// OpenSearchDownload downloads the backup at object (its key in the
// destination, as OpenSearchUpload reported it) in the copy's caravana-upload
// task and extracts it to <repository>/caravana-<request>, which must hold a
// snapshot and is given to owner. The output has the number of files. It is run
// again as OpenSearchUpload is.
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
	out, err := d.runStepAgain(ctx, copyID, app.UploadTaskName, "download", cmd, nomadjob.StepInput(stdin), destSecrets(&dest),
		nomadjob.OpenSearchResultFile(request, "download"), hasFiles)
	if err != nil {
		return out, err
	}
	if out.Files <= 0 {
		return out, &SQLiteError{Message: "download: the number of files extracted is unreadable"}
	}
	return out, nil
}

// OpenSearchRestore restores the snapshot in <repository>/caravana-<request>
// into the running cluster, in the service's own task: the snapshot's indices
// are closed where they exist, restored, and opened. The output has the number
// of indices, read and followed as OpenSearchSnapshot's is.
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
	out, err := d.runStepAgain(ctx, copyID, svc.Name, "restore", cmd, nomadjob.StepInput(stdin), login.secrets(),
		nomadjob.OpenSearchResultFile(request, "restore"), hasIndices)
	if err == nil && !out.IndicesRead {
		// An answer with another marker but not this one: never a success.
		return out, &SQLiteError{Message: "restore: the number of indices is unreadable"}
	}
	return out, err
}
