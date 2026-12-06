package nomadjob

import (
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// The sqlite backup tasks (feature 029, research R1–R5). A service with a
// `sqlite` backup gets two poststart sidecars in its group, both idle until
// Caravana runs a command in them with Nomad's alloc exec:
//
//   - caravana-sqlite, the sqlite3 image, mounts the database's volume and
//     makes and checks the copies;
//   - caravana-upload, the backup image (rclone), has no volume and uploads
//     and downloads them.
//
// They share /alloc/data, where a copy waits between the two. The
// destination's credentials are never in the job: Caravana sends them on the
// standard input of each command that needs them (research R3).
//
// Like Translate, everything here is pure.

// Where the commands keep their files, as the sidecars see them.
const (
	// SQLiteWorkDir holds the copy that waits between the two sidecars. Each
	// run's first command empties it.
	SQLiteWorkDir = VolumeDataDir + "/sqlite"
)

// SQLiteCopyPath is where the copy of the run named request waits.
func SQLiteCopyPath(request string) string { return SQLiteWorkDir + "/" + request + ".db" }

// SQLiteVolumeDir is where caravana-sqlite (and caravana-volumes) see the
// volume of that name.
func SQLiteVolumeDir(volume string) string { return VolumeRoot + "/" + volume }

// SQLiteDatabasePath is the database as caravana-sqlite sees it: inVolume is
// the path inside the volume (app.Service.SQLiteFile).
func SQLiteDatabasePath(volume, inVolume string) string {
	return SQLiteVolumeDir(volume) + "/" + inVolume
}

// SQLiteStagePath is where a restore stages the checked file on the
// database's own volume, so the swap is a rename.
func SQLiteStagePath(volume, request string) string {
	return SQLiteVolumeDir(volume) + "/" + app.RestoreDir + "/" + request + ".db"
}

// SQLiteRestoreFile is the FILE of a restore-sqlite request for VolumeScript:
// the file relative to the root of the volumes, "<volume>/<path in volume>".
func SQLiteRestoreFile(volume, inVolume string) string { return volume + "/" + inVolume }

// SQLiteResultPath is where the copy, upload, download or stage script (step) of
// the run named request also writes the markers it prints, and where it marks
// its start and its failure. Nomad's exec stream can report a command's exit, or
// its end, before its output has arrived (lab, 2026-11-13), and this file is how
// Caravana reads the markers then. Each run's copy or download empties
// SQLiteWorkDir first, so a run leaves its files until the next one.
func SQLiteResultPath(request, step string) string {
	return SQLiteWorkDir + "/" + request + "." + step + ".result"
}

// SQLiteResultFile is SQLiteResultPath as Caravana reads it through the
// allocation's file system, whose paths start at the allocation directory.
func SQLiteResultFile(request, step string) string {
	return strings.TrimPrefix(SQLiteResultPath(request, step), "/")
}

// SQLiteObject is the backup's object in the destination: backupPath is the
// service's BACKUP_PATH and ts the run's unix seconds.
func SQLiteObject(backupPath, ts string) string { return backupPath + "/" + ts + ".sqlite.gz" }

// SQLiteCommand is the argv that runs script with args: /bin/sh -c <script>
// sh <args...>. The arguments are positional ($1, $2, ...), never part of a
// shell line, so no value is ever read as shell syntax.
func SQLiteCommand(script string, args ...string) []string {
	return append([]string{"/bin/sh", "-c", script, "sh"}, args...)
}

// hasSQLiteBackup reports whether svc is backed up with the sqlite engine.
func hasSQLiteBackup(svc app.Service) bool {
	return svc.Backup != nil && svc.Backup.Engine == app.BackupSQLite
}

// holdsSQLiteFile reports whether v is the volume that holds svc's sqlite
// database.
func holdsSQLiteFile(svc app.Service, v app.Volume) bool {
	held, _, ok := svc.SQLiteFile()
	return ok && held.Name == v.Name
}

// Resources and stop time of the two sidecars. Like caravana-volumes, they
// are held for the copy's whole life, so the reservations stay small; the
// ceilings are the burst a run needs (rclone's multipart buffers are the
// larger) and need memory oversubscription (feature 013).
const (
	sqliteCPUMHz       = 20
	sqliteMemoryMB     = 16
	sqliteMemoryMaxMB  = 256
	uploadCPUMHz       = 20
	uploadMemoryMB     = 32
	uploadMemoryMaxMB  = 512
	sidecarKillTimeout = time.Second
)

// IdleScript is the sidecars' command: it does nothing until Nomad stops it
// (exit 0 on the stop signal, so the group ends cleanly). It uses $VAR and
// $(...) only: Nomad interpolates ${...} in task config.
const IdleScript = `trap 'exit 0' TERM INT; while :; do sleep 3600 & wait $!; done`

// sqliteTask is the caravana-sqlite sidecar of svc, which has a sqlite backup.
// It mounts the volume that holds the database, writable: it stages restores
// there, on the database's own disk. The guard against a read-only mount is
// explicit, though app.Validate already refuses a read-only database volume.
func sqliteTask(svc app.Service, s Settings) *api.Task {
	t := &api.Task{
		Name:      app.SQLiteTaskName,
		Driver:    "docker",
		Lifecycle: &api.TaskLifecycle{Hook: "poststart", Sidecar: true},
		Config: helperSecurity(map[string]any{
			"image":      s.sqliteImage(),
			"entrypoint": []string{"/bin/sh", "-c"},
			"args":       []string{IdleScript},
		}, filesCapabilities...),
		Resources: &api.Resources{
			CPU:         new(sqliteCPUMHz),
			MemoryMB:    new(sqliteMemoryMB),
			MemoryMaxMB: new(sqliteMemoryMaxMB),
		},
		KillTimeout: new(sidecarKillTimeout),
	}
	if v, _, ok := svc.SQLiteFile(); ok {
		t.VolumeMounts = []*api.VolumeMount{{
			Volume:      new(v.Name),
			Destination: new(SQLiteVolumeDir(v.Name)),
			ReadOnly:    new(false),
		}}
	}
	return t
}

// uploadTask is the caravana-upload sidecar: the backup image, which has
// rclone, gzip and BusyBox. It has no volume, except in a service with an
// opensearch backup (feature 061): there it mounts the volume that holds the
// snapshot folder, writable, to archive a snapshot from it and to extract one
// into it.
func uploadTask(svc app.Service, s Settings) *api.Task {
	t := &api.Task{
		Name:      app.UploadTaskName,
		Driver:    "docker",
		Lifecycle: &api.TaskLifecycle{Hook: "poststart", Sidecar: true},
		Config: helperSecurity(map[string]any{
			"image":      s.backupImage(),
			"entrypoint": []string{"/bin/sh", "-c"},
			"args":       []string{IdleScript},
		}, filesCapabilities...),
		Resources: &api.Resources{
			CPU:         new(uploadCPUMHz),
			MemoryMB:    new(uploadMemoryMB),
			MemoryMaxMB: new(uploadMemoryMaxMB),
		},
		KillTimeout: new(sidecarKillTimeout),
	}
	if v, _, ok := svc.OpenSearchRepository(); ok {
		t.VolumeMounts = []*api.VolumeMount{{
			Volume:      new(v.Name),
			Destination: new(SQLiteVolumeDir(v.Name)),
			ReadOnly:    new(false),
		}}
	}
	return t
}

// The scripts below are run with SQLiteCommand. They are POSIX sh for BusyBox
// ash, use $VAR and $(...) only (never ${...}: one style for all of them, and
// the idle script is in the job, where Nomad interpolates it), and take their
// inputs as positional arguments.
//
// Each one that fails exits 1 with its reason, prefixed with the step (copy,
// check, upload, download, stage), as the last line of stderr; Caravana
// records "<step>: <reason>". Each one that succeeds prints the markers
// ParseSQLiteOutput reads.
//
// Nomad can answer an exec before its command has started, and then the output
// is lost and the standard input may never arrive (package deploy, runStepAgain).
// So the four scripts (copy, upload, download and stage) end with their result
// file (RESULT, SQLiteResultPath) and their try number (TRY, StepTryArg) as their
// last two arguments, and keep the opensearch scripts' shape: each writes
// "caravana-started <try>" to RESULT as soon as it can, also writes there the
// markers it prints and, when it fails, "caravana-failed <message>"
// (stepResultFail). The upload and download scripts also read the end line of
// their standard input (StepInputEnd) and, when it is missing, stop before they
// change anything ("caravana-no-input <try>"), so Caravana can run them again.
//
// Every call to sqlite3, gzip and rclone runs under BusyBox timeout with what
// is left of the run's limit (the last argument), so one stuck call can't
// outlast the run.

// sqliteCommon is the start of every script below: the helpers they share.
// A script sets LIMIT (the seconds of the run) and calls set_deadline.
const sqliteCommon = `
# fail <message> says why on stderr, as its last line, and stops.
fail() {
  echo "$1" >&2
  exit 1
}

# set_deadline counts LIMIT from now. A LIMIT that is no number is the default
# of half an hour.
set_deadline() {
  case "$LIMIT" in ''|*[!0-9]*|0) LIMIT=1800 ;; esac
  DEADLINE=$(($(date +%s) + LIMIT))
}

# left prints the seconds of the limit that remain, at least 1: timeout 0 would
# mean no limit at all.
left() {
  remaining=$((DEADLINE - $(date +%s)))
  [ "$remaining" -ge 1 ] || remaining=1
  echo "$remaining"
}

# why <step> <stderr file> <exit status> prints "<step>: <reason>": the last
# line of the step's stderr, or that it ran out of time.
why() {
  line=$(tail -n 1 "$2" 2>/dev/null | tr -d '\r')
  case "$3" in
    124|143) echo "$1: timed out (the limit is $LIMIT seconds)" ;;
    *) if [ -n "$line" ]; then echo "$1: $line"; else echo "$1: failed (exit status $3)"; fi ;;
  esac
}

# work_dir_of <file> prints the directory the file is in, which must be a
# real directory of its own: the script empties it.
work_dir_of() {
  dir=$(dirname "$1")
  case "$dir" in /?*) echo "$dir" ;; *) return 1 ;; esac
}

# size_of <file> prints the file's size in bytes.
size_of() {
  wc -c < "$1" | tr -d ' '
}

# say <line> prints a marker line and adds it to RESULT, when there is one.
say() {
  echo "$1"
  [ -z "$RESULT" ] || echo "$1" >> "$RESULT"
}
`

// StepInputEnd is the last line of the standard input of every script that reads
// one: the sqlite upload and download, and the opensearch snapshot, restore,
// upload and download. It is always sent (StepInput), also when there is nothing
// else to send (a cluster with no login). Nomad's exec can start a command without
// its standard input (lab, 2026-12-06: a download ran without the destination's
// credentials), and an empty input is no error by itself, so the end line is how a
// script tells an input that is complete from one that never arrived.
const StepInputEnd = "CARAVANA_INPUT_END"

// StepInput is lines, the settings a script reads from its standard input (each
// ending in a line break, or nothing), with the end line after them.
func StepInput(lines string) string { return lines + StepInputEnd + "\n" }

// StepTryArg is the try number that the steps that keep a result file take as
// their last argument: 1 for the first run of a step, 2 for the next, and so on
// (package deploy, runStepAgain). These are the sqlite copy, upload, download and
// stage and the opensearch snapshot, restore, upload and download. Their scripts
// tag their "caravana-started" and "caravana-no-input" lines with it, so a line
// left by an earlier try that ran without its input is never read as the answer of
// a later one that Nomad answered early and that is still starting.
func StepTryArg(try int) string { return strconv.Itoa(try) }

// StepNoInputReason is what a script says, after "<step>: ", when it never got its
// input. Caravana runs the step again on that sentence (package deploy).
const StepNoInputReason = "the command's input did not arrive"

// stepResultFail is what the scripts that keep a result file add to sqliteCommon
// (sqlite copy, upload, download and stage; opensearch snapshot, restore, upload
// and download): mark <line> appends a line to RESULT, ignoring a file that can't
// be written (the service's task may not be able to write it), and fail also
// leaves its message there as "caravana-failed <message>", so Caravana can read how
// a script ended when Nomad answered its exec before it ran and lost the output
// (package deploy, followStep). The message is also the last line on stderr, as
// before, and the file holds nothing more than that line: Caravana redacts it
// wherever it reads it (package deploy, stepReason).
const stepResultFail = `
# need_try <step> refuses a script whose try number (TRY, the last argument; see
# StepTryArg) is not a number: it tags the script's lines in the result file.
need_try() {
  case "$TRY" in ''|*[!0-9]*) fail "$1: the try number is not usable" ;; esac
}

# mark <line> appends a line to the result file, if it can be written.
mark() {
  [ -z "$RESULT" ] || { echo "$1" >> "$RESULT"; } 2>/dev/null || true
}

fail() {
  mark "` + stepFailedMarker + ` $1"
  echo "$1" >&2
  exit 1
}

# require_input <step> stops a script whose standard input never arrived, which
# read_destination or read_login saw by the missing end line (INPUT_END). It is
# no failure: it leaves "` + stepNoInputMarker + ` <try>" in the result file, the
# reason as the last line of stderr, and exits 1 before anything is changed, so
# Caravana can run the step again.
require_input() {
  if [ -z "$INPUT_END" ]; then
    mark "` + stepNoInputMarker + ` $TRY"
    echo "$1: ` + StepNoInputReason + `" >&2
    exit 1
  fi
}
`

// sqliteDestination reads the destination's credentials from the standard
// input: lines "RCLONE_CONFIG_DEST_<NAME>=<value>", which it exports for
// rclone. It reads nothing else and runs nothing: any other line is ignored,
// and a name with a character outside letters, digits and "_" too. It stops at
// the line StepInputEnd, which both engines send, and sets INPUT_END when it read
// it: a script calls require_input to stop when the line never arrived. After it
// the standard input is closed, so no later command reads it.
const sqliteDestination = `
read_destination() {
  INPUT_END=
  while IFS= read -r line; do
    case "$line" in
      ` + StepInputEnd + `) INPUT_END=1; break ;;
      RCLONE_CONFIG_DEST_*=*)
        name=$(printf '%s' "$line" | cut -d= -f1)
        case "$name" in *[!A-Za-z0-9_]*) continue ;; esac
        value=$(printf '%s' "$line" | cut -d= -f2-)
        export "$name=$value"
        ;;
    esac
  done
  exec < /dev/null
}
`

// SQLiteCopyScript is run in caravana-sqlite as
//
//	sh -c <script> sh <db> <db as the service sees it> <out> <seconds> <result> <try>
//
// It copies the live database to <out> with VACUUM INTO, which reads the
// database in one transaction (consistent, and in WAL mode it never blocks the
// app's writers), then checks the copy with PRAGMA quick_check. The database
// must exist first: sqlite3 would create an empty one at a missing path. It
// runs as root, which is fine: SQLite gives the -wal and -shm files it creates
// to the database file's owner. It empties <out>'s directory first, and so the
// result files that earlier runs left in it.
//
// It reads no standard input. <result> is where it marks "caravana-started <try>"
// (right after it emptied the directory, which held the earlier try's marks),
// "caravana-failed <message>" and, on success, the line it also prints:
// "caravana-sqlite-copy bytes=<n>", the copy's size.
const SQLiteCopyScript = `db=$1
shown=$2
out=$3
LIMIT=$4
RESULT=$5
TRY=$6
` + sqliteCommon + stepResultFail + `
set_deadline
[ -n "$RESULT" ] || fail "copy: the request names no result file"
need_try copy
case "$out" in ''|*\'*) fail "copy: the copy's path is not usable" ;; esac
work=$(work_dir_of "$out") || fail "copy: the copy's path is not usable"
trap 'rm -f "$out.err"' EXIT
rm -rf "$work" && mkdir -p "$work" || fail "copy: could not prepare $work"
# The directory held the earlier try's result file too, so the start is marked
# only now.
mark "` + stepStartedMarker + ` $TRY"
[ -f "$db" ] || fail "copy: there is no database file at $shown"

timeout "$(left)" sqlite3 -bail -cmd ".timeout 60000" "$db" "VACUUM INTO '$out'" > /dev/null 2> "$out.err"
status=$?
if [ "$status" -ne 0 ]; then
  rm -f "$out"
  fail "$(why copy "$out.err" "$status")"
fi

check=$(timeout "$(left)" sqlite3 -bail "$out" "PRAGMA quick_check" 2> "$out.err")
status=$?
if [ "$status" -ne 0 ]; then
  rm -f "$out"
  fail "$(why check "$out.err" "$status")"
fi
if [ "$check" != ok ]; then
  rm -f "$out"
  fail "check: the copy is damaged: $(printf '%s\n' "$check" | head -n 1)"
fi
say "` + sqliteCopyMarker + ` bytes=$(size_of "$out")"
`

// uploadRetention is the retain function the upload scripts share: it deletes
// the oldest unpinned backups beyond $keep, as the volume engine does. The
// script sets ext (the engine's object extension, ".sqlite.gz") before it calls
// retain, and has path, keep, pinned, ts, tmp, say, left and why.
const uploadRetention = `
ext_re=$(printf '%s' "$ext" | sed 's/\./\\./g')
# retain deletes the oldest unpinned backups beyond KEEP, as the volume engine does.
retain() {
  case "$keep" in ''|*[!0-9]*|0) return 0 ;; esac
  if printf '%s' "$pinned" | grep -q '[^0-9 ]'; then
    say "` + sqliteWarningMarker + ` the backup is kept, but old backups were not removed: the list of pinned backups is not valid"
    return 0
  fi
  listing=$(timeout "$(left)" rclone lsf --files-only "dest:$path/" 2> "$tmp/rclone.err")
  status=$?
  if [ "$status" -ne 0 ]; then
    say "` + sqliteWarningMarker + ` the backup is kept, but old backups were not removed: $(why listing "$tmp/rclone.err" "$status")"
    return 0
  fi
  stamps=$(printf '%s\n' "$listing" | grep -E "^[0-9]+$ext_re\$" | sed "s/$ext_re\$//" | sort -n)
  candidates=
  for n in $stamps; do
    is_pinned=
    for p in $pinned; do
      [ "$n" != "$p" ] || is_pinned=1
    done
    [ -n "$is_pinned" ] || candidates="$candidates $n"
  done
  excess=$(($(echo $candidates | wc -w) - keep))
  [ "$excess" -gt 0 ] || return 0
  for n in $(echo $candidates | tr ' ' '\n' | head -n "$excess"); do
    [ "$n" != "$ts" ] || continue
    timeout "$(left)" rclone deletefile "dest:$path/$n$ext" > /dev/null 2> "$tmp/rclone.err"
    status=$?
    if [ "$status" -ne 0 ]; then
      say "` + sqliteWarningMarker + ` the backup is kept, but old backups were not removed: $(why "removing the backup $n" "$tmp/rclone.err" "$status")"
      return 0
    fi
    say "` + BackupExpiredMarker + ` $n$ext"
  done
}
`

// SQLiteUploadScript is run in caravana-upload as
//
//	sh -c <script> sh <copy> <backup path> <ts> <keep> <seconds> <pinned> <result> <try>
//
// with the destination's credentials and the end line (StepInputEnd) on its
// standard input. It marks "caravana-started <try>" in <result> before it reads
// them, and a run that never got its end line stops there with "caravana-no-input
// <try>", having changed nothing and left the copy for the next try. <pinned> lists the
// timestamps of the pinned backups, separated by spaces, empty for none. It
// gzips the copy into "<backup path>/<ts>.sqlite.gz" in the destination (a pipe: no .gz on
// disk), with both exit codes checked (a pipeline's status is its last
// command's, and an archive cut short would otherwise upload as good), prints
// "caravana-backup key=<object> bytes=<n>", then deletes the oldest backups
// beyond <keep> and prints "caravana-expired <ts>.sqlite.gz" for each. Its last
// act is the line "caravana-upload-done", after retention, so a reader that
// follows the result file knows the run has ended.
//
// A failed upload deletes the object it started. Retention comes after the
// upload is safe, so its failure doesn't fail the run: it prints
// "caravana-warning <text>" and exits 0. Only names like <digits>.sqlite.gz
// count, so nothing else under the path is touched, and this run's backup is
// never deleted. No <keep>, or a bad one, deletes nothing. Once its input has
// arrived the copy is always removed.
//
// A pinned backup is never deleted and doesn't count against <keep>: <keep> is
// how many unpinned backups stay. A <pinned> with anything but digits and
// spaces can't be trusted: nothing is deleted and a warning says so.
const SQLiteUploadScript = `copy=$1
path=$2
ts=$3
keep=$4
LIMIT=$5
pinned=$6
RESULT=$7
TRY=$8
` + sqliteCommon + stepResultFail + sqliteDestination + `
set_deadline
[ -n "$RESULT" ] || fail "upload: the request names no result file"
tmp="$copy.work"
need_try upload
rm -f "$RESULT"
mark "` + stepStartedMarker + ` $TRY"
read_destination
require_input upload
# Only now: a run that never got its input must leave the copy for the next try.
trap 'rm -rf "$copy" "$tmp"' EXIT
case "$ts" in ''|*[!0-9]*) fail "upload: the request has no timestamp" ;; esac
[ -n "$path" ] || fail "upload: the request has no backup destination"
[ -f "$copy" ] || fail "upload: there is no copy to upload at $copy"
mkdir -p "$tmp" || fail "upload: could not prepare $tmp"
ext=.sqlite.gz
object="$path/$ts$ext"

# discard removes what the upload started. It gets its own minute: the run's
# own time may be spent.
discard() {
  timeout 60 rclone deletefile "dest:$object" > /dev/null 2>&1
  return 0
}

{
  timeout "$(left)" gzip -c "$copy" 2> "$tmp/gzip.err"
  echo $? > "$tmp/gzip.status"
} | timeout "$(left)" rclone rcat "dest:$object" 2> "$tmp/rclone.err"
uploaded=$?
zipped=$(cat "$tmp/gzip.status" 2>/dev/null)
# rclone's word comes first: when it dies, gzip fails with a broken pipe.
if [ "$uploaded" -ne 0 ]; then
  discard
  fail "$(why upload "$tmp/rclone.err" "$uploaded")"
fi
[ -n "$zipped" ] || zipped=1
if [ "$zipped" != 0 ]; then
  discard
  fail "$(why upload "$tmp/gzip.err" "$zipped")"
fi

sized=$(timeout "$(left)" rclone size --json "dest:$object" 2> "$tmp/rclone.err")
status=$?
if [ "$status" -ne 0 ]; then
  discard
  fail "$(why upload "$tmp/rclone.err" "$status")"
fi
bytes=$(printf '%s' "$sized" | sed -n 's/.*"bytes": *\([0-9][0-9]*\).*/\1/p')
if [ -z "$bytes" ]; then
  discard
  fail "upload: the size of the backup is unreadable"
fi
say "` + BackupDoneMarker + ` key=$object bytes=$bytes"

` + uploadRetention + `
retain
say "` + uploadDoneMarker + `"
exit 0
`

// SQLiteDownloadScript is run in caravana-upload as
//
//	sh -c <script> sh <object> <out> <seconds> <result> <try>
//
// with the destination's credentials and the end line (StepInputEnd) on its
// standard input. It streams the backup, gunzipped, into <out> (no .gz on disk),
// with both exit codes checked, and requires the file to start with "SQLite
// format 3". It empties <out>'s directory first, and so the result files that
// earlier runs left in it; it then marks "caravana-started <try>" in <result>,
// and a run that never got its end line stops with "caravana-no-input <try>",
// having changed nothing. On success it prints "caravana-sqlite-download
// bytes=<n>", the file's size.
const SQLiteDownloadScript = `object=$1
out=$2
LIMIT=$3
RESULT=$4
TRY=$5
` + sqliteCommon + stepResultFail + sqliteDestination + `
set_deadline
[ -n "$RESULT" ] || fail "download: the request names no result file"
need_try download
work=$(work_dir_of "$out") || fail "download: the file's path is not usable"
tmp="$out.work"
trap 'rm -rf "$tmp"' EXIT
# The directory held the earlier try's result file too, so the start is marked
# only after it was emptied.
rm -rf "$work" && mkdir -p "$work" "$tmp" || fail "download: could not prepare $work"
mark "` + stepStartedMarker + ` $TRY"
read_destination
require_input download
[ -n "$object" ] || fail "download: the request names no backup to restore"

{
  timeout "$(left)" rclone cat "dest:$object" 2> "$tmp/rclone.err"
  echo $? > "$tmp/rclone.status"
} | timeout "$(left)" gzip -dc > "$out" 2> "$tmp/gzip.err"
unzipped=$?
fetched=$(cat "$tmp/rclone.status" 2>/dev/null)
[ -n "$fetched" ] || fetched=1
# rclone's word comes first: when it dies, gzip fails on the cut-off input.
if [ "$fetched" -ne 0 ]; then
  rm -f "$out"
  fail "$(why download "$tmp/rclone.err" "$fetched")"
fi
if [ "$unzipped" -ne 0 ]; then
  rm -f "$out"
  fail "$(why download "$tmp/gzip.err" "$unzipped")"
fi
if [ "$(head -c 15 "$out")" != "SQLite format 3" ]; then
  rm -f "$out"
  fail "download: the backup is not a SQLite database"
fi
say "` + sqliteDownloadMarker + ` bytes=$(size_of "$out")"
`

// SQLiteStageScript is run in caravana-sqlite as
//
//	sh -c <script> sh <downloaded> <volume dir> <request> <seconds> <result> <try>
//
// After the download, and while the service still runs, it checks the file
// with PRAGMA quick_check, refuses when an earlier restore left old files in
// <volume dir>/.caravana-restore/old (they may be the only copy of someone's
// data, and staging would delete them), and copies the file to
// <volume dir>/.caravana-restore/<request>.db: on the database's own disk,
// where the swap will be a rename. The download is removed once the script has
// started, whatever the outcome. It reads no standard input. <result> is where it
// marks "caravana-started <try>", "caravana-failed <message>" and, as its last act
// on success, the line it also prints: "caravana-sqlite-stage".
const SQLiteStageScript = `file=$1
dir=$2
request=$3
LIMIT=$4
RESULT=$5
TRY=$6
` + sqliteCommon + stepResultFail + `
set_deadline
[ -n "$RESULT" ] || fail "stage: the request names no result file"
need_try stage
rm -f "$RESULT"
mark "` + stepStartedMarker + ` $TRY"
trap 'rm -f "$file" "$file.err"' EXIT
case "$request" in ''|*[!A-Za-z0-9_-]*) fail "stage: the request ID is not usable" ;; esac
[ -f "$file" ] || fail "stage: there is no downloaded file at $file"
[ -d "$dir" ] || fail "stage: the volume is not mounted at $dir"

check=$(timeout "$(left)" sqlite3 -bail "$file" "PRAGMA quick_check" 2> "$file.err")
status=$?
[ "$status" -eq 0 ] || fail "$(why check "$file.err" "$status")"
[ "$check" = ok ] || fail "check: the backup is damaged: $(printf '%s\n' "$check" | head -n 1)"

if [ -e "$dir/.caravana-restore/old" ]; then
  fail "stage: $(basename "$dir") has files left in .caravana-restore/old by an earlier restore; check them, then delete that directory"
fi
rm -rf "$dir/.caravana-restore"
mkdir -p "$dir/.caravana-restore" 2> "$file.err"
status=$?
[ "$status" -eq 0 ] || fail "$(why stage "$file.err" "$status")"
cp "$file" "$dir/.caravana-restore/$request.db" 2> "$file.err"
status=$?
if [ "$status" -ne 0 ]; then
  rm -rf "$dir/.caravana-restore"
  fail "$(why stage "$file.err" "$status")"
fi
say "` + sqliteStageMarker + `"
`

// Output markers of the sqlite scripts, besides the backup's own
// (BackupDoneMarker and BackupExpiredMarker).
const (
	// sqliteCopyMarker starts "caravana-sqlite-copy bytes=<n>".
	sqliteCopyMarker = "caravana-sqlite-copy"
	// sqliteDownloadMarker starts "caravana-sqlite-download bytes=<n>".
	sqliteDownloadMarker = "caravana-sqlite-download"
	// sqliteWarningMarker starts "caravana-warning <text>": the backup is good
	// but retention failed.
	sqliteWarningMarker = "caravana-warning"
	// sqliteStageMarker is the whole line "caravana-sqlite-stage": the stage
	// script prints it as its last act, so an exec that ended without running the
	// script can be told from one that ran it.
	sqliteStageMarker = "caravana-sqlite-stage"
	// uploadDoneMarker is the whole line "caravana-upload-done": an upload
	// script (sqlite or opensearch) prints it as its last act, after retention,
	// so a followed upload (one Nomad answered early) is read only once it has
	// ended: the object line comes before retention and would be read too soon.
	uploadDoneMarker = "caravana-upload-done"
	// stepStartedMarker starts "caravana-started <try>", the first line a script
	// that keeps a result file adds to it (mark): it says that try's script is
	// running even when Nomad lost its output. It is written to the file only,
	// never to the standard output.
	stepStartedMarker = "caravana-started"
	// stepFailedMarker starts "caravana-failed <message>", the line a failed script
	// of those steps adds to its result file, with the message it printed last on
	// its standard error.
	stepFailedMarker = "caravana-failed"
	// stepNoInputMarker starts "caravana-no-input <try>": a script that reads
	// standard input and never got its end line (StepInputEnd) adds it to its
	// result file and stops, having changed nothing.
	stepNoInputMarker = "caravana-no-input"
)

// SQLiteOutput is what the markers of a script's standard output say. A field
// is zero when its marker is absent.
type SQLiteOutput struct {
	// Bytes is the copy's, the download's or the uploaded object's size.
	Bytes int64
	// Object is where the backup is in the destination
	// (<backup path>/<ts>.sqlite.gz).
	Object string
	// Expired lists the backups retention deleted, by timestamp.
	Expired []string
	// Warning says why retention failed after a good upload.
	Warning string
	// Indices is how many indices an opensearch snapshot or restore holds, and
	// Files how many files an opensearch download extracted (feature 061).
	Indices, Files int
	// IndicesRead says the opensearch snapshot or restore marker was read:
	// Indices is 0 both for an empty cluster and for a marker that is absent.
	IndicesRead bool
	// Owner is the "uid:gid" the opensearch prepare step ran as, digits only
	// (feature 061).
	Owner string
	// Cleaned says the opensearch clean step's marker was read.
	Cleaned bool
	// Staged says the sqlite stage step's marker was read.
	Staged bool
	// Uploaded says an upload's (sqlite or opensearch) done marker was read:
	// retention has ended.
	Uploaded bool
	// StartedTry is the try number on the last "caravana-started <try>" line of
	// the result file of a sqlite copy, upload, download or stage, or an opensearch
	// snapshot, restore, upload or download: that try's script is, or was,
	// running. 0 when there is no such line.
	StartedTry int
	// NoInputTry is the try number on the last "caravana-no-input <try>" line: that
	// try's script never got its standard input and changed nothing, so it is as
	// good as one that never started. 0 when there is no such line. Each try has its
	// own number (StepTryArg), so a line of an earlier try is never
	// taken for the answer of the current one.
	NoInputTry int
	// Failed is what the "caravana-failed" line of that result file says: why the
	// script ended with an error. Empty when there is none.
	Failed string
}

// HasMarker reports whether any marker was read: an output with none is a
// script that printed nothing Caravana knows.
func (o SQLiteOutput) HasMarker() bool {
	return o.Bytes != 0 || o.Object != "" || len(o.Expired) > 0 || o.Warning != "" ||
		o.Indices != 0 || o.IndicesRead || o.Files != 0 || o.Owner != "" || o.Cleaned || o.Staged || o.Uploaded || o.StartedTry != 0 || o.NoInputTry != 0 || o.Failed != ""
}

// ParseSQLiteOutput reads the markers of a script's standard output. Lines
// without a marker are skipped, and so is a marker whose number isn't one: a
// result Caravana can't read is a result it doesn't record, and the caller
// decides what a missing size means.
func ParseSQLiteOutput(stdout string) SQLiteOutput {
	var out SQLiteOutput
	for line := range strings.Lines(stdout) {
		line = strings.TrimRight(line, "\r\n")
		marker, rest, _ := strings.Cut(line, " ")
		switch marker {
		case sqliteCopyMarker, sqliteDownloadMarker:
			if n, ok := bytesOf(rest); ok {
				out.Bytes = n
			}
		case BackupDoneMarker:
			// "key=<object> bytes=<n>": the object may hold spaces, the size
			// comes last.
			key, size, ok := cutLast(strings.TrimPrefix(rest, "key="), " bytes=")
			if !ok || !strings.HasPrefix(rest, "key=") {
				continue
			}
			if n, err := strconv.ParseInt(size, 10, 64); err == nil && n >= 0 {
				out.Object, out.Bytes = key, n
			}
		case BackupExpiredMarker:
			for _, ext := range []string{".sqlite.gz", OpenSearchObjectExt} {
				if ts, ok := strings.CutSuffix(rest, ext); ok && ts != "" {
					out.Expired = append(out.Expired, ts)
				}
			}
		case opensearchSnapshotMarker, opensearchRestoreMarker:
			if n, ok := countOf(rest, "indices="); ok {
				out.Indices, out.IndicesRead = n, true
			}
		case opensearchDownloadMarker:
			if n, ok := countOf(rest, "files="); ok {
				out.Files = n
			}
		case opensearchOwnerMarker:
			if owner, ok := ownerOf(rest); ok {
				out.Owner = owner
			}
		case opensearchCleanMarker:
			out.Cleaned = rest == ""
		case sqliteStageMarker:
			out.Staged = rest == ""
		case uploadDoneMarker:
			out.Uploaded = rest == ""
		case stepStartedMarker:
			if n, ok := tryOf(rest); ok {
				out.StartedTry = n
			}
		case stepNoInputMarker:
			if n, ok := tryOf(rest); ok {
				out.NoInputTry = n
			}
		case stepFailedMarker:
			out.Failed = rest
		case sqliteWarningMarker:
			out.Warning = rest
		}
	}
	return out
}

// tryOf reads the try number of a "caravana-started" or "caravana-no-input" line:
// digits only, 1 or more.
func tryOf(s string) (int, bool) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n > 0
}

// countOf reads "<key><n>".
func countOf(s, key string) (int, bool) {
	v, ok := strings.CutPrefix(s, key)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	return n, err == nil && n >= 0
}

// ownerOf reads "uid=<n> gid=<n>" into "<n>:<n>". Anything but digits is refused:
// the value is handed to chown.
func ownerOf(s string) (string, bool) {
	uid, gid, ok := strings.Cut(s, " ")
	if !ok {
		return "", false
	}
	u, okU := strings.CutPrefix(uid, "uid=")
	g, okG := strings.CutPrefix(gid, "gid=")
	if !okU || !okG || !allDigits(u) || !allDigits(g) {
		return "", false
	}
	return u + ":" + g, true
}

// ValidOwner reports whether s is "<uid>:<gid>", two numbers.
func ValidOwner(s string) bool {
	u, g, ok := strings.Cut(s, ":")
	return ok && allDigits(u) && allDigits(g)
}

func allDigits(s string) bool {
	if s == "" || len(s) > 10 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// bytesOf reads "bytes=<n>".
func bytesOf(s string) (int64, bool) {
	v, ok := strings.CutPrefix(s, "bytes=")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil && n >= 0
}
