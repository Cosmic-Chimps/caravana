package deploy

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
// The input of the four steps that read it ends with a line of its own
// (nomadjob.OpenSearchInput), which tells a script that got its input from one
// that was started without it. The four steps that keep a result file are also
// told which try they are (nomadjob.OpenSearchTryArg), so that what a try wrote
// there is never read as the answer of another (runStepAgain).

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
// "Deviations (review)"). There is no result file at this point (the work
// directory doesn't exist yet), so the user's marker on the standard output is
// the proof that the script ran (runStepAgain); the script is idempotent and
// lingers a second after its marker.
func (d *Deployer) OpenSearchPrepare(ctx context.Context, copyID string, svc app.Service) (string, error) {
	if _, _, _, err := openSearchRepository(svc); err != nil {
		return "", err
	}
	cmd := nomadjob.OpenSearchCommand(nomadjob.OpenSearchPrepareScript, svc.Backup.Repository)
	out, err := d.runStepAgain(ctx, copyID, svc.Name, "prepare", cmd, "", nil, "",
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
	out, err := d.runStepAgain(ctx, copyID, app.UploadTaskName, "clean", cmd, "", nil, "",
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
	out, err := d.runStepAgain(ctx, copyID, svc.Name, "snapshot", cmd, nomadjob.OpenSearchInput(stdin), login.secrets(),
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
// credentials, which is when it has done nothing (runStepAgain).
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
	out, err := d.runStepAgain(ctx, copyID, app.UploadTaskName, "upload", cmd, nomadjob.OpenSearchInput(stdin), destSecrets(&dest),
		nomadjob.OpenSearchResultFile(request, "upload"), hasObject)
	if err != nil {
		return out, err
	}
	if out.Object == "" {
		return out, &SQLiteError{Message: "upload: the object of the backup is unreadable"}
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
	out, err := d.runStepAgain(ctx, copyID, app.UploadTaskName, "download", cmd, nomadjob.OpenSearchInput(stdin), destSecrets(&dest),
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
	out, err := d.runStepAgain(ctx, copyID, svc.Name, "restore", cmd, nomadjob.OpenSearchInput(stdin), login.secrets(),
		nomadjob.OpenSearchResultFile(request, "restore"), hasIndices)
	if err == nil && !out.IndicesRead {
		// An answer with another marker but not this one: never a success.
		return out, &SQLiteError{Message: "restore: the number of indices is unreadable"}
	}
	return out, err
}

// execNoAnswer is why a step that exited 0 with nothing to show for it is
// refused; noAnswerError words the errors with it.
const execNoAnswer = "Nomad reported the command ended before it gave any output or result"

// noAnswerError is the error of a step that Nomad answered, tries times, with
// no sign that its script ran or got its input.
func noAnswerError(step string, tries int) error {
	if tries == 1 {
		return &SQLiteError{Message: step + ": no answer from the container after 1 try (" + execNoAnswer + ")"}
	}
	return &SQLiteError{Message: fmt.Sprintf("%s: no answer from the container after %d tries (%s)", step, tries, execNoAnswer)}
}

// runStepAgain runs one step in task of the copy and returns the output that
// proves the script ran: has says whether an output holds what the step reports.
// Nomad's Docker driver inspects an exec right after attaching to it, and before
// the process has started Docker says it isn't running with exit code 0, so
// Nomad answers "exit 0", with no output, and closes the streams. The command is
// not stopped: it goes on running in the container with its output lost (lab,
// 2026-12-05: a snapshot answered early had run, and a second run failed because
// the snapshot was already there), and sometimes without its standard input (lab,
// 2026-12-06: a download answered early ran without the destination's credentials
// and failed for the lack of them). An exit 0 alone proves nothing, so an answer
// without the proof is handled by what the step leaves behind:
//   - prepare and clean (file is "") are quick and idempotent: they are run
//     again after the next of Timing.UnansweredWaits;
//   - snapshot, restore, upload and download (file is their result file) mark
//     their start there, so followStep watches the file and never runs them twice
//     at once. Each try gets its number as the command's last argument
//     (nomadjob.OpenSearchTryArg, 1, 2, ...) and its script tags its marks with
//     it, so a mark of an earlier try, left in the file, is never read as the
//     current try's. A script that never marked its start, or that marked that
//     its input never arrived (nomadjob.OpenSearchInputEnd was missing; it
//     changed nothing), did nothing and is run again, up to one more than the
//     number of UnansweredWaits tries, and then the step fails with
//     noAnswerError. A script that exits with that reason as its error is the
//     same case, answered normally.
//
// Any other outcome is as it is: an answer with markers that aren't the proof is
// returned for the caller to word, a script that started is followed until it
// ends, and a step that failed (a *SQLiteError from its exit status or time, a
// copy that is gone, Nomad refusing) is returned at once and never run again.
// A context that ends during a wait ends the step with its error. stdin is a
// string so that each try can send it again; cmd is the command without its try
// number, which runStepAgain adds when file is set.
func (d *Deployer) runStepAgain(ctx context.Context, copyID, task, step string, cmd []string, stdin string, secrets []string,
	file string, has func(nomadjob.SQLiteOutput) bool) (nomadjob.SQLiteOutput, error) {
	waits := d.Timing.withDefaults().UnansweredWaits
	for tries := 1; ; tries++ {
		run := cmd
		if file != "" {
			run = append(slices.Clone(cmd), nomadjob.OpenSearchTryArg(tries))
		}
		out, err := d.runStep(ctx, copyID, task, step, run, strings.NewReader(stdin), secrets)
		waited := false // followStep waits for its window itself
		switch {
		case isNoInput(step, err):
			// The script said so itself.
		case err != nil:
			return out, err
		default:
			if file != "" {
				if out, err = d.sqliteResult(ctx, copyID, file, out, has); err != nil {
					return out, err
				}
			}
			if has(out) {
				return out, nil
			}
			if out.HasMarker() {
				return out, nil
			}
			if file != "" {
				var started bool
				out, started, err = d.followStep(ctx, copyID, step, file, tries, has, secrets)
				if started || err != nil {
					return out, err
				}
				waited = out.NoInputTry != tries
			}
		}
		if tries > len(waits) {
			return nomadjob.SQLiteOutput{}, noAnswerError(step, tries)
		}
		if !waited && !sleep(ctx, waits[tries-1]) {
			return nomadjob.SQLiteOutput{}, ctx.Err()
		}
	}
}

// isNoInput says whether err is a script's own "<step>: the command's input did
// not arrive", the exit of one that never got its standard input
// (nomadjob.OpenSearchNoInputReason).
func isNoInput(step string, err error) bool {
	var failed *SQLiteError
	return errors.As(err, &failed) && failed.Message == step+": "+nomadjob.OpenSearchNoInputReason
}

// followStep watches the result file of a step Nomad answered early, whose
// script may still be running, every Timing.PollGap. It returns the file's
// output once has says the script finished, an error worded as runStep words it
// when the file says the script failed or the context ends (a deadline is
// "timed out"), and started false, without waiting any longer, when the file
// says the script never got its input (the output then has NoInputTry set), or
// when the script marked no start within the sum of Timing.UnansweredWaits: it
// never ran. A script that marked its start is watched until the context ends.
// Only the marks of the try numbered try count as started or without input: the
// file may hold those of earlier tries. A file that can't be read is an error.
func (d *Deployer) followStep(ctx context.Context, copyID, step, file string, try int, has func(nomadjob.SQLiteOutput) bool,
	secrets []string) (out nomadjob.SQLiteOutput, started bool, err error) {
	timing := d.Timing.withDefaults()
	var window time.Duration
	for _, wait := range timing.UnansweredWaits {
		window += wait
	}
	giveUp := time.Now().Add(window)
	for {
		text, found, err := d.readCopyFile(ctx, copyID, file)
		if ctx.Err() != nil {
			return nomadjob.SQLiteOutput{}, started, contextEnded(step, ctx.Err())
		}
		if err != nil {
			return nomadjob.SQLiteOutput{}, started, err
		}
		if found {
			out := nomadjob.ParseSQLiteOutput(text)
			switch {
			case has(out):
				return out, true, nil
			case out.Failed != "":
				return out, true, &SQLiteError{Message: stepReason(step, out.Failed, 1, secrets)}
			case out.NoInputTry == try:
				return out, false, nil
			case out.StartedTry == try:
				started = true
			}
		}
		if !started && !time.Now().Before(giveUp) {
			return nomadjob.SQLiteOutput{}, false, nil
		}
		if !sleep(ctx, timing.PollGap) {
			return nomadjob.SQLiteOutput{}, started, contextEnded(step, ctx.Err())
		}
	}
}

// contextEnded is the error of a step whose context ended: its deadline is
// "timed out", as runStep says of a script that ran out of time.
func contextEnded(step string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &SQLiteError{Message: step + ": timed out"}
	}
	return err
}
