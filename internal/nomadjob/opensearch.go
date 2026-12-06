package nomadjob

import (
	"strconv"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// The opensearch backup scripts (feature 061, plan D3–D6). The cluster takes a
// snapshot of itself through its own API into a folder on a volume, with the
// service running; Caravana archives that folder to the backup destination.
//
// Two places run commands, both with Nomad's alloc exec:
//
//   - the service's own task runs the API calls (snapshot and restore) and the
//     prepare step, which makes the repository folder as the cluster's own user
//     and tells which user that is: its image has sh, curl, grep and sed, and
//     the cluster is on 127.0.0.1;
//   - caravana-upload, the backup image, which for this engine mounts the
//     snapshot folder's volume (uploadTask), removes old folders, and archives
//     and extracts the folder (clean, upload and download). It runs as root, so
//     what it makes it gives to the user prepare reported; nothing is
//     world-writable.
//
// The scripts share the sqlite ones' shape and helpers (SQLiteCommand,
// sqliteCommon, sqliteDestination, uploadRetention): positional arguments, a
// result file under OpenSearchWorkDir that repeats the markers, a failure that
// is one last line of stderr starting with the step. The destination's keys
// and the cluster's login travel on the standard input only.
//
// Like Translate, everything here is pure.

// OpenSearchWorkDir holds the result files of the opensearch steps. The first
// clean of a run empties it.
const OpenSearchWorkDir = VolumeDataDir + "/opensearch"

// OpenSearchObjectExt is the extension of an opensearch backup's object in the
// destination: the snapshot folder, tarred and gzipped.
const OpenSearchObjectExt = ".opensearch.tar.gz"

// OpenSearchObject is the backup's object in the destination: backupPath is the
// service's BACKUP_PATH and ts the run's unix seconds.
func OpenSearchObject(backupPath, ts string) string {
	return backupPath + "/" + ts + OpenSearchObjectExt
}

// OpenSearchFolderName is the folder of the run named request inside the
// repository. Every run has a fresh one and the clean step removes only the
// folders that start with "caravana-".
func OpenSearchFolderName(request string) string { return "caravana-" + request }

// OpenSearchRepositoryDir is the repository folder as caravana-upload sees it:
// inVolume is the folder's path inside its volume (app.Service.OpenSearchRepository),
// "" for the mount itself.
func OpenSearchRepositoryDir(volume, inVolume string) string {
	if inVolume == "" {
		return SQLiteVolumeDir(volume)
	}
	return SQLiteVolumeDir(volume) + "/" + inVolume
}

// OpenSearchResultPath is where the step's script also writes the markers it
// prints, for the reason SQLiteResultPath says.
func OpenSearchResultPath(request, step string) string {
	return OpenSearchWorkDir + "/" + request + "." + step + ".result"
}

// OpenSearchResultFile is OpenSearchResultPath as Caravana reads it through the
// allocation's file system.
func OpenSearchResultFile(request, step string) string {
	return strings.TrimPrefix(OpenSearchResultPath(request, step), "/")
}

// OpenSearchCommand is the argv that runs script with args, as SQLiteCommand.
func OpenSearchCommand(script string, args ...string) []string { return SQLiteCommand(script, args...) }

// hasOpenSearchBackup reports whether svc is backed up with the opensearch engine.
func hasOpenSearchBackup(svc app.Service) bool {
	return svc.Backup != nil && svc.Backup.Engine == app.BackupOpenSearch
}

// Output markers of the opensearch scripts, besides the backup's own.
const (
	// opensearchSnapshotMarker starts "caravana-opensearch-snapshot indices=<n>".
	opensearchSnapshotMarker = "caravana-opensearch-snapshot"
	// opensearchRestoreMarker starts "caravana-opensearch-restore indices=<n>".
	opensearchRestoreMarker = "caravana-opensearch-restore"
	// opensearchDownloadMarker starts "caravana-opensearch-download files=<n>".
	opensearchDownloadMarker = "caravana-opensearch-download"
	// opensearchOwnerMarker starts "caravana-opensearch-owner uid=<n> gid=<n>".
	opensearchOwnerMarker = "caravana-opensearch-owner"
	// opensearchCleanMarker is the whole line "caravana-opensearch-clean": the
	// clean step prints it right before its successful exit, so an exec that
	// ended without running the script can be told from one that ran it.
	opensearchCleanMarker = "caravana-opensearch-clean"
	// opensearchStartedMarker starts "caravana-started <try>", the first line a
	// script of snapshot, restore, upload or download adds to its result file: it
	// says that try's script is running even when Nomad lost its output. It is
	// written to the file only, never to the standard output.
	opensearchStartedMarker = "caravana-started"
	// opensearchFailedMarker starts "caravana-failed <message>", the line a failed
	// script of those four steps adds to its result file, with the message it
	// printed last on its standard error.
	opensearchFailedMarker = "caravana-failed"
	// opensearchNoInputMarker starts "caravana-no-input <try>": a script that
	// reads standard input and never got its end line (OpenSearchInputEnd) adds it
	// to its result file and stops, having changed nothing.
	opensearchNoInputMarker = "caravana-no-input"
)

// OpenSearchInputEnd is the last line of the standard input of the snapshot,
// restore, upload and download scripts, always sent (OpenSearchInput), also when
// there is no login. Nomad's exec can start a command without its standard input
// (lab, 2026-12-06: a download ran without the destination's credentials), and an
// empty input is no error by itself (a cluster with no login sends nothing), so
// the end line is how a script tells an input that is complete from one that
// never arrived.
const OpenSearchInputEnd = "CARAVANA_INPUT_END"

// OpenSearchInput is lines, the settings a script reads from its standard input
// (each ending in a line break, or nothing), with the end line after them.
func OpenSearchInput(lines string) string { return lines + OpenSearchInputEnd + "\n" }

// OpenSearchTryArg is the try number the four steps that keep a result file
// (snapshot, restore, upload and download) take as their last argument: 1 for the
// first run of a step, 2 for the next, and so on (package deploy, runStepAgain).
// Their scripts tag their "caravana-started" and "caravana-no-input" lines with
// it, so a line left by an earlier try that ran without its input is never read as
// the answer of a later one that Nomad answered early and that is still starting.
func OpenSearchTryArg(try int) string { return strconv.Itoa(try) }

// OpenSearchNoInputReason is what a script says, after "<step>: ", when it never
// got its input. Caravana runs the step again on that sentence (package deploy).
const OpenSearchNoInputReason = "the command's input did not arrive"

// openSearchResultFail is what the snapshot, restore, upload and download
// scripts add to sqliteCommon: mark <line> appends a line to RESULT, ignoring a
// file that can't be written (the service's task may not be able to write it),
// and fail also leaves its message there as "caravana-failed <message>", so
// Caravana can read how a script ended when Nomad answered its exec before it
// ran and lost the output (package deploy, followStep). The message is also
// the last line on stderr, as before, and the file holds nothing more than
// that line: Caravana redacts it wherever it reads it (package deploy,
// stepReason).
const openSearchResultFail = `
# need_try <step> refuses a script whose try number (TRY, the last argument; see
# OpenSearchTryArg) is not a number: it tags the script's lines in the result file.
need_try() {
  case "$TRY" in ''|*[!0-9]*) fail "$1: the try number is not usable" ;; esac
}

# mark <line> appends a line to the result file, if it can be written.
mark() {
  [ -z "$RESULT" ] || { echo "$1" >> "$RESULT"; } 2>/dev/null || true
}

fail() {
  mark "` + opensearchFailedMarker + ` $1"
  echo "$1" >&2
  exit 1
}

# require_input <step> stops a script whose standard input never arrived, which
# read_destination or read_login saw by the missing end line (INPUT_END). It is
# no failure: it leaves "` + opensearchNoInputMarker + ` <try>" in the result file, the
# reason as the last line of stderr, and exits 1 before anything is changed, so
# Caravana can run the step again.
require_input() {
  if [ -z "$INPUT_END" ]; then
    mark "` + opensearchNoInputMarker + ` $TRY"
    echo "$1: ` + OpenSearchNoInputReason + `" >&2
    exit 1
  fi
}
`

// OpenSearchLoginRefused is the reason of a run that OpenSearch answered 401. It
// names the variables app.FindDumpLogin reads (a test keeps the two equal).
const OpenSearchLoginRefused = "OpenSearch refused the login: set OPENSEARCH_INITIAL_ADMIN_PASSWORD, INDEXER_PASSWORD or ELASTIC_PASSWORD"

// OpenSearchPrepareScript is run in the service's own task as
//
//	sh -c <script> sh <repository>
//
// as the cluster's own user, which is the point: it makes the repository folder
// when it is missing (mkdir -p, so the folder belongs to that user and nothing on
// the host can write into it but the cluster and root), requires it to be
// writable, and prints "caravana-opensearch-owner uid=<n> gid=<n>", the user it
// ran as. The steps that run as root in caravana-upload (clean and download) give
// what they make to that user instead of making it world-writable. It writes no
// result file: the work directory doesn't exist yet, so after its marker it
// lingers a second, and the marker is the proof that it ran (package deploy,
// runStepAgain).
const OpenSearchPrepareScript = `repo=$1
` + sqliteCommon + `
case "$repo" in /?*) ;; *) fail "prepare: the repository's path is not usable" ;; esac
mkdir -p "$repo" 2>/dev/null || fail "prepare: could not make the repository folder $repo"
if [ ! -w "$repo" ] || [ ! -x "$repo" ]; then
  fail "prepare: the repository folder $repo is not writable by the service's user"
fi
uid=$(id -u 2>/dev/null)
gid=$(id -g 2>/dev/null)
case "$uid" in ''|*[!0-9]*) fail "prepare: could not read the service's user" ;; esac
case "$gid" in ''|*[!0-9]*) fail "prepare: could not read the service's group" ;; esac
echo "` + opensearchOwnerMarker + ` uid=$uid gid=$gid"
# Nomad's exec can report the exit of a command that ends at once before its
# output arrives or before it ran at all (lab, 2026-11-27: a restore's prepare
# came back empty twice), and this step has no result file to fall back on, so it
# lingers a second.
sleep 1
`

// openSearchOwner is the helper that clean and download share: split_owner
// <step> <uid:gid> sets OWNER_UID and OWNER_GID from the owner the prepare step
// printed, and refuses anything but two numbers. The values reach chown only.
const openSearchOwner = `
split_owner() {
  case "$2" in *:*) ;; *) fail "$1: the service's user is not usable" ;; esac
  OWNER_UID=$(printf '%s' "$2" | cut -d: -f1)
  OWNER_GID=$(printf '%s' "$2" | cut -d: -f2-)
  case "$OWNER_UID" in ''|*[!0-9]*) fail "$1: the service's user is not usable" ;; esac
  case "$OWNER_GID" in ''|*[!0-9]*) fail "$1: the service's group is not usable" ;; esac
}
`

// OpenSearchCleanScript is run in caravana-upload as
//
//	sh -c <script> sh <repository> <work dir> <fresh|keep> <uid:gid>
//
// <uid:gid> is the service's user, from the prepare step. It makes the work dir,
// owned by that user with mode 0770 (the service's own task writes its result
// files there, and nobody else on the host may), empties it when the mode is
// "fresh" (the first clean of a run), and removes the "caravana-*" folders
// earlier runs left in the repository. Only those: a folder of another name,
// and a link, is never touched. It doesn't make the repository folder; a
// missing one has nothing to remove. It writes no result file, so its last
// act is to print "caravana-opensearch-clean" and wait a second, for the
// reason OpenSearchPrepareScript gives: the marker proves the script ran
// (package deploy, runStepAgain).
const OpenSearchCleanScript = `repo=$1
work=$2
mode=$3
owner=$4
` + sqliteCommon + openSearchOwner + `
case "$repo" in /?*) ;; *) fail "clean: the repository's path is not usable" ;; esac
case "$work" in /?*) ;; *) fail "clean: the work directory's path is not usable" ;; esac
split_owner clean "$owner"
mkdir -p "$work" || fail "clean: could not prepare $work"
chown "$OWNER_UID:$OWNER_GID" "$work" || fail "clean: could not give $work to the service's user"
chmod 770 "$work" || fail "clean: could not set the mode of $work"
if [ "$mode" = fresh ]; then
  rm -f "$work"/*.result
  rm -rf "$work"/*.work
fi
for old in "$repo"/caravana-*; do
  [ -d "$old" ] || continue
  [ ! -L "$old" ] || continue
  rm -rf "$old" || fail "clean: could not remove $old"
done
echo "` + opensearchCleanMarker + `"
# Nomad's exec can report the exit of a command that ends at once before its
# output arrives (see the prepare script), and this step has no result file to
# fall back on, so it lingers a second after its marker.
sleep 1
`

// openSearchAPI is the start of the two scripts that call the cluster's API: the
// login, the scheme, one call function and the way a failure is worded. They
// set PORT (the service's container port), LIMIT and RESULT, and call
// set_deadline, read_login, find_base and, before the first call, make tmp.
//
// The login comes on the standard input as lines "OPENSEARCH_USER=<user>" and
// "OPENSEARCH_PASSWORD=<password>" (neither or both may be there: a cluster with
// its security plugin off has none), then the end line. It is held in a shell variable and given
// to each curl as a configuration on its own standard input, so it is in no
// argument, no file and no process listing (printf is a shell builtin).
// The input ends with the line OpenSearchInputEnd, which read_login looks for
// (INPUT_END) and require_input checks. A value with a line break is refused. https is tried first with the
// certificate unchecked (loopback, inside the copy's own network namespace,
// where the security plugin's certificates are self-signed) and http only when
// the TLS handshake itself fails.
const openSearchAPI = sqliteCommon + openSearchResultFail + `
# The service's task may not be able to write RESULT; the markers are on
# stdout as well.
say() {
  echo "$1"
  [ -z "$RESULT" ] || echo "$1" >> "$RESULT" 2>/dev/null || true
}

read_login() {
  OS_USER=
  OS_PASSWORD=
  INPUT_END=
  while IFS= read -r line; do
    case "$line" in
      ` + OpenSearchInputEnd + `) INPUT_END=1; break ;;
      OPENSEARCH_USER=*) OS_USER=$(printf '%s' "$line" | cut -d= -f2-) ;;
      OPENSEARCH_PASSWORD=*) OS_PASSWORD=$(printf '%s' "$line" | cut -d= -f2-) ;;
    esac
  done
  exec < /dev/null
  cr=$(printf '\r')
  case "$OS_USER$OS_PASSWORD" in *"$cr"*) fail "$STEP: the login has a line break" ;; esac
  OS_CONFIG=
  if [ -n "$OS_USER$OS_PASSWORD" ]; then
    quoted_user=$(printf '%s' "$OS_USER" | sed 's/\\/\\\\/g; s/"/\\"/g')
    quoted_password=$(printf '%s' "$OS_PASSWORD" | sed 's/\\/\\\\/g; s/"/\\"/g')
    OS_CONFIG="user = \"$quoted_user:$quoted_password\""
  fi
}

# find_base chooses https or http for 127.0.0.1:$PORT. A refused connection or a
# timeout is the answer; only a failed TLS handshake (curl 35, or the server
# closing on it: 52, 56) tries the other scheme.
find_base() {
  for scheme in https http; do
    curl -sSk --max-time "$(left)" -o /dev/null "$scheme://127.0.0.1:$PORT/" 2> "$tmp/curl.err"
    probed=$?
    case "$probed" in
      0) BASE="$scheme://127.0.0.1:$PORT"; return 0 ;;
      35|52|56) continue ;;
      *) fail "$(why "$STEP" "$tmp/curl.err" "$probed")" ;;
    esac
  done
  fail "$STEP: could not reach OpenSearch on port $PORT: $(tail -n 1 "$tmp/curl.err" | tr -d '\r')"
}

# call <method> <path> [<json body>] makes one API call: the HTTP status is in
# CODE, the body in $tmp/body, curl's own exit status in CURL_STATUS. MAXTIME
# (seconds) replaces what is left of the run's limit.
call() {
  method=$1
  target=$2
  payload=$3
  budget=$(left)
  [ -z "$MAXTIME" ] || budget=$MAXTIME
  : > "$tmp/body"
  set -- -sSk --max-time "$budget" -X "$method" -o "$tmp/body" -w '%{http_code}'
  [ -z "$payload" ] || set -- "$@" -H 'Content-Type: application/json' --data-binary "$payload"
  if [ -n "$OS_CONFIG" ]; then
    CODE=$(printf '%s\n' "$OS_CONFIG" | curl -K - "$@" "$BASE$target" 2> "$tmp/curl.err")
  else
    CODE=$(curl "$@" "$BASE$target" 2> "$tmp/curl.err")
  fi
  CURL_STATUS=$?
}

# ok says whether the last call answered 2xx.
ok() {
  [ "$CURL_STATUS" -eq 0 ] || return 1
  case "$CODE" in 2??) return 0 ;; esac
  return 1
}

# problem_of <step> words why the last call failed: curl's own sentence, the
# login hint for a 401, OpenSearch's first reason, or the HTTP status.
problem_of() {
  if [ "$CURL_STATUS" -ne 0 ]; then
    why "$1" "$tmp/curl.err" "$CURL_STATUS"
    return 0
  fi
  if [ "$CODE" = 401 ]; then
    echo "$1: ` + OpenSearchLoginRefused + `"
    return 0
  fi
  reason=$(first_reason "$tmp/body")
  [ -n "$reason" ] || reason="OpenSearch answered HTTP $CODE"
  echo "$1: $reason"
}

# first_reason <body file> prints the first "reason" of an OpenSearch error, with
# its escapes undone, or nothing.
first_reason() {
  grep -oE '"reason" *: *"([^"\\]|\\.)*"' "$1" 2>/dev/null | head -n 1 | sed 's/^"reason" *: *"//; s/"$//; s/\\"/"/g; s/\\\\/\\/g' | tr -d '\r'
}

# check <step> fails with the reason of the last call unless it answered 2xx.
check() {
  ok || fail "$(problem_of "$1")"
}

# list_of <body file> prints the first "indices" list of an answer as
# "a,b,c": index names have no quote or comma in them.
list_of() {
  grep -oE '"indices" *: *\[[^]]*\]' "$1" 2>/dev/null | head -n 1 | sed 's/^[^[]*\[//; s/\]$//' | tr -d '" '
}

# count_of <a,b,c> prints how many names there are.
count_of() {
  [ -n "$1" ] || { echo 0; return 0; }
  printf '%s\n' "$1" | tr ',' '\n' | grep -c .
}

# shards_ok <body file> says no shard failed in an answer that has a shard count.
shards_ok() {
  grep -qE '"failed" *: *0([^0-9]|$)' "$1"
}
`

// OpenSearchSnapshotScript is run in the service's own task as
//
//	sh -c <script> sh <repository> <request> <ts> <port> <seconds> <result> <try>
//
// with the cluster's login and the end line on its standard input. It registers a shared-filesystem
// repository named "caravana" at <repository>/caravana-<request>, takes the
// snapshot <ts> of every index whose name doesn't start with a dot, without
// the global state, waits for it, requires state SUCCESS and no failed shard,
// and unregisters the repository (also when it fails). Any OpenSearch error's
// first reason is the failure: "snapshot: <reason>". A repository location
// outside path.repo is refused by the cluster with its own sentence.
//
// On success it prints "caravana-opensearch-snapshot indices=<n>".
const OpenSearchSnapshotScript = `repo=$1
request=$2
ts=$3
PORT=$4
LIMIT=$5
RESULT=$6
TRY=$7
STEP=snapshot
` + openSearchAPI + `
need_try snapshot
mark "` + opensearchStartedMarker + ` $TRY"
set_deadline
case "$ts" in ''|*[!0-9]*) fail "snapshot: the request has no timestamp" ;; esac
case "$request" in ''|*[!A-Za-z0-9_-]*) fail "snapshot: the request ID is not usable" ;; esac
case "$PORT" in ''|*[!0-9]*) fail "snapshot: the service's port is not usable" ;; esac
case "$repo" in /?*) ;; *) fail "snapshot: the repository's path is not usable" ;; esac
tmp=$(mktemp -d) || fail "snapshot: could not make a work directory"
registered=
cleanup() {
  if [ -n "$registered" ]; then
    MAXTIME=30
    call DELETE /_snapshot/caravana
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT
read_login
require_input $STEP
find_base

# A repository an earlier run left registered would keep its old location.
call DELETE /_snapshot/caravana
folder="$repo/caravana-$request"
call PUT /_snapshot/caravana "{\"type\":\"fs\",\"settings\":{\"location\":\"$folder\"}}"
check snapshot
registered=1

call PUT "/_snapshot/caravana/$ts?wait_for_completion=true" '{"indices":"*,-.*","include_global_state":false}'
check snapshot
if ! grep -qE '"state" *: *"SUCCESS"' "$tmp/body" || ! shards_ok "$tmp/body"; then
  state=$(grep -oE '"state" *: *"[A-Z_]+"' "$tmp/body" | head -n 1 | cut -d'"' -f4)
  reason=$(first_reason "$tmp/body")
  [ -z "$reason" ] || reason=": $reason"
  [ -n "$state" ] || state=unreadable
  fail "snapshot: the snapshot ended $(echo "$state" | tr 'A-Z' 'a-z')$reason"
fi
indices=$(list_of "$tmp/body")

call DELETE /_snapshot/caravana
registered=
say "` + opensearchSnapshotMarker + ` indices=$(count_of "$indices")"
`

// OpenSearchRestoreScript is run in the service's own task as
//
//	sh -c <script> sh <repository> <request> <port> <seconds> <result> <try>
//
// with the cluster's login and the end line on its standard input, after the backup's folder
// was extracted to <repository>/caravana-<request>. It registers it read-only
// as "caravana", reads the one snapshot in it, and for the snapshot's indices:
// closes those that exist (a snapshot is restored only over a closed index),
// restores them and lets the restore open them. Indices made since stay. When
// the restore fails after the close, it tries to open them again, and says in
// its reason whether that worked. The repository is unregistered either way.
//
// On success it prints "caravana-opensearch-restore indices=<n>".
const OpenSearchRestoreScript = `repo=$1
request=$2
PORT=$3
LIMIT=$4
RESULT=$5
TRY=$6
STEP=restore
` + openSearchAPI + `
need_try restore
mark "` + opensearchStartedMarker + ` $TRY"
set_deadline
case "$request" in ''|*[!A-Za-z0-9_-]*) fail "restore: the request ID is not usable" ;; esac
case "$PORT" in ''|*[!0-9]*) fail "restore: the service's port is not usable" ;; esac
case "$repo" in /?*) ;; *) fail "restore: the repository's path is not usable" ;; esac
tmp=$(mktemp -d) || fail "restore: could not make a work directory"
registered=
cleanup() {
  if [ -n "$registered" ]; then
    MAXTIME=30
    call DELETE /_snapshot/caravana
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT
read_login
require_input $STEP
find_base

call DELETE /_snapshot/caravana
folder="$repo/caravana-$request"
call PUT /_snapshot/caravana "{\"type\":\"fs\",\"settings\":{\"location\":\"$folder\",\"readonly\":true}}"
check restore
registered=1

call GET /_snapshot/caravana/_all
check restore
snapshot=$(grep -oE '"snapshot" *: *"[^"]*"' "$tmp/body" | head -n 1 | cut -d'"' -f4)
case "$snapshot" in ''|*[!A-Za-z0-9._-]*) fail "restore: the backup holds no snapshot Caravana can read" ;; esac
if ! grep -qE '"state" *: *"SUCCESS"' "$tmp/body"; then
  state=$(grep -oE '"state" *: *"[A-Z_]+"' "$tmp/body" | head -n 1 | cut -d'"' -f4)
  [ -n "$state" ] || state=unreadable
  fail "restore: the snapshot in the backup is not complete (state $(echo "$state" | tr 'A-Z' 'a-z'))"
fi
indices=$(list_of "$tmp/body")
case "$indices" in *[!A-Za-z0-9._+@,-]*) fail "restore: the snapshot has an index whose name Caravana can't restore" ;; esac

# reopen says what became of the indices the restore closed, as a sentence for
# the end of the reason.
reopen() {
  MAXTIME=60
  call POST "/$indices/_open?ignore_unavailable=true"
  MAXTIME=
  if [ "$CURL_STATUS" -eq 0 ]; then
    case "$CODE" in 2??) echo "; the indices it closed were opened again"; return 0 ;; esac
  fi
  echo "; opening the indices it closed again failed, so they may still be closed"
}

if [ -n "$indices" ]; then
  call POST "/$indices/_close?ignore_unavailable=true"
  if ! ok; then
    problem=$(problem_of restore)
    fail "$problem$(reopen)"
  fi
  call POST "/_snapshot/caravana/$snapshot/_restore?wait_for_completion=true" "{\"indices\":\"$indices\",\"include_global_state\":false}"
  problem=
  if ! ok; then
    problem=$(problem_of restore)
  elif ! shards_ok "$tmp/body"; then
    problem="restore: some shards could not be restored"
    reason=$(first_reason "$tmp/body")
    [ -z "$reason" ] || problem="$problem: $reason"
  fi
  [ -z "$problem" ] || fail "$problem$(reopen)"
fi

call DELETE /_snapshot/caravana
registered=
say "` + opensearchRestoreMarker + ` indices=$(count_of "$indices")"
`

// OpenSearchUploadScript is run in caravana-upload as
//
//	sh -c <script> sh <folder> <backup path> <ts> <keep> <seconds> <pinned> <result> <try>
//
// with the destination's credentials and the end line on its standard input.
// <folder> is the run's snapshot folder (OpenSearchRepositoryDir + OpenSearchFolderName). It
// tars and gzips the folder, a pipe with no archive on disk, into
// "<backup path>/<ts>.opensearch.tar.gz" in the destination, with both exit
// codes checked (a pipeline's status is its last command's), prints
// "caravana-backup key=<object> bytes=<n>", then applies retention as the sqlite
// upload does: the oldest unpinned backups beyond <keep>, only names like
// <digits>.opensearch.tar.gz, never this run's. A failed upload deletes the
// object it started; a failed retention is a warning. The folder is always
// removed.
const OpenSearchUploadScript = `folder=$1
path=$2
ts=$3
keep=$4
LIMIT=$5
pinned=$6
RESULT=$7
TRY=$8
` + sqliteCommon + openSearchResultFail + sqliteDestination + `
set_deadline
[ -n "$RESULT" ] || fail "upload: the request names no result file"
case "$(basename "$folder")" in caravana-?*) ;; *) fail "upload: the snapshot folder's path is not usable" ;; esac
tmp="$RESULT.work"
need_try upload
rm -f "$RESULT"
mark "` + opensearchStartedMarker + ` $TRY"
read_destination
require_input upload
# Only now: a run that never got its input must leave the folder for the next try.
trap 'rm -rf "$folder" "$tmp"' EXIT
case "$ts" in ''|*[!0-9]*) fail "upload: the request has no timestamp" ;; esac
[ -n "$path" ] || fail "upload: the request has no backup destination"
[ -d "$folder" ] || fail "upload: there is no snapshot folder at $folder"
[ -f "$folder/index.latest" ] || fail "upload: the snapshot folder has no snapshot in it"
mkdir -p "$tmp" || fail "upload: could not prepare $tmp"
ext=` + OpenSearchObjectExt + `
object="$path/$ts$ext"

# discard removes what the upload started. It gets its own minute: the run's
# own time may be spent.
discard() {
  timeout 60 rclone deletefile "dest:$object" > /dev/null 2>&1
  return 0
}

{
  timeout "$(left)" tar -C "$folder" -czf - . 2> "$tmp/tar.err"
  echo $? > "$tmp/tar.status"
} | timeout "$(left)" rclone rcat "dest:$object" 2> "$tmp/rclone.err"
uploaded=$?
archived=$(cat "$tmp/tar.status" 2>/dev/null)
# rclone's word comes first: when it dies, tar fails with a broken pipe.
if [ "$uploaded" -ne 0 ]; then
  discard
  fail "$(why upload "$tmp/rclone.err" "$uploaded")"
fi
[ -n "$archived" ] || archived=1
if [ "$archived" != 0 ]; then
  discard
  fail "$(why upload "$tmp/tar.err" "$archived")"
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
exit 0
`

// OpenSearchDownloadScript is run in caravana-upload as
//
//	sh -c <script> sh <object> <folder> <seconds> <result> <uid:gid> <try>
//
// with the destination's credentials and the end line on its standard input. It streams the
// backup into tar, which extracts it to <folder> (emptied first), with both
// exit codes checked, and requires the folder to hold a snapshot
// (index.latest). The folder and everything in it are then given to <uid:gid>,
// the service's user (the prepare step's), so nothing in the repository is
// root's: the cluster reads it, and can remove it later. On success it prints "caravana-opensearch-download files=<n>".
// A failed download removes the folder.
const OpenSearchDownloadScript = `object=$1
folder=$2
LIMIT=$3
RESULT=$4
owner=$5
TRY=$6
` + sqliteCommon + openSearchResultFail + sqliteDestination + openSearchOwner + `
set_deadline
[ -n "$RESULT" ] || fail "download: the request names no result file"
need_try download
rm -f "$RESULT"
mark "` + opensearchStartedMarker + ` $TRY"
split_owner download "$owner"
read_destination
require_input download
[ -n "$object" ] || fail "download: the request names no backup to restore"
case "$(basename "$folder")" in caravana-?*) ;; *) fail "download: the snapshot folder's path is not usable" ;; esac
tmp="$RESULT.work"
trap 'rm -rf "$tmp"' EXIT
rm -rf "$folder" && mkdir -p "$folder" "$tmp" || fail "download: could not prepare $folder"

{
  timeout "$(left)" rclone cat "dest:$object" 2> "$tmp/rclone.err"
  echo $? > "$tmp/rclone.status"
} | timeout "$(left)" tar -C "$folder" -xzf - 2> "$tmp/tar.err"
unpacked=$?
fetched=$(cat "$tmp/rclone.status" 2>/dev/null)
[ -n "$fetched" ] || fetched=1
# Whichever failed first has the reason. rclone's own words come first, unless they
# are only the broken pipe (or nothing, when it was killed by it) that a tar which
# stopped leaves behind.
if [ "$fetched" -ne 0 ] && { [ "$unpacked" -eq 0 ] || { [ -s "$tmp/rclone.err" ] && ! grep -qi pipe "$tmp/rclone.err"; }; }; then
  rm -rf "$folder"
  fail "$(why download "$tmp/rclone.err" "$fetched")"
fi
if [ "$unpacked" -ne 0 ]; then
  rm -rf "$folder"
  fail "$(why download "$tmp/tar.err" "$unpacked")"
fi
if [ ! -f "$folder/index.latest" ]; then
  rm -rf "$folder"
  fail "download: the backup holds no OpenSearch snapshot"
fi
if ! chown -R "$OWNER_UID:$OWNER_GID" "$folder"; then
  rm -rf "$folder"
  fail "download: could not give the snapshot folder to the service's user"
fi
say "` + opensearchDownloadMarker + ` files=$(find "$folder" -type f | wc -l | tr -d ' ')"
`
