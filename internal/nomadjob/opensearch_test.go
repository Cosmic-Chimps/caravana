package nomadjob

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// openSearchBackupCases is a service with an opensearch backup (feature 061): the
// cluster's data on one volume and a snapshot folder on another, path.repo set
// in the environment.
func openSearchBackupCases() []goldenCase {
	logs := app.App{
		ID:     "searchlogs",
		Source: app.Source{Kind: app.SourceImage},
		Services: []app.Service{{
			Name:   "indexer",
			Image:  "opensearchproject/opensearch:2.19.1",
			Ports:  []app.Port{{Name: "http", ContainerPort: 9200}},
			Health: &app.HealthCheck{},
			Env:    []app.EnvVar{{Name: "path.repo", Value: "/usr/share/opensearch/snapshots"}, {Name: "discovery.type", Value: "single-node"}},
			Secrets: []app.Secret{
				{Name: "OPENSEARCH_INITIAL_ADMIN_PASSWORD"},
			},
			Volumes: []app.Volume{
				{Name: "data", Path: "/usr/share/opensearch/data"},
				{Name: "snapshots", Path: "/usr/share/opensearch/snapshots"},
			},
			Backup: &app.Backup{Engine: app.BackupOpenSearch, Repository: "/usr/share/opensearch/snapshots", Schedule: "0 2 * * *", Keep: 5},
		}},
	}
	dep := app.Deployment{ID: "d1", Trigger: app.TriggerManual, Digests: map[string]string{
		"indexer": "opensearchproject/opensearch@sha256:" + strings.Repeat("a", 64),
	}}
	return []goldenCase{{name: "opensearch-backup", app: logs, deployment: dep, settings: labSettings()}}
}

// TestOpenSearchTasks: a service with an opensearch backup gets caravana-upload
// with the snapshot folder's volume, writable, and no caravana-sqlite.
func TestOpenSearchTasks(t *testing.T) {
	tc := openSearchBackupCases()[0]
	tg := translated(t, tc).TaskGroups[0]
	var names []string
	for _, task := range tg.Tasks {
		names = append(names, task.Name)
	}
	if want := []string{"indexer", VolumeTaskName, app.UploadTaskName, namesTaskName}; !slices.Equal(names, want) {
		t.Fatalf("tasks = %v, want %v", names, want)
	}
	up := tg.Tasks[2]
	if up.Lifecycle == nil || up.Lifecycle.Hook != "poststart" || !up.Lifecycle.Sidecar {
		t.Errorf("lifecycle = %+v, want a poststart sidecar", up.Lifecycle)
	}
	if len(up.VolumeMounts) != 1 {
		t.Fatalf("mounts = %d, want only the snapshot folder's volume", len(up.VolumeMounts))
	}
	if m := up.VolumeMounts[0]; *m.Volume != "snapshots" || *m.Destination != "/caravana-volumes/snapshots" || *m.ReadOnly {
		t.Errorf("mount = %s at %s read-only %v, want snapshots at /caravana-volumes/snapshots, writable", *m.Volume, *m.Destination, *m.ReadOnly)
	}
	if len(up.Templates) != 0 || len(up.Env) != 0 {
		t.Error("caravana-upload has templates or env: the destination never reaches the job")
	}
	if tg.Volumes["snapshots"].ReadOnly {
		t.Error("the group asks for the snapshot volume read-only")
	}
}

func TestOpenSearchPaths(t *testing.T) {
	tests := map[string]struct{ got, want string }{
		"object":   {OpenSearchObject("b/logs/indexer", "1791"), "b/logs/indexer/1791.opensearch.tar.gz"},
		"folder":   {OpenSearchFolderName("indexer-3"), "caravana-indexer-3"},
		"repo":     {OpenSearchRepositoryDir("snapshots", ""), "/caravana-volumes/snapshots"},
		"repo in":  {OpenSearchRepositoryDir("data", "snaps/os"), "/caravana-volumes/data/snaps/os"},
		"result":   {OpenSearchResultPath("indexer-3", "snapshot"), "/alloc/data/caravana/opensearch/indexer-3.snapshot.result"},
		"fs":       {OpenSearchResultFile("indexer-3", "upload"), "alloc/data/caravana/opensearch/indexer-3.upload.result"},
		"prepare":  {OpenSearchStepResultPath("indexer-3", "prepare"), "/alloc/data/caravana-opensearch-indexer-3.prepare.result"},
		"clean fs": {OpenSearchStepResultFile("indexer-3", "clean-fresh"), "alloc/data/caravana-opensearch-indexer-3.clean-fresh.result"},
		"login":    {OpenSearchLoginRefused, "OpenSearch refused the login: set OPENSEARCH_INITIAL_ADMIN_PASSWORD, INDEXER_PASSWORD or ELASTIC_PASSWORD"},
		"command":  {strings.Join(OpenSearchCommand("echo $1", "a"), "|"), "/bin/sh|-c|echo $1|sh|a"},
		"ext only": {OpenSearchObjectExt, ".opensearch.tar.gz"},
	}
	for name, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %q, want %q", name, tt.got, tt.want)
		}
	}
	// The hint names the variables the login is found with, and no others.
	for _, name := range app.BackupPasswordNames(app.BackupOpenSearch) {
		if !strings.Contains(OpenSearchLoginRefused, name) {
			t.Errorf("the login hint doesn't name %s", name)
		}
	}
}

// The scripts use $VAR and $(...) only: Nomad interpolates "${...}" in task config.
func TestOpenSearchScriptsAvoidNomadInterpolation(t *testing.T) {
	for name, text := range map[string]string{
		"OpenSearchPrepareScript":  OpenSearchPrepareScript,
		"OpenSearchCleanScript":    OpenSearchCleanScript,
		"OpenSearchSnapshotScript": OpenSearchSnapshotScript,
		"OpenSearchRestoreScript":  OpenSearchRestoreScript,
		"OpenSearchUploadScript":   OpenSearchUploadScript,
		"OpenSearchDownloadScript": OpenSearchDownloadScript,
	} {
		if strings.Contains(text, "${") {
			t.Errorf("%s contains \"${\", which Nomad interpolates", name)
		}
		if strings.Contains(text, "pipefail") {
			t.Errorf("%s uses pipefail, which BusyBox ash may not have", name)
		}
	}
}

// A copy of an opensearch backup to another destination applies retention to its own extension.
func TestOpenSearchObjectExt(t *testing.T) {
	if got := ObjectExt(app.BackupOpenSearch); got != ".opensearch.tar.gz" {
		t.Errorf("ObjectExt(opensearch) = %q", got)
	}
}

func TestParseOpenSearchOutput(t *testing.T) {
	out := ParseSQLiteOutput("caravana-opensearch-snapshot indices=4\ncaravana-opensearch-restore indices=2\n" +
		"caravana-opensearch-download files=17\ncaravana-backup key=b/x/1791.opensearch.tar.gz bytes=900\n" +
		"caravana-expired 1700.opensearch.tar.gz\ncaravana-expired 1701.sqlite.gz\ncaravana-warning slow\n")
	if out.Indices != 2 || !out.IndicesRead || out.Cleaned || out.Files != 17 || out.Object != "b/x/1791.opensearch.tar.gz" || out.Bytes != 900 ||
		!slices.Equal(out.Expired, []string{"1700", "1701"}) || out.Warning != "slow" {
		t.Errorf("output = %+v", out)
	}
	if got := ParseSQLiteOutput("caravana-opensearch-snapshot indices=x\ncaravana-opensearch-download files=-1\n"); got.Indices != 0 || got.Files != 0 {
		t.Errorf("a marker without a number gave %+v", got)
	}
	if got := ParseSQLiteOutput("caravana-opensearch-snapshot indices=x\n"); got.IndicesRead {
		t.Errorf("a marker without a number was read: %+v", got)
	}
	if got := ParseSQLiteOutput("caravana-opensearch-restore indices=0\n"); got.Indices != 0 || !got.IndicesRead {
		t.Errorf("indices=0 gave %+v, want it read", got)
	}
	if got := ParseSQLiteOutput("caravana-started 1\ncaravana-failed snapshot: boom: it broke\n"); got.StartedTry != 1 || got.Failed != "snapshot: boom: it broke" {
		t.Errorf("the started and failed lines gave %+v", got)
	}
	// A line without a valid try number is ignored: the old words, no number, a sign, a space, a second word.
	for _, in := range []string{"", "caravana-started\n", "caravana-started \n", "caravana-started extra\n", "caravana-started 1 2\n", "caravana-started -1\n",
		"caravana-started +1\n", "caravana-started 0\n", "caravana-started 1x\n", "caravana-started 99999999999999999999\n", "caravana-startedx\n", "caravana-failed\n"} {
		if got := ParseSQLiteOutput(in); got.StartedTry != 0 || got.Failed != "" || got.HasMarker() {
			t.Errorf("%q gave a start or a failure: %+v", in, got)
		}
	}
	for _, in := range []string{"caravana-no-input\n", "caravana-no-input x\n", "caravana-no-input 1 2\n", "caravana-no-input -2\n", "caravana-no-input 0\n", "caravana-no-inputs 1\n"} {
		if got := ParseSQLiteOutput(in); got.NoInputTry != 0 {
			t.Errorf("%q read as no input: %+v", in, got)
		}
	}
	if got := ParseSQLiteOutput("caravana-started 1\ncaravana-no-input 1\n"); got.StartedTry != 1 || got.NoInputTry != 1 {
		t.Errorf("a result file that ends without its input = %+v, want try 1 started and without input", got)
	}
	// The step run again: the words of each try keep their own number, and the last line of each kind is kept.
	if got := ParseSQLiteOutput("caravana-started 1\ncaravana-no-input 1\ncaravana-started 2\n"); got.StartedTry != 2 || got.NoInputTry != 1 {
		t.Errorf("a result file of a step run again = %+v, want try 2 started, and no input only for try 1", got)
	}
	if got := ParseSQLiteOutput("caravana-started 1\ncaravana-no-input 1\ncaravana-started 2\ncaravana-no-input 2\n"); got.StartedTry != 2 || got.NoInputTry != 2 {
		t.Errorf("a result file of two runs without input = %+v, want try 2 for both", got)
	}
	if got := ParseSQLiteOutput("caravana-started 12\n"); got.StartedTry != 12 {
		t.Errorf("try 12 gave %+v", got)
	}
	if got := ParseSQLiteOutput("caravana-opensearch-clean\n"); !got.Cleaned {
		t.Errorf("the clean marker was not read: %+v", got)
	}
	for _, in := range []string{"", "caravana-opensearch-clean extra\n", "caravana-opensearch-cleaned\n"} {
		if got := ParseSQLiteOutput(in); got.Cleaned {
			t.Errorf("%q gave Cleaned", in)
		}
	}
}

// --- The scripts, under a real sh with fake curl, rclone and tar.

// fakeCurl answers like a cluster. It records every call and the configuration
// it was handed on its standard input (the login), and it plays a small
// OpenSearch: registering the repository makes its folder, taking a snapshot
// writes files into it. Rules in $FAKE_RULES ("METHOD<TAB>path prefix<TAB>code<TAB>
// body", the first that matches wins) override an answer; FAKE_HTTP_ONLY makes
// the TLS handshake fail (curl 35); FAKE_REFUSE refuses the connection;
// FAKE_WANT_CONFIG is the one login configuration it accepts.
const fakeCurl = `#!/bin/sh
echo "curl $*" >> "$FAKE_LOG"
out=; method=GET; url=; data=
while [ $# -gt 0 ]; do
  case "$1" in
    -K) shift; [ "$1" != - ] || cat >> "$FAKE_CURL_STDIN" ;;
    -o) shift; out=$1 ;;
    -X) shift; method=$1 ;;
    --max-time) shift; echo "max-time $1" >> "$FAKE_LOG" ;;
    --data-binary) shift; data=$1 ;;
    -w|-H) shift ;;
    -*) ;;
    *) url=$1 ;;
  esac
  shift
done
scheme=${url%%://*}
if [ "$scheme" = https ] && [ -n "$FAKE_HTTP_ONLY" ]; then
  echo "curl: (35) error:0A00010B:SSL routines::wrong version number" >&2
  exit 35
fi
if [ -n "$FAKE_REFUSE" ]; then
  echo "curl: (7) Failed to connect to 127.0.0.1 port 9200 after 0 ms: Couldn't connect to server" >&2
  exit 7
fi
path=${url#*://127.0.0.1:9200}
echo "call $method $path $scheme" >> "$FAKE_LOG"
[ -z "$data" ] || echo "data $data" >> "$FAKE_LOG"
if [ "$path" = / ]; then
  [ "$out" = /dev/null ] || echo '{"version":{}}' > "$out"
  exit 0
fi
reply() {
  printf '%s' "$2" > "$out"
  printf '%s' "$1"
  exit 0
}
if [ -n "$FAKE_WANT_CONFIG" ]; then
  if [ "$(cat "$FAKE_CURL_STDIN" 2>/dev/null | tail -n 1)" != "$FAKE_WANT_CONFIG" ]; then
    reply 401 'Unauthorized'
  fi
fi
if [ -f "$FAKE_RULES" ]; then
  while IFS='	' read -r rm rp rc rb; do
    case "$path" in
      "$rp"*) [ "$method" = "$rm" ] && reply "$rc" "$rb" ;;
    esac
  done < "$FAKE_RULES"
fi
case "$method $path" in
  "PUT /_snapshot/caravana")
    location=$(printf '%s' "$data" | sed -n 's/.*"location":"\([^"]*\)".*/\1/p')
    mkdir -p "$location" && echo "$location" > "$FAKE_STATE/location"
    reply 200 '{"acknowledged":true}' ;;
  "PUT /_snapshot/caravana/"*)
    location=$(cat "$FAKE_STATE/location")
    mkdir -p "$location/indices/abc/0" && echo latest > "$location/index.latest" && echo meta > "$location/meta-1.dat" && echo shard > "$location/indices/abc/0/__1"
    reply 200 '{"snapshot":{"snapshot":"1","uuid":"u","indices":["logs-1","orders"],"state":"SUCCESS","shards":{"total":2,"failed":0,"successful":2}}}' ;;
  "GET /_snapshot/caravana/_all")
    reply 200 '{"snapshots":[{"snapshot":"1700000000","uuid":"u","indices":["logs-1","orders"],"data_streams":[],"state":"SUCCESS","shards":{"total":2,"failed":0,"successful":2}}]}' ;;
  "POST /_snapshot/caravana/"*"/_restore"*)
    reply 200 '{"snapshot":{"snapshot":"1700000000","indices":["logs-1","orders"],"shards":{"total":2,"failed":0,"successful":2}}}' ;;
  *) reply 200 '{"acknowledged":true}' ;;
esac
`

// fakeOSTar can fail the archive or the extract, as a full disk would.
const fakeOSTar = `#!/bin/sh
[ -n "$UNDER_TIMEOUT" ] || { echo "tar ran outside timeout" >&2; exit 99; }
case "$*" in
  *-czf*) if [ -n "$FAKE_FAIL_TAR_C" ]; then echo "tar: $FAKE_FAIL_TAR_C" >&2; echo partial; exit 2; fi ;;
  *-xzf*) if [ -n "$FAKE_FAIL_TAR_X" ]; then echo "tar: $FAKE_FAIL_TAR_X" >&2; exit 2; fi ;;
esac
exec REALTAR "$@"
`

// fakeOSChown records what it was asked to do, as a test that isn't root can't
// chown. FAKE_FAIL_CHOWN makes it fail with that sentence.
const fakeOSChown = `#!/bin/sh
echo "chown $*" >> "$FAKE_LOG"
if [ -n "$FAKE_FAIL_CHOWN" ]; then echo "chown: $FAKE_FAIL_CHOWN" >&2; exit 1; fi
exit 0
`

// osOwner is the service's user as the prepare step reports it.
const osOwner = "1000:1001"

var (
	osTools     sync.Once
	osToolsPath string
	osToolsErr  error
)

func openSearchToolsDir(t *testing.T) string {
	t.Helper()
	realTar, err := exec.LookPath("tar")
	if err != nil {
		t.Skipf("tar not found: %v", err)
	}
	for _, tool := range []string{"sh", "grep", "sed", "cut", "tr", "head", "tail", "wc", "find", "mktemp", "basename", "dirname", "cat", "rm", "mkdir", "chmod", "date", "sort"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not found: %v", tool, err)
		}
	}
	osTools.Do(func() {
		osToolsPath, osToolsErr = os.MkdirTemp("", "caravana-opensearch-tools-")
		if osToolsErr != nil {
			return
		}
		for name, text := range map[string]string{
			"timeout": fakeTimeout,
			"rclone":  fakeSQLiteRclone,
			"curl":    fakeCurl,
			"tar":     strings.ReplaceAll(fakeOSTar, "REALTAR", realTar),
			"chown":   fakeOSChown,
		} {
			if osToolsErr = os.WriteFile(filepath.Join(osToolsPath, name), []byte(text), 0o755); osToolsErr != nil {
				return
			}
		}
	})
	if osToolsErr != nil {
		t.Fatalf("fake tools: %v", osToolsErr)
	}
	return osToolsPath
}

// osRun is a directory to run the opensearch scripts in: a volume "snapshots"
// under vols (the sidecar's view), the work directory and the fake bucket.
type osRun struct {
	*sqliteRun
	state, rules, stdinLog string
}

func newOpenSearchRun(t *testing.T) *osRun {
	t.Helper()
	r := &osRun{sqliteRun: &sqliteRun{t: t, dir: t.TempDir(), bin: openSearchToolsDir(t)}}
	r.vols = filepath.Join(r.dir, "vols")
	r.work = filepath.Join(r.dir, "alloc", "data", "caravana", "opensearch")
	r.bucket = filepath.Join(r.dir, "bucket")
	r.log = filepath.Join(r.dir, "calls.log")
	r.state = filepath.Join(r.dir, "state")
	r.rules = filepath.Join(r.dir, "rules")
	r.stdinLog = filepath.Join(r.dir, "curl-stdin.log")
	for _, d := range []string{filepath.Join(r.vols, "snapshots"), r.bucket, r.state, r.work} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

// run runs script with the fake cluster's environment added.
func (r *osRun) run(script, stdin string, env []string, args ...string) execResult {
	r.t.Helper()
	env = append(slices.Clone(env), "FAKE_STATE="+r.state, "FAKE_RULES="+r.rules, "FAKE_CURL_STDIN="+r.stdinLog, "TMPDIR="+r.dir)
	return r.exec(script, stdin, env, args...)
}

// rule makes the fake cluster answer method path... with code and body.
func (r *osRun) rule(method, prefix, code, body string) {
	r.t.Helper()
	f, err := os.OpenFile(r.rules, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(method + "\t" + prefix + "\t" + code + "\t" + body + "\n"); err != nil {
		r.t.Fatal(err)
	}
}

// calls lists "METHOD path" of every API call the fake cluster answered.
func (r *osRun) calls() []string {
	var out []string
	for line := range strings.Lines(r.callLog()) {
		if rest, ok := strings.CutPrefix(strings.TrimRight(line, "\n"), "call "); ok {
			out = append(out, rest)
		}
	}
	return out
}

// bodies lists the JSON bodies sent.
func (r *osRun) bodies() []string {
	var out []string
	for line := range strings.Lines(r.callLog()) {
		if rest, ok := strings.CutPrefix(strings.TrimRight(line, "\n"), "data "); ok {
			out = append(out, rest)
		}
	}
	return out
}

func (r *osRun) repoDir() string { return filepath.Join(r.vols, "snapshots") }

// A folder as OpenSearch leaves it after a snapshot.
func (r *osRun) snapshotFolder(request string) string {
	folder := filepath.Join(r.repoDir(), "caravana-"+request)
	r.write(filepath.Join(folder, "index.latest"), "latest")
	r.write(filepath.Join(folder, "meta-x.dat"), "meta")
	r.write(filepath.Join(folder, "indices", "abc", "0", "__1"), "shard data")
	return folder
}

// dataDir is /alloc/data of the run: the folder the prepare and clean steps' result files are in.
func (r *osRun) dataDir() string { return filepath.Dir(filepath.Dir(r.work)) }

// stepResult is the result file of the prepare or clean step of request "indexer-1"
// (OpenSearchStepResultPath).
func (r *osRun) stepResult(step string) string {
	return filepath.Join(r.dataDir(), "caravana-opensearch-indexer-1."+step+".result")
}

// prepare runs the prepare script for repo, as try 1 of request "indexer-1".
func (r *osRun) prepare(repo string, env ...string) execResult {
	r.t.Helper()
	return r.run(OpenSearchPrepareScript, "", env, repo, r.stepResult("prepare"), "1")
}

// clean runs the clean script as try 1 of request "indexer-1"; mode is "fresh" or "keep".
func (r *osRun) clean(repo, work, mode, owner string, env ...string) execResult {
	r.t.Helper()
	return r.run(OpenSearchCleanScript, "", env, repo, work, mode, owner, r.stepResult("clean-"+mode), "1")
}

func TestOpenSearchPrepareScript(t *testing.T) {
	t.Run("makes a missing repository folder and prints the user", func(t *testing.T) {
		r := newOpenSearchRun(t)
		repo := filepath.Join(r.dir, "snaps", "deep", "repo")
		res := r.prepare(repo)
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		info, err := os.Stat(repo)
		if err != nil || !info.IsDir() {
			t.Fatalf("repository folder = %v, %v", info, err)
		}
		if info.Mode().Perm()&0o002 != 0 {
			t.Errorf("the folder is world-writable: %v", info.Mode().Perm())
		}
		want := "caravana-opensearch-owner uid=" + strconv.Itoa(os.Getuid()) + " gid=" + strconv.Itoa(os.Getgid())
		if got := strings.TrimSpace(res.stdout); got != want {
			t.Errorf("stdout = %q, want %q", got, want)
		}
		if out := ParseSQLiteOutput(res.stdout); out.Owner != strconv.Itoa(os.Getuid())+":"+strconv.Itoa(os.Getgid()) {
			t.Errorf("parsed owner = %q", out.Owner)
		}
		if exists(r.work+"/x") || len(r.workFiles()) != 0 {
			t.Errorf("prepare wrote into the work directory: %v", r.workFiles())
		}
	})
	t.Run("an existing folder is left as it is", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.write(filepath.Join(r.repoDir(), "mine"), "keep")
		if res := r.prepare(r.repoDir()); res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if got := r.read(filepath.Join(r.repoDir(), "mine")); got != "keep" {
			t.Errorf("file = %q", got)
		}
	})
	t.Run("a path that isn't absolute is refused", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.prepare("relative/path")
		if res.code == 0 || res.lastLine() != "prepare: the repository's path is not usable" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if exists(filepath.Join(r.dir, "relative")) {
			t.Error("a relative folder was made")
		}
	})
	t.Run("a folder it can't make is a prepare failure", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.write(filepath.Join(r.dir, "afile"), "x")
		res := r.prepare(filepath.Join(r.dir, "afile", "repo"))
		if res.code == 0 || !strings.HasPrefix(res.lastLine(), "prepare: could not make the repository folder ") {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})
	t.Run("a folder it can't write to is refused", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root can write anywhere")
		}
		r := newOpenSearchRun(t)
		locked := filepath.Join(r.dir, "locked")
		if err := os.MkdirAll(locked, 0o555); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)
		res := r.prepare(locked)
		if res.code == 0 || !strings.HasPrefix(res.lastLine(), "prepare: the repository folder ") || !strings.HasSuffix(res.lastLine(), " is not writable by the service's user") {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})
	t.Run("the result file has the start and the owner line", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.prepare(r.repoDir())
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		file := ParseSQLiteOutput(r.read(r.stepResult("prepare")))
		if file.StartedTry != 1 || file.Owner != ParseSQLiteOutput(res.stdout).Owner || file.Owner == "" || file.Failed != "" {
			t.Errorf("result file = %+v, want try 1 started and the owner", file)
		}
		if ParseSQLiteOutput(res.stdout).StartedTry != 0 {
			t.Errorf("the start is on stdout: %q", res.stdout)
		}
	})
	t.Run("a result file it can't write is no failure, the marker is on stdout", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.run(OpenSearchPrepareScript, "", nil, r.repoDir(), filepath.Join(r.dir, "no-such-dir", "prepare.result"), "1")
		if res.code != 0 || ParseSQLiteOutput(res.stdout).Owner == "" {
			t.Errorf("exit %d, stdout %q, stderr %q; want the owner on stdout", res.code, res.stdout, res.stderr)
		}
	})
	t.Run("a failure is left in the result file", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.prepare("relative/path")
		want := "prepare: the repository's path is not usable"
		file := ParseSQLiteOutput(r.read(r.stepResult("prepare")))
		if res.code == 0 || res.lastLine() != want || file.StartedTry != 1 || file.Failed != want || file.Owner != "" {
			t.Errorf("exit %d, last line %q, result file %+v", res.code, res.lastLine(), file)
		}
	})
	t.Run("a request without a result file is refused", func(t *testing.T) {
		r := newOpenSearchRun(t)
		repo := filepath.Join(r.dir, "new-repo")
		res := r.run(OpenSearchPrepareScript, "", nil, repo, "", "1")
		if res.code == 0 || res.lastLine() != "prepare: the request names no result file" || exists(repo) {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})
	for _, try := range []string{"", "x", "1x", "-1", "$(id)"} {
		t.Run("the try "+try+" is refused", func(t *testing.T) {
			r := newOpenSearchRun(t)
			repo := filepath.Join(r.dir, "new-repo")
			res := r.run(OpenSearchPrepareScript, "", nil, repo, r.stepResult("prepare"), try)
			want := "prepare: the try number is not usable"
			file := ParseSQLiteOutput(r.read(r.stepResult("prepare")))
			if res.code == 0 || res.lastLine() != want || file.StartedTry != 0 || file.Failed != want || exists(repo) {
				t.Errorf("exit %d, last line %q, result file %+v, repository made %v", res.code, res.lastLine(), file, exists(repo))
			}
		})
	}
}

func TestParseOpenSearchOwner(t *testing.T) {
	for in, want := range map[string]string{
		"caravana-opensearch-owner uid=1000 gid=0\n":           "1000:0",
		"junk\ncaravana-opensearch-owner uid=0 gid=0\r\n":      "0:0",
		"caravana-opensearch-owner uid=1000\n":                 "",
		"caravana-opensearch-owner uid=1000 gid=$(id)\n":       "",
		"caravana-opensearch-owner uid=-1 gid=5\n":             "",
		"caravana-opensearch-owner uid= gid=5\n":               "",
		"caravana-opensearch-owner uid=1000 gid=12345678901\n": "",
		"caravana-opensearch-owner gid=5 uid=1000\n":           "",
		"caravana-opensearch-owner uid=1000 gid=5 extra\n":     "",
	} {
		if got := ParseSQLiteOutput(in).Owner; got != want {
			t.Errorf("Owner(%q) = %q, want %q", in, got, want)
		}
	}
	for s, ok := range map[string]bool{"1000:1000": true, "0:0": true, "": false, "1000": false, "a:b": false, "1:2:3": false, "1: 2": false} {
		if ValidOwner(s) != ok {
			t.Errorf("ValidOwner(%q) = %v", s, !ok)
		}
	}
}

func TestOpenSearchCleanScript(t *testing.T) {
	t.Run("removes the folders of earlier runs, only those", func(t *testing.T) {
		r := newOpenSearchRun(t)
		repo := r.repoDir()
		r.write(filepath.Join(repo, "caravana-old-1", "index.latest"), "x")
		r.write(filepath.Join(repo, "caravana-old-2", "deep", "file"), "x")
		r.write(filepath.Join(repo, "mine", "keep"), "mine")
		r.write(filepath.Join(repo, "caravana-file"), "a file, not a folder")
		if err := os.Symlink(filepath.Join(repo, "mine"), filepath.Join(repo, "caravana-link")); err != nil {
			t.Fatal(err)
		}
		res := r.clean(repo, r.work, "fresh", osOwner)
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if !ParseSQLiteOutput(res.stdout).Cleaned {
			t.Errorf("stdout = %q, want the clean marker", res.stdout)
		}
		for _, gone := range []string{"caravana-old-1", "caravana-old-2"} {
			if exists(filepath.Join(repo, gone)) {
				t.Errorf("%s is still there", gone)
			}
		}
		for _, kept := range []string{"mine/keep", "caravana-file", "caravana-link"} {
			if !exists(filepath.Join(repo, kept)) {
				t.Errorf("%s was removed", kept)
			}
		}
		if got := r.read(filepath.Join(repo, "mine", "keep")); got != "mine" {
			t.Errorf("a link's target was changed: %q", got)
		}
	})
	t.Run("the first clean of a run empties the work directory, the last one doesn't", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.write(filepath.Join(r.work, "old.snapshot.result"), "x")
		r.write(filepath.Join(r.work, "old.upload.result.work", "tar.err"), "x")
		r.clean(r.repoDir(), r.work, "keep", osOwner)
		if got := r.workFiles(); len(got) != 2 {
			t.Fatalf("work after a keep clean = %v, want both kept", got)
		}
		res := r.clean(r.repoDir(), r.work, "fresh", osOwner)
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if got := r.workFiles(); len(got) != 0 {
			t.Errorf("work after a fresh clean = %v, want empty", got)
		}
	})
	t.Run("the work directory is the service's user's, mode 0770, and no repository folder is made", func(t *testing.T) {
		r := newOpenSearchRun(t)
		fresh := filepath.Join(r.dir, "new", "work")
		repo := filepath.Join(r.dir, "no-such-repo", "snapshots")
		res := r.clean(repo, fresh, "fresh", osOwner)
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		info, err := os.Stat(fresh)
		if err != nil || info.Mode().Perm() != 0o770 {
			t.Errorf("%s = %v, %v; want mode 0770", fresh, info, err)
		}
		if want := "chown " + osOwner + " " + fresh; !strings.Contains(r.callLog(), want+"\n") {
			t.Errorf("chown was not asked for %q; log:\n%s", want, r.callLog())
		}
		if exists(repo) {
			t.Error("clean made the repository folder; prepare does")
		}
	})
	t.Run("an existing world-writable work directory is closed", func(t *testing.T) {
		r := newOpenSearchRun(t)
		if err := os.Chmod(r.work, 0o777); err != nil {
			t.Fatal(err)
		}
		if res := r.clean(r.repoDir(), r.work, "keep", osOwner); res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if info, err := os.Stat(r.work); err != nil || info.Mode().Perm() != 0o770 {
			t.Errorf("%s = %v, %v; want mode 0770", r.work, info, err)
		}
	})
	t.Run("an owner that isn't two numbers is refused before anything is touched", func(t *testing.T) {
		for _, owner := range []string{"", "1000", "root:root", "1000:", ":1000", "1000:1000:0", "1000:$(id)", "-1:5", "1000;touch PWNED:1"} {
			r := newOpenSearchRun(t)
			fresh := filepath.Join(r.dir, "new", "work")
			res := r.clean(r.repoDir(), fresh, "fresh", owner)
			if res.code == 0 || !strings.HasPrefix(res.lastLine(), "clean: ") {
				t.Errorf("owner %q: exit %d, last line %q", owner, res.code, res.lastLine())
			}
			if exists(fresh) || strings.Contains(r.callLog(), "chown") {
				t.Errorf("owner %q: the script went on (work made: %v, log %q)", owner, exists(fresh), r.callLog())
			}
		}
	})
	t.Run("a chown that fails fails the step", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.clean(r.repoDir(), r.work, "fresh", osOwner, "FAKE_FAIL_CHOWN=Operation not permitted")
		if res.code == 0 || !strings.HasPrefix(res.lastLine(), "clean: could not give ") {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if ParseSQLiteOutput(res.stdout).Cleaned {
			t.Errorf("a failed clean printed its marker: %q", res.stdout)
		}
	})
	t.Run("a path that isn't absolute is refused", func(t *testing.T) {
		r := newOpenSearchRun(t)
		if res := r.clean("relative", r.work, "fresh", osOwner); res.code == 0 || !strings.HasPrefix(res.lastLine(), "clean: ") {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})
	t.Run("the result file has the start and the marker", func(t *testing.T) {
		r := newOpenSearchRun(t)
		for _, mode := range []string{"fresh", "keep"} {
			res := r.clean(r.repoDir(), r.work, mode, osOwner)
			if res.code != 0 {
				t.Fatalf("%s: exit %d: %s", mode, res.code, res.stderr)
			}
			file := ParseSQLiteOutput(r.read(r.stepResult("clean-" + mode)))
			if file.StartedTry != 1 || !file.Cleaned || file.Failed != "" {
				t.Errorf("%s: result file = %+v, want try 1 started and the marker", mode, file)
			}
			if out := ParseSQLiteOutput(res.stdout); !out.Cleaned || out.StartedTry != 0 {
				t.Errorf("%s: stdout = %q, want the marker and no start", mode, res.stdout)
			}
		}
	})
	t.Run("a result file it can't write is no failure, the marker is on stdout", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.run(OpenSearchCleanScript, "", nil, r.repoDir(), r.work, "keep", osOwner, filepath.Join(r.dir, "no-such-dir", "clean.result"), "1")
		if res.code != 0 || !ParseSQLiteOutput(res.stdout).Cleaned {
			t.Errorf("exit %d, stdout %q, stderr %q; want the marker on stdout", res.code, res.stdout, res.stderr)
		}
	})
	t.Run("a failure is left in the result file", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.clean(r.repoDir(), r.work, "fresh", osOwner, "FAKE_FAIL_CHOWN=Operation not permitted")
		file := ParseSQLiteOutput(r.read(r.stepResult("clean-fresh")))
		if res.code == 0 || file.StartedTry != 1 || file.Cleaned || file.Failed != res.lastLine() || !strings.HasPrefix(file.Failed, "clean: could not give ") {
			t.Errorf("exit %d, last line %q, result file %+v", res.code, res.lastLine(), file)
		}
	})
	t.Run("a request without a result file is refused", func(t *testing.T) {
		r := newOpenSearchRun(t)
		fresh := filepath.Join(r.dir, "new", "work")
		res := r.run(OpenSearchCleanScript, "", nil, r.repoDir(), fresh, "fresh", osOwner, "", "1")
		if res.code == 0 || res.lastLine() != "clean: the request names no result file" || exists(fresh) {
			t.Errorf("exit %d, last line %q, work made %v", res.code, res.lastLine(), exists(fresh))
		}
	})
	for _, try := range []string{"", "x", "1x", "-1", "$(id)"} {
		t.Run("the try "+try+" is refused", func(t *testing.T) {
			r := newOpenSearchRun(t)
			fresh := filepath.Join(r.dir, "new", "work")
			res := r.run(OpenSearchCleanScript, "", nil, r.repoDir(), fresh, "fresh", osOwner, r.stepResult("clean-fresh"), try)
			want := "clean: the try number is not usable"
			file := ParseSQLiteOutput(r.read(r.stepResult("clean-fresh")))
			if res.code == 0 || res.lastLine() != want || file.StartedTry != 0 || file.Failed != want || exists(fresh) {
				t.Errorf("exit %d, last line %q, result file %+v, work made %v", res.code, res.lastLine(), file, exists(fresh))
			}
		})
	}
	// The step result files are beside each other in /alloc/data. The first clean of a run removes the ones of
	// earlier runs, and nothing else there.
	t.Run("only a fresh clean removes the step result files of earlier runs, and only those", func(t *testing.T) {
		earlier := []string{
			"caravana-opensearch-old-1.prepare.result",
			"caravana-opensearch-old-1.clean-keep.result",
			"caravana-opensearch-indexer-10.prepare.result", // a request ID that starts like this run's
		}
		ours := []string{"caravana-opensearch-indexer-1.prepare.result"}
		others := []string{"caravana-not-found", "backup.dump", "scan.txt", "caravana-opensearch-notes.txt", "other-opensearch-x.prepare.result"}
		setup := func() *osRun {
			r := newOpenSearchRun(t)
			for _, name := range slices.Concat(earlier, ours, others) {
				r.write(filepath.Join(r.dataDir(), name), "x")
			}
			return r
		}
		check := func(r *osRun, mode string, gone []string) {
			t.Helper()
			if res := r.clean(r.repoDir(), r.work, mode, osOwner); res.code != 0 {
				t.Fatalf("%s: exit %d: %s", mode, res.code, res.stderr)
			}
			for _, name := range slices.Concat(earlier, ours, others, []string{"caravana-opensearch-indexer-1.clean-" + mode + ".result"}) {
				if want := !slices.Contains(gone, name); exists(filepath.Join(r.dataDir(), name)) != want {
					t.Errorf("%s: %s present = %v, want %v", mode, name, !want, want)
				}
			}
		}
		check(setup(), "fresh", earlier)
		check(setup(), "keep", nil)
	})
}

const sentinelPassword = `pw-sentinel-061 "quoted" back\slash $HOME $(id) 'q'`

// snapshot runs the snapshot script for request "indexer-1", ts 1791, port 9200.
func (r *osRun) snapshot(stdin string, env ...string) execResult {
	return r.run(OpenSearchSnapshotScript, StepInput(stdin), env, "/usr/share/opensearch/snapshots", "indexer-1", "1791", "9200", "600",
		filepath.Join(r.work, "indexer-1.snapshot.result"), "1")
}

func (r *osRun) restore(stdin string, env ...string) execResult {
	return r.run(OpenSearchRestoreScript, StepInput(stdin), env, "/usr/share/opensearch/snapshots", "indexer-1", "9200", "600",
		filepath.Join(r.work, "indexer-1.restore.result"), "1")
}

func TestOpenSearchSnapshotScript(t *testing.T) {
	t.Run("registers the folder, snapshots every non-dot index, and unregisters", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.snapshot("")
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		wantCalls := []string{
			"GET / https", // the probe: https first
			"DELETE /_snapshot/caravana https",
			"PUT /_snapshot/caravana https",
			"PUT /_snapshot/caravana/1791?wait_for_completion=true https",
			"DELETE /_snapshot/caravana https",
		}
		if got := r.calls(); !slices.Equal(got, wantCalls) {
			t.Errorf("calls = %v, want %v", got, wantCalls)
		}
		bodies := r.bodies()
		if len(bodies) != 2 ||
			bodies[0] != `{"type":"fs","settings":{"location":"/usr/share/opensearch/snapshots/caravana-indexer-1"}}` ||
			bodies[1] != `{"indices":"*,-.*","include_global_state":false}` {
			t.Errorf("bodies = %q", bodies)
		}
		if out := ParseSQLiteOutput(res.stdout); out.Indices != 2 {
			t.Errorf("output = %+v, want 2 indices", out)
		}
		if got := r.read(filepath.Join(r.work, "indexer-1.snapshot.result")); got != "caravana-started 1\n"+res.stdout {
			t.Errorf("result file = %q, want its start and then stdout %q", got, res.stdout)
		}
		if strings.Contains(r.callLog(), "timeout") {
			t.Error("the service's script used timeout, which its image may not have")
		}
	})

	t.Run("every call counts against what is left of the limit", func(t *testing.T) {
		r := newOpenSearchRun(t)
		if res := r.snapshot(""); res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		n := 0
		for line := range strings.Lines(r.callLog()) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "max-time "); ok {
				n++
				if v == "0" || len(v) > 3 {
					t.Errorf("max-time %s, want 1 to 600", v)
				}
			}
		}
		if n < 5 {
			t.Errorf("%d calls with --max-time, want every one", n)
		}
	})

	t.Run("the login is a curl configuration on stdin, escaped, and in no argument", func(t *testing.T) {
		r := newOpenSearchRun(t)
		stdin := "OPENSEARCH_USER=admin\nOPENSEARCH_PASSWORD=" + sentinelPassword + "\n"
		want := `user = "admin:pw-sentinel-061 \"quoted\" back\\slash $HOME $(id) 'q'"`
		res := r.snapshot(stdin, "FAKE_WANT_CONFIG="+want)
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if got := r.read(r.stdinLog); !strings.Contains(got, want+"\n") {
			t.Errorf("curl's configuration = %q, want the line %q", got, want)
		}
		for _, text := range []string{r.callLog(), res.stdout, res.stderr} {
			if strings.Contains(text, "pw-sentinel-061") || strings.Contains(text, "admin:") {
				t.Errorf("the login is in an argument, a log or an output: %q", text)
			}
		}
		if !strings.Contains(r.callLog(), "curl -K - ") {
			t.Error("the calls didn't take their login with -K -")
		}
	})

	t.Run("a wrong login is the hint, naming the variables", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.snapshot("OPENSEARCH_USER=admin\nOPENSEARCH_PASSWORD=nope\n", `FAKE_WANT_CONFIG=user = "admin:right"`)
		if res.code == 0 || res.lastLine() != "snapshot: "+OpenSearchLoginRefused {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})

	t.Run("no login at all calls without credentials", func(t *testing.T) {
		r := newOpenSearchRun(t)
		if res := r.snapshot(""); res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if strings.Contains(r.callLog(), "-K") {
			t.Error("a call carried a configuration with no login")
		}
	})

	t.Run("a line break in the login is refused", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.snapshot("OPENSEARCH_USER=admin\nOPENSEARCH_PASSWORD=a\rb\n")
		if res.code == 0 || res.lastLine() != "snapshot: the login has a line break" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if len(r.calls()) != 0 {
			t.Errorf("calls were made: %v", r.calls())
		}
	})

	t.Run("falls back to http only when the TLS handshake fails", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.snapshot("", "FAKE_HTTP_ONLY=1")
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		for _, c := range r.calls() {
			if !strings.HasSuffix(c, " http") {
				t.Errorf("call %q went over https after the handshake failed", c)
			}
		}
		if len(r.calls()) != 5 {
			t.Errorf("calls = %v, want the probe and four calls", r.calls())
		}
	})

	t.Run("a refused connection is not retried over http", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.snapshot("", "FAKE_REFUSE=1")
		if res.code == 0 || !strings.HasPrefix(res.lastLine(), "snapshot: curl: (7) Failed to connect") {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if got := strings.Count(r.callLog(), "curl -sSk"); got != 1 {
			t.Errorf("curl ran %d times, want only the https probe", got)
		}
	})

	t.Run("a repository outside path.repo is OpenSearch's own sentence", func(t *testing.T) {
		r := newOpenSearchRun(t)
		reason := `[caravana] location [/usr/share/opensearch/snapshots/caravana-indexer-1] doesn't match any of the locations specified by path.repo because this setting is empty`
		r.rule("PUT", "/_snapshot/caravana", "500", `{"error":{"root_cause":[{"type":"repository_exception","reason":"`+reason+`"}],"type":"repository_exception","reason":"`+reason+`"},"status":500}`)
		res := r.snapshot("")
		if res.code == 0 || res.lastLine() != "snapshot: "+reason {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})

	t.Run("a reason with escaped quotes is unescaped", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("PUT", "/_snapshot/caravana", "400", `{"error":{"reason":"bad \"setting\" here \\ ok"},"status":400}`)
		res := r.snapshot("")
		if res.lastLine() != `snapshot: bad "setting" here \ ok` {
			t.Errorf("last line %q", res.lastLine())
		}
	})

	t.Run("an answer with no reason says the status", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("PUT", "/_snapshot/caravana/", "503", `Service Unavailable`)
		res := r.snapshot("")
		if res.code == 0 || res.lastLine() != "snapshot: OpenSearch answered HTTP 503" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})

	t.Run("a failed shard fails the run and the repository is unregistered", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("PUT", "/_snapshot/caravana/", "200",
			`{"snapshot":{"snapshot":"1791","indices":["a"],"state":"PARTIAL","failures":[{"index":"a","shard_id":0,"reason":"disk full"}],"shards":{"total":2,"failed":1,"successful":1}}}`)
		res := r.snapshot("")
		if res.code == 0 || res.lastLine() != "snapshot: the snapshot ended partial: disk full" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		calls := r.calls()
		if len(calls) < 4 || calls[len(calls)-1] != "DELETE /_snapshot/caravana https" {
			t.Errorf("calls = %v, want a last unregister", calls)
		}
	})

	t.Run("a success with a failed shard is not a success", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("PUT", "/_snapshot/caravana/", "200", `{"snapshot":{"state":"SUCCESS","shards":{"total":2,"failed":1,"successful":1}}}`)
		if res := r.snapshot(""); res.code == 0 {
			t.Error("the run succeeded")
		}
	})

	t.Run("the inputs are checked", func(t *testing.T) {
		r := newOpenSearchRun(t)
		for name, args := range map[string][]string{
			"timestamp": {"/r", "indexer-1", "17x91", "9200", "600", "", "1"},
			"request":   {"/r", "../x", "1791", "9200", "600", "", "1"},
			"port":      {"/r", "indexer-1", "1791", "92 00", "600", ""},
			"path":      {"r", "indexer-1", "1791", "9200", "600", "", "1"},
		} {
			res := r.run(OpenSearchSnapshotScript, "", nil, args...)
			if res.code == 0 || !strings.HasPrefix(res.lastLine(), "snapshot: ") {
				t.Errorf("%s: exit %d, last line %q", name, res.code, res.lastLine())
			}
		}
		if len(r.calls()) != 0 {
			t.Errorf("calls were made: %v", r.calls())
		}
	})
}

func TestOpenSearchRestoreScript(t *testing.T) {
	t.Run("closes what exists, restores the snapshot's indices and unregisters", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.restore("")
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		wantCalls := []string{
			"GET / https",
			"DELETE /_snapshot/caravana https",
			"PUT /_snapshot/caravana https",
			"GET /_snapshot/caravana/_all https",
			"POST /logs-1,orders/_close?ignore_unavailable=true https",
			"POST /_snapshot/caravana/1700000000/_restore?wait_for_completion=true https",
			"DELETE /_snapshot/caravana https",
		}
		if got := r.calls(); !slices.Equal(got, wantCalls) {
			t.Errorf("calls = %v, want %v", got, wantCalls)
		}
		bodies := r.bodies()
		if len(bodies) != 2 ||
			bodies[0] != `{"type":"fs","settings":{"location":"/usr/share/opensearch/snapshots/caravana-indexer-1","readonly":true}}` ||
			bodies[1] != `{"indices":"logs-1,orders","include_global_state":false}` {
			t.Errorf("bodies = %q", bodies)
		}
		if out := ParseSQLiteOutput(res.stdout); out.Indices != 2 {
			t.Errorf("output = %+v, want 2 indices", out)
		}
	})

	t.Run("a restore that fails opens the indices again and says so", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("POST", "/_snapshot/caravana/", "500", `{"error":{"reason":"shard failed to recover"},"status":500}`)
		res := r.restore("")
		if res.code == 0 || res.lastLine() != "restore: shard failed to recover; the indices it closed were opened again" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		calls := r.calls()
		if !slices.Contains(calls, "POST /logs-1,orders/_open?ignore_unavailable=true https") {
			t.Errorf("calls = %v, want the open", calls)
		}
		if calls[len(calls)-1] != "DELETE /_snapshot/caravana https" {
			t.Errorf("the last call = %q, want the unregister", calls[len(calls)-1])
		}
	})

	t.Run("when it can't open them again it says they may still be closed", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("POST", "/_snapshot/caravana/", "500", `{"error":{"reason":"boom"},"status":500}`)
		r.rule("POST", "/logs-1,orders/_open", "500", `{"error":{"reason":"nope"},"status":500}`)
		res := r.restore("")
		if res.code == 0 || res.lastLine() != "restore: boom; opening the indices it closed again failed, so they may still be closed" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})

	t.Run("failed shards in a good answer fail the restore", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("POST", "/_snapshot/caravana/", "200", `{"snapshot":{"shards":{"total":2,"failed":1,"successful":1}}}`)
		res := r.restore("")
		if res.code == 0 || !strings.HasPrefix(res.lastLine(), "restore: some shards could not be restored; the indices it closed were opened again") {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})

	t.Run("a close that fails opens them again too", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("POST", "/logs-1,orders/_close", "403", `{"error":{"reason":"no permissions for [indices:admin/close]"},"status":403}`)
		res := r.restore("")
		if res.code == 0 || res.lastLine() != "restore: no permissions for [indices:admin/close]; the indices it closed were opened again" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if slices.ContainsFunc(r.calls(), func(c string) bool { return strings.Contains(c, "_restore") }) {
			t.Error("it restored after the close failed")
		}
	})

	t.Run("a snapshot with no indices restores nothing", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("GET", "/_snapshot/caravana/_all", "200", `{"snapshots":[{"snapshot":"1700000000","indices":[],"state":"SUCCESS"}]}`)
		res := r.restore("")
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		for _, c := range r.calls() {
			if strings.Contains(c, "_close") || strings.Contains(c, "_restore") {
				t.Errorf("call %q for a snapshot with no indices", c)
			}
		}
		if out := ParseSQLiteOutput(res.stdout); out.Indices != 0 || !strings.Contains(res.stdout, "indices=0") {
			t.Errorf("stdout = %q", res.stdout)
		}
	})

	t.Run("a snapshot that isn't complete is refused before anything is closed", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("GET", "/_snapshot/caravana/_all", "200", `{"snapshots":[{"snapshot":"1700000000","indices":["a"],"state":"PARTIAL"}]}`)
		res := r.restore("")
		if res.code == 0 || res.lastLine() != "restore: the snapshot in the backup is not complete (state partial)" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if slices.ContainsFunc(r.calls(), func(c string) bool { return strings.Contains(c, "_close") }) {
			t.Error("an index was closed")
		}
	})

	t.Run("an index name it can't put in a URL is refused before anything is closed", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("GET", "/_snapshot/caravana/_all", "200", `{"snapshots":[{"snapshot":"1700000000","indices":["ok","bad%2Fname"],"state":"SUCCESS"}]}`)
		res := r.restore("")
		if res.code == 0 || !strings.HasPrefix(res.lastLine(), "restore: the snapshot has an index whose name") {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if slices.ContainsFunc(r.calls(), func(c string) bool { return strings.Contains(c, "_close") }) {
			t.Error("an index was closed")
		}
	})

	t.Run("a folder with no snapshot in it is refused", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("GET", "/_snapshot/caravana/_all", "200", `{"snapshots":[]}`)
		res := r.restore("")
		if res.code == 0 || res.lastLine() != "restore: the backup holds no snapshot Caravana can read" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})

	t.Run("the login is sent the same way and a refusal is the hint", func(t *testing.T) {
		r := newOpenSearchRun(t)
		stdin := "OPENSEARCH_USER=admin\nOPENSEARCH_PASSWORD=" + sentinelPassword + "\n"
		res := r.restore(stdin, `FAKE_WANT_CONFIG=user = "admin:other"`)
		if res.code == 0 || res.lastLine() != "restore: "+OpenSearchLoginRefused {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if strings.Contains(r.callLog(), "pw-sentinel-061") || strings.Contains(res.stderr, "pw-sentinel-061") {
			t.Error("the password is in a call or the output")
		}
	})
}

const osKey = "sk-sentinel-061"

// osDestLines is the destination's settings as a script reads them; osDest adds the end line.
func osDestLines() string {
	return strings.Join([]string{
		"RCLONE_CONFIG_DEST_TYPE=s3",
		"RCLONE_CONFIG_DEST_SECRET_ACCESS_KEY=" + osKey,
	}, "\n") + "\n"
}

func osDest() string { return StepInput(osDestLines()) }

func (r *osRun) upload(folder, ts, keep, pinned string, env ...string) execResult {
	env = append(slices.Clone(env), "FAKE_SECRET="+osKey)
	return r.run(OpenSearchUploadScript, osDest(), env, folder, "b/logs/indexer", ts, keep, "600", pinned, filepath.Join(r.work, "indexer-1.upload.result"), "1")
}

func (r *osRun) download(object, folder string, env ...string) execResult {
	env = append(slices.Clone(env), "FAKE_SECRET="+osKey)
	return r.run(OpenSearchDownloadScript, osDest(), env, object, folder, "600", filepath.Join(r.work, "indexer-2.download.result"), osOwner, "1")
}

func TestOpenSearchUploadScript(t *testing.T) {
	t.Run("tars the folder into the destination and removes it", func(t *testing.T) {
		r := newOpenSearchRun(t)
		folder := r.snapshotFolder("indexer-1")
		res := r.upload(folder, "1791", "3", "")
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		obj := filepath.Join(r.bucket, "b/logs/indexer/1791.opensearch.tar.gz")
		info, err := os.Stat(obj)
		if err != nil {
			t.Fatal(err)
		}
		listing, err := exec.Command("tar", "-tzf", obj).Output()
		if err != nil || !strings.Contains(string(listing), "index.latest") || !strings.Contains(string(listing), "__1") {
			t.Errorf("the object isn't the snapshot folder (err %v): %s", err, listing)
		}
		out := ParseSQLiteOutput(res.stdout)
		if out.Object != "b/logs/indexer/1791.opensearch.tar.gz" || out.Bytes != info.Size() {
			t.Errorf("output = %+v, want the object and its size %d", out, info.Size())
		}
		if !out.Uploaded || !strings.HasSuffix(res.stdout, "\ncaravana-upload-done\n") {
			t.Errorf("output = %q, want the done line as its last line", res.stdout)
		}
		if exists(folder) {
			t.Error("the snapshot folder is still there")
		}
		if got := r.workFiles(); !slices.Equal(got, []string{"indexer-1.upload.result"}) {
			t.Errorf("work dir = %v, want only the result", got)
		}
		if got := r.read(filepath.Join(r.work, "indexer-1.upload.result")); got != "caravana-started 1\n"+res.stdout {
			t.Errorf("result file = %q, want its start and then stdout %q", got, res.stdout)
		}
		if got := r.read(filepath.Join(r.work, "indexer-1.upload.result")); !strings.HasSuffix(got, "\ncaravana-upload-done\n") {
			t.Errorf("result file = %q, want the done line as its last line", got)
		}
		for _, prog := range []string{"tar", "rclone"} {
			if len(r.timeouts(prog)) == 0 {
				t.Errorf("no call to %s ran under timeout", prog)
			}
		}
		for _, text := range []string{res.stdout, res.stderr, r.callLog()} {
			if strings.Contains(text, osKey) {
				t.Error("the secret key is in an output or an argument")
			}
		}
	})

	t.Run("a failed upload leaves no object and removes the folder", func(t *testing.T) {
		r := newOpenSearchRun(t)
		folder := r.snapshotFolder("indexer-1")
		res := r.upload(folder, "1791", "3", "", "FAKE_PARTIAL_RCAT=1")
		if res.code == 0 || res.lastLine() != "upload: Failed to rcat: the connection broke" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if got := r.bucketFiles(); len(got) != 0 {
			t.Errorf("bucket = %v, want the partial object deleted", got)
		}
		if exists(folder) {
			t.Error("the snapshot folder is still there")
		}
		if got := r.read(filepath.Join(r.work, "indexer-1.upload.result")); strings.Contains(got, "caravana-upload-done") {
			t.Errorf("a failed upload printed the done line: %q", got)
		}
	})

	t.Run("a tar that fails is a failed upload even though rclone was happy", func(t *testing.T) {
		r := newOpenSearchRun(t)
		folder := r.snapshotFolder("indexer-1")
		res := r.upload(folder, "1791", "3", "", "FAKE_FAIL_TAR_C=No space left on device")
		if res.code == 0 || res.lastLine() != "upload: tar: No space left on device" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if got := r.bucketFiles(); len(got) != 0 {
			t.Errorf("bucket = %v, want the truncated object deleted", got)
		}
	})

	t.Run("a folder with no snapshot in it is refused, and still removed", func(t *testing.T) {
		r := newOpenSearchRun(t)
		folder := filepath.Join(r.repoDir(), "caravana-indexer-1")
		r.write(filepath.Join(folder, "stray"), "x")
		res := r.upload(folder, "1791", "3", "")
		if res.code == 0 || res.lastLine() != "upload: the snapshot folder has no snapshot in it" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if len(r.bucketFiles()) != 0 {
			t.Error("something was uploaded")
		}
		if exists(folder) {
			t.Error("the folder is still there")
		}
	})

	t.Run("a folder that isn't one of Caravana's is never removed", func(t *testing.T) {
		r := newOpenSearchRun(t)
		folder := filepath.Join(r.repoDir(), "mine")
		r.write(filepath.Join(folder, "index.latest"), "x")
		res := r.upload(folder, "1791", "3", "")
		if res.code == 0 || res.lastLine() != "upload: the snapshot folder's path is not usable" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if !exists(filepath.Join(folder, "index.latest")) {
			t.Error("a folder of the owner's was removed")
		}
	})

	t.Run("a timestamp that is no number is refused", func(t *testing.T) {
		r := newOpenSearchRun(t)
		folder := r.snapshotFolder("indexer-1")
		if res := r.upload(folder, "17x", "3", ""); res.code == 0 || res.lastLine() != "upload: the request has no timestamp" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
	})
}

// Retention is sqlite's, with its own extension: only <digits>.opensearch.tar.gz
// count, pinned ones stay and don't count against keep, never this run's.
func TestOpenSearchUploadRetention(t *testing.T) {
	tests := []struct {
		name        string
		existing    []string
		keep, ts    string
		pinned      string
		wantLeft    []string
		wantExpired []string
		wantWarning string
	}{
		{name: "the oldest beyond KEEP go", existing: []string{"1700", "1701", "1702", "1703"}, keep: "3", ts: "1791",
			wantLeft: []string{"1702", "1703", "1791"}, wantExpired: []string{"1700", "1701"}},
		{name: "a pinned backup is kept and doesn't count against KEEP", existing: []string{"1700", "1701", "1702", "1703"}, keep: "2", ts: "1791",
			pinned: "1700", wantLeft: []string{"1700", "1703", "1791"}, wantExpired: []string{"1701", "1702"}},
		{name: "the new backup is never deleted, pins or not", existing: []string{"1800", "1801"}, keep: "1", ts: "1791",
			pinned: "1801", wantLeft: []string{"1791", "1800", "1801"}},
		{name: "a pin list that is not digits deletes nothing and says so", existing: []string{"1700", "1701"}, keep: "1", ts: "1791",
			pinned: "1700 $(touch x)", wantLeft: []string{"1700", "1701", "1791"},
			wantWarning: "the backup is kept, but old backups were not removed: the list of pinned backups is not valid"},
		{name: "no KEEP deletes nothing", existing: []string{"1700", "1701"}, keep: "", ts: "1791",
			wantLeft: []string{"1700", "1701", "1791"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newOpenSearchRun(t)
			for _, ts := range tt.existing {
				r.write(filepath.Join(r.bucket, "b/logs/indexer", ts+".opensearch.tar.gz"), "old "+ts)
			}
			// Another engine's objects, or a different name, are not ours to delete.
			others := []string{"b/logs/indexer/1500.sqlite.gz", "b/logs/indexer/1600.tar.gz", "b/logs/indexer/latest.opensearch.tar.gz", "b/logs/indexer/notes/readme"}
			for _, o := range others {
				r.write(filepath.Join(r.bucket, o), "keep me")
			}
			folder := r.snapshotFolder("indexer-1")
			res := r.upload(folder, tt.ts, tt.keep, tt.pinned)
			if res.code != 0 {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			// The done line is the last one, in the output and in the result file,
			// also when retention ended with a warning.
			got := r.read(filepath.Join(r.work, "indexer-1.upload.result"))
			if !strings.HasSuffix(res.stdout, "\ncaravana-upload-done\n") || !strings.HasSuffix(got, "\ncaravana-upload-done\n") {
				t.Errorf("stdout = %q, result = %q; want the done line last in both", res.stdout, got)
			}
			out := ParseSQLiteOutput(res.stdout)
			if !out.Uploaded {
				t.Errorf("output = %+v, want Uploaded", out)
			}
			if !slices.Equal(out.Expired, tt.wantExpired) || out.Warning != tt.wantWarning {
				t.Errorf("expired = %v, warning = %q; want %v and %q", out.Expired, out.Warning, tt.wantExpired, tt.wantWarning)
			}
			var left []string
			for _, f := range r.bucketFiles() {
				if name, ok := strings.CutPrefix(f, "b/logs/indexer/"); ok {
					if ts, ok := strings.CutSuffix(name, ".opensearch.tar.gz"); ok && ts != "latest" {
						left = append(left, ts)
					}
				}
			}
			slices.Sort(left)
			slices.Sort(tt.wantLeft)
			if !slices.Equal(left, tt.wantLeft) {
				t.Errorf("backups left = %v, want %v", left, tt.wantLeft)
			}
			for _, o := range others {
				if !slices.Contains(r.bucketFiles(), o) {
					t.Errorf("retention deleted %s, which isn't an opensearch backup", o)
				}
			}
		})
	}
}

func TestOpenSearchDownloadScript(t *testing.T) {
	// A backup made by the upload script, to download.
	made := func(t *testing.T) (*osRun, string) {
		r := newOpenSearchRun(t)
		if res := r.upload(r.snapshotFolder("indexer-1"), "1791", "3", ""); res.code != 0 {
			t.Fatalf("upload: exit %d: %s", res.code, res.stderr)
		}
		return r, "b/logs/indexer/1791.opensearch.tar.gz"
	}

	t.Run("extracts the snapshot into a fresh folder", func(t *testing.T) {
		r, object := made(t)
		folder := filepath.Join(r.repoDir(), "caravana-indexer-2")
		r.write(filepath.Join(folder, "left-from-before"), "x")
		res := r.download(object, folder)
		if res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if got := r.read(filepath.Join(folder, "indices", "abc", "0", "__1")); got != "shard data" {
			t.Errorf("shard file = %q", got)
		}
		if exists(filepath.Join(folder, "left-from-before")) {
			t.Error("the folder wasn't emptied first")
		}
		if out := ParseSQLiteOutput(res.stdout); out.Files != 3 {
			t.Errorf("output = %+v, want 3 files", out)
		}
		if got := r.workFiles(); !slices.Equal(got, []string{"indexer-1.upload.result", "indexer-2.download.result"}) {
			t.Errorf("work dir = %v, want only the results", got)
		}
		if strings.Contains(res.stdout+res.stderr+r.callLog(), osKey) {
			t.Error("the secret key is in an output or an argument")
		}
	})

	t.Run("gives the folder and what is in it to the service's user", func(t *testing.T) {
		r, object := made(t)
		folder := filepath.Join(r.repoDir(), "caravana-indexer-2")
		if res := r.download(object, folder); res.code != 0 {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		if want := "chown -R " + osOwner + " " + folder; !strings.Contains(r.callLog(), want+"\n") {
			t.Errorf("chown -R was not asked for %q; log:\n%s", want, r.callLog())
		}
	})

	t.Run("a chown that fails removes the folder and fails the step", func(t *testing.T) {
		r, object := made(t)
		folder := filepath.Join(r.repoDir(), "caravana-indexer-2")
		res := r.download(object, folder, "FAKE_FAIL_CHOWN=Operation not permitted")
		if res.code == 0 || res.lastLine() != "download: could not give the snapshot folder to the service's user" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if exists(folder) {
			t.Error("the folder is still there")
		}
	})

	t.Run("an owner that isn't two numbers is refused before anything runs", func(t *testing.T) {
		r, object := made(t)
		folder := filepath.Join(r.repoDir(), "caravana-indexer-2")
		for _, owner := range []string{"", "root", "1000:", "1:2:3", "1000:$(id)"} {
			res := r.run(OpenSearchDownloadScript, osDest(), []string{"FAKE_SECRET=" + osKey}, object, folder, "600",
				filepath.Join(r.work, "indexer-2.download.result"), owner, "1")
			if res.code == 0 || !strings.HasPrefix(res.lastLine(), "download: ") || exists(folder) {
				t.Errorf("owner %q: exit %d, last line %q, folder made: %v", owner, res.code, res.lastLine(), exists(folder))
			}
		}
	})

	t.Run("a failed fetch removes the folder", func(t *testing.T) {
		r, object := made(t)
		folder := filepath.Join(r.repoDir(), "caravana-indexer-2")
		res := r.download(object, folder, "FAKE_FAIL_CMD=cat")
		if res.code == 0 || res.lastLine() != "download: Failed to cat: injected failure" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if exists(folder) {
			t.Error("the folder is still there")
		}
	})

	t.Run("an extract that fails removes the folder", func(t *testing.T) {
		r, object := made(t)
		folder := filepath.Join(r.repoDir(), "caravana-indexer-2")
		res := r.download(object, folder, "FAKE_FAIL_TAR_X=unexpected end of file")
		if res.code == 0 || res.lastLine() != "download: tar: unexpected end of file" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if exists(folder) {
			t.Error("the folder is still there")
		}
	})

	t.Run("a backup of another kind is refused", func(t *testing.T) {
		r := newOpenSearchRun(t)
		other := filepath.Join(r.dir, "other")
		r.write(filepath.Join(other, "not-a-snapshot"), "x")
		obj := filepath.Join(r.bucket, "b/logs/indexer/1800.opensearch.tar.gz")
		if err := os.MkdirAll(filepath.Dir(obj), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("tar", "-C", other, "-czf", obj, ".").CombinedOutput(); err != nil {
			t.Fatalf("tar: %v\n%s", err, out)
		}
		folder := filepath.Join(r.repoDir(), "caravana-indexer-2")
		res := r.download("b/logs/indexer/1800.opensearch.tar.gz", folder)
		if res.code == 0 || res.lastLine() != "download: the backup holds no OpenSearch snapshot" {
			t.Errorf("exit %d, last line %q", res.code, res.lastLine())
		}
		if exists(folder) {
			t.Error("the folder is still there")
		}
	})

	t.Run("a folder that isn't one of Caravana's is never emptied", func(t *testing.T) {
		r, object := made(t)
		mine := filepath.Join(r.repoDir(), "mine")
		r.write(filepath.Join(mine, "keep"), "x")
		res := r.download(object, mine)
		if res.code == 0 || !exists(filepath.Join(mine, "keep")) {
			t.Errorf("exit %d, kept = %v", res.code, exists(filepath.Join(mine, "keep")))
		}
	})
}

// The whole chain: the fake cluster snapshots into the folder, the upload script
// archives it, the download script extracts it somewhere else and the restore
// script is given the same folder name it would find.
func TestOpenSearchRoundTrip(t *testing.T) {
	r := newOpenSearchRun(t)
	prepared := r.prepare(r.repoDir())
	if prepared.code != 0 || ParseSQLiteOutput(prepared.stdout).Owner == "" {
		t.Fatalf("prepare: exit %d: %s%s", prepared.code, prepared.stdout, prepared.stderr)
	}
	if res := r.clean(r.repoDir(), r.work, "fresh", ParseSQLiteOutput(prepared.stdout).Owner); res.code != 0 {
		t.Fatalf("clean: exit %d: %s", res.code, res.stderr)
	}
	// The fake cluster makes the folder at the path it is told, which in a copy is the
	// service's view; here that is the sidecar's.
	res := r.run(OpenSearchSnapshotScript, StepInput(""), nil, r.repoDir(), "indexer-1", "1791", "9200", "600", filepath.Join(r.work, "indexer-1.snapshot.result"), "1")
	if res.code != 0 {
		t.Fatalf("snapshot: exit %d: %s", res.code, res.stderr)
	}
	if res := r.upload(filepath.Join(r.repoDir(), "caravana-indexer-1"), "1791", "3", ""); res.code != 0 {
		t.Fatalf("upload: exit %d: %s", res.code, res.stderr)
	}
	if res := r.clean(r.repoDir(), r.work, "keep", osOwner); res.code != 0 {
		t.Fatalf("clean: exit %d: %s", res.code, res.stderr)
	}
	folder := filepath.Join(r.repoDir(), "caravana-indexer-1")
	if res := r.run(OpenSearchDownloadScript, osDest(), []string{"FAKE_SECRET=" + osKey}, "b/logs/indexer/1791.opensearch.tar.gz", folder, "600",
		filepath.Join(r.work, "indexer-1.download.result"), osOwner, "1"); res.code != 0 {
		t.Fatalf("download: exit %d: %s", res.code, res.stderr)
	}
	if res := r.run(OpenSearchRestoreScript, StepInput(""), nil, r.repoDir(), "indexer-1", "9200", "600", filepath.Join(r.work, "indexer-1.restore.result"), "1"); res.code != 0 {
		t.Fatalf("restore: exit %d: %s", res.code, res.stderr)
	}
	if got := r.read(filepath.Join(folder, "indices", "abc", "0", "__1")); got != "shard\n" {
		t.Errorf("the extracted shard file = %q", got)
	}
	if res := r.clean(r.repoDir(), r.work, "keep", osOwner); res.code != 0 || exists(folder) {
		t.Errorf("the last clean left the folder (exit %d)", res.code)
	}
}

// TestOpenSearchResultFileMarkers: snapshot, restore, upload and download say in their result file that they
// started, and why they failed, so Caravana can follow a script whose output Nomad lost (package deploy,
// followStep). The failure line is the last line of stderr, which stays as it was; the start is never on stdout.
func TestOpenSearchResultFileMarkers(t *testing.T) {
	t.Run("snapshot and restore start, and finish with their own marker", func(t *testing.T) {
		r := newOpenSearchRun(t)
		for _, step := range []struct {
			name string
			run  func() execResult
		}{
			{"snapshot", func() execResult { return r.snapshot("") }},
			{"restore", func() execResult { return r.restore("") }},
		} {
			r.snapshotFolder("indexer-1")
			res := step.run()
			if res.code != 0 {
				t.Fatalf("%s: exit %d: %s", step.name, res.code, res.stderr)
			}
			file := ParseSQLiteOutput(r.read(filepath.Join(r.work, "indexer-1."+step.name+".result")))
			if file.StartedTry != 1 || !file.IndicesRead || file.Failed != "" {
				t.Errorf("%s: result file = %+v, want started and its indices", step.name, file)
			}
			if ParseSQLiteOutput(res.stdout).StartedTry != 0 {
				t.Errorf("%s: the start is on stdout: %q", step.name, res.stdout)
			}
		}
	})

	t.Run("a failed snapshot leaves its reason in the result file, and on stderr", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("PUT", "/_snapshot/caravana", "400", `{"error":{"reason":"bad setting"},"status":400}`)
		res := r.snapshot("")
		file := ParseSQLiteOutput(r.read(filepath.Join(r.work, "indexer-1.snapshot.result")))
		if res.code == 0 || res.lastLine() != "snapshot: bad setting" || file.StartedTry != 1 || file.Failed != "snapshot: bad setting" || file.IndicesRead {
			t.Errorf("exit %d, last line %q, result file %+v", res.code, res.lastLine(), file)
		}
	})

	t.Run("a failed restore leaves its reason in the result file", func(t *testing.T) {
		r := newOpenSearchRun(t)
		r.rule("PUT", "/_snapshot/caravana", "400", `{"error":{"reason":"bad setting"},"status":400}`)
		res := r.restore("")
		file := ParseSQLiteOutput(r.read(filepath.Join(r.work, "indexer-1.restore.result")))
		if res.code == 0 || file.StartedTry != 1 || file.Failed != res.lastLine() || !strings.HasPrefix(file.Failed, "restore: ") {
			t.Errorf("exit %d, last line %q, result file %+v", res.code, res.lastLine(), file)
		}
	})

	t.Run("a failed upload leaves its reason in the result file", func(t *testing.T) {
		r := newOpenSearchRun(t)
		folder := filepath.Join(r.repoDir(), "caravana-indexer-1")
		r.write(filepath.Join(folder, "stray"), "x")
		res := r.upload(folder, "1791", "3", "")
		file := ParseSQLiteOutput(r.read(filepath.Join(r.work, "indexer-1.upload.result")))
		want := "upload: the snapshot folder has no snapshot in it"
		if res.code == 0 || res.lastLine() != want || file.StartedTry != 1 || file.Failed != want || file.Object != "" {
			t.Errorf("exit %d, last line %q, result file %+v", res.code, res.lastLine(), file)
		}
	})

	t.Run("a failed download leaves its reason in the result file", func(t *testing.T) {
		r := newOpenSearchRun(t)
		res := r.download("b/logs/indexer/9999.opensearch.tar.gz", filepath.Join(r.repoDir(), "caravana-indexer-2"))
		file := ParseSQLiteOutput(r.read(filepath.Join(r.work, "indexer-2.download.result")))
		if res.code == 0 || file.StartedTry != 1 || file.Failed != res.lastLine() || !strings.HasPrefix(file.Failed, "download: ") {
			t.Errorf("exit %d, last line %q, result file %+v", res.code, res.lastLine(), file)
		}
	})
}

// TestOpenSearchScriptsNeedTheEndOfTheirInput: Nomad's exec can start a command without its standard input (lab,
// 2026-12-06), and an empty input is no error by itself, so the snapshot, restore, upload and download scripts
// require the end line after their input. Without it a script changes nothing, adds "caravana-no-input" to its
// result file, ends with the reason as its last line of stderr, and writes no failure line. With it, all goes on.
func TestOpenSearchScriptsNeedTheEndOfTheirInput(t *testing.T) {
	login := "OPENSEARCH_USER=admin\nOPENSEARCH_PASSWORD=" + sentinelPassword + "\n"
	steps := []struct {
		name string
		file string
		// run runs the step with input, which it sends as it is.
		run func(r *osRun, input string) execResult
	}{
		{"snapshot", "indexer-1.snapshot.result", func(r *osRun, input string) execResult {
			return r.run(OpenSearchSnapshotScript, input, nil, "/usr/share/opensearch/snapshots", "indexer-1", "1791", "9200", "600",
				filepath.Join(r.work, "indexer-1.snapshot.result"), "1")
		}},
		{"restore", "indexer-1.restore.result", func(r *osRun, input string) execResult {
			return r.run(OpenSearchRestoreScript, input, nil, "/usr/share/opensearch/snapshots", "indexer-1", "9200", "600",
				filepath.Join(r.work, "indexer-1.restore.result"), "1")
		}},
		{"upload", "indexer-1.upload.result", func(r *osRun, input string) execResult {
			return r.run(OpenSearchUploadScript, input, []string{"FAKE_SECRET=" + osKey}, r.snapshotFolder("indexer-1"), "b/logs/indexer", "1791", "3", "600", "",
				filepath.Join(r.work, "indexer-1.upload.result"), "1")
		}},
		{"download", "indexer-2.download.result", func(r *osRun, input string) execResult {
			return r.run(OpenSearchDownloadScript, input, []string{"FAKE_SECRET=" + osKey}, "b/logs/indexer/9999.opensearch.tar.gz",
				filepath.Join(r.repoDir(), "caravana-indexer-2"), "600", filepath.Join(r.work, "indexer-2.download.result"), osOwner, "1")
		}},
	}
	reason := StepNoInputReason
	for _, st := range steps {
		input := login
		if st.name == "upload" || st.name == "download" {
			input = osDestLines()
		}
		for name, without := range map[string]string{"empty input": "", "settings but no end line": input} {
			t.Run(st.name+": "+name, func(t *testing.T) {
				r := newOpenSearchRun(t)
				res := st.run(r, without)
				if res.code != 1 || res.lastLine() != st.name+": "+reason {
					t.Errorf("exit %d, last line %q, want exit 1 with %q", res.code, res.lastLine(), st.name+": "+reason)
				}
				file := ParseSQLiteOutput(r.read(filepath.Join(r.work, st.file)))
				if file.StartedTry != 1 || file.NoInputTry != 1 || file.Failed != "" {
					t.Errorf("result file = %+v, want try 1 started and without input, and no failure", file)
				}
				if len(r.calls()) != 0 {
					t.Errorf("calls were made: %v", r.calls())
				}
				if len(r.bucketFiles()) != 0 {
					t.Errorf("the bucket changed: %v", r.bucketFiles())
				}
				if st.name == "upload" && !exists(filepath.Join(r.snapshotFolder("indexer-1"), "index.latest")) {
					t.Error("the snapshot folder was removed by a run that never got its input")
				}
				if st.name == "download" && exists(filepath.Join(r.repoDir(), "caravana-indexer-2")) {
					t.Error("download made its folder without its input")
				}
				for _, text := range []string{res.stdout, res.stderr, r.callLog()} {
					if strings.Contains(text, osKey) || strings.Contains(text, "pw-sentinel-061") {
						t.Error("a secret is in an output or an argument")
					}
				}
			})
		}
		t.Run(st.name+": with the end line it goes on", func(t *testing.T) {
			r := newOpenSearchRun(t)
			res := st.run(r, StepInput(input))
			if res.lastLine() == st.name+": "+reason || ParseSQLiteOutput(r.read(filepath.Join(r.work, st.file))).NoInputTry != 0 {
				t.Errorf("exit %d, last line %q: it stopped for its input", res.code, res.lastLine())
			}
		})
	}

	t.Run("a step run again after a run without input ends as the second run does", func(t *testing.T) {
		r := newOpenSearchRun(t)
		result := filepath.Join(r.work, "indexer-1.snapshot.result")
		if res := r.run(OpenSearchSnapshotScript, "", nil, "/usr/share/opensearch/snapshots", "indexer-1", "1791", "9200", "600", result, "1"); res.code != 1 {
			t.Fatalf("first run: exit %d", res.code)
		}
		if res := r.run(OpenSearchSnapshotScript, StepInput(""), nil, "/usr/share/opensearch/snapshots", "indexer-1", "1791", "9200", "600", result, "2"); res.code != 0 {
			t.Fatalf("second run: exit %d: %s", res.code, res.stderr)
		}
		// The words of the first run stay in the file, tagged with its try: they are not the second's.
		if file := ParseSQLiteOutput(r.read(result)); file.StartedTry != 2 || file.NoInputTry != 1 || !file.IndicesRead {
			t.Errorf("result file = %+v, want try 2 started with its indices, and no input only for try 1", file)
		}
	})
}

// TestOpenSearchScriptsTagTheirMarksWithTheTry: snapshot, restore, upload and download take their try number as the
// last argument and tag "caravana-started" and "caravana-no-input" with it, so that Caravana never reads the marks of
// an earlier try as the current one's (package deploy, followStep). A try that is no number is refused before the
// script marks a start or touches anything.
func TestOpenSearchScriptsTagTheirMarksWithTheTry(t *testing.T) {
	steps := []struct {
		name  string
		file  string
		input string // a complete input
		// run runs the step with input and try.
		run func(r *osRun, input, try string) execResult
	}{
		{"snapshot", "indexer-1.snapshot.result", StepInput(""), func(r *osRun, input, try string) execResult {
			return r.run(OpenSearchSnapshotScript, input, nil, "/usr/share/opensearch/snapshots", "indexer-1", "1791", "9200", "600",
				filepath.Join(r.work, "indexer-1.snapshot.result"), try)
		}},
		{"restore", "indexer-1.restore.result", StepInput(""), func(r *osRun, input, try string) execResult {
			return r.run(OpenSearchRestoreScript, input, nil, "/usr/share/opensearch/snapshots", "indexer-1", "9200", "600",
				filepath.Join(r.work, "indexer-1.restore.result"), try)
		}},
		{"upload", "indexer-1.upload.result", osDest(), func(r *osRun, input, try string) execResult {
			return r.run(OpenSearchUploadScript, input, []string{"FAKE_SECRET=" + osKey}, r.snapshotFolder("indexer-1"), "b/logs/indexer", "1791", "3", "600", "",
				filepath.Join(r.work, "indexer-1.upload.result"), try)
		}},
		{"download", "indexer-2.download.result", osDest(), func(r *osRun, input, try string) execResult {
			return r.run(OpenSearchDownloadScript, input, []string{"FAKE_SECRET=" + osKey}, "b/logs/indexer/9999.opensearch.tar.gz",
				filepath.Join(r.repoDir(), "caravana-indexer-2"), "600", filepath.Join(r.work, "indexer-2.download.result"), osOwner, try)
		}},
	}
	for _, st := range steps {
		t.Run(st.name+": the marks carry the try", func(t *testing.T) {
			r := newOpenSearchRun(t)
			// Without its input the script marks its start and its missing input, both tagged with the try.
			st.run(r, "", "7")
			file := ParseSQLiteOutput(r.read(filepath.Join(r.work, st.file)))
			if file.StartedTry != 7 || file.NoInputTry != 7 || file.Failed != "" {
				t.Errorf("result file = %+v, want try 7 started and without input", file)
			}
		})
		for _, try := range []string{"", "x", "1x", "-1", "1 2", "$(id)", "1;touch PWNED"} {
			t.Run(st.name+": the try "+try+" is refused", func(t *testing.T) {
				r := newOpenSearchRun(t)
				res := st.run(r, st.input, try)
				want := st.name + ": the try number is not usable"
				if res.code == 0 || res.lastLine() != want {
					t.Errorf("exit %d, last line %q, want %q", res.code, res.lastLine(), want)
				}
				file := ParseSQLiteOutput(r.read(filepath.Join(r.work, st.file)))
				if file.StartedTry != 0 || file.NoInputTry != 0 || file.Failed != want {
					t.Errorf("result file = %+v, want only the failure %q", file, want)
				}
				if len(r.calls()) != 0 || len(r.bucketFiles()) != 0 {
					t.Errorf("the script went on: calls %v, bucket %v", r.calls(), r.bucketFiles())
				}
			})
		}
	}
}

// The scripts are built from the end line and the reason of this package, which package deploy sends and reads.
func TestOpenSearchInputEndsTheScripts(t *testing.T) {
	if got := StepInput("A=1\n"); got != "A=1\n"+StepInputEnd+"\n" {
		t.Errorf("OpenSearchInput = %q", got)
	}
	if got := StepInput(""); got != StepInputEnd+"\n" {
		t.Errorf("OpenSearchInput of nothing = %q", got)
	}
	for name, text := range map[string]string{
		"OpenSearchSnapshotScript": OpenSearchSnapshotScript,
		"OpenSearchRestoreScript":  OpenSearchRestoreScript,
		"OpenSearchUploadScript":   OpenSearchUploadScript,
		"OpenSearchDownloadScript": OpenSearchDownloadScript,
	} {
		for _, want := range []string{StepInputEnd + ") INPUT_END=1", "require_input", StepNoInputReason, "caravana-no-input"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s doesn't contain %q", name, want)
			}
		}
	}
}

// TestHasMarkerSeesEveryField keeps HasMarker in step with SQLiteOutput: an output with any one field set has a
// marker, so a field added later and left out of HasMarker fails here instead of turning an answer into "no
// answer from the container".
func TestHasMarkerSeesEveryField(t *testing.T) {
	if (SQLiteOutput{}).HasMarker() {
		t.Fatal("an empty output has a marker")
	}
	typ := reflect.TypeOf(SQLiteOutput{})
	for i := range typ.NumField() {
		var out SQLiteOutput
		f := reflect.ValueOf(&out).Elem().Field(i)
		switch f.Kind() {
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Int, reflect.Int64:
			f.SetInt(1)
		case reflect.String:
			f.SetString("x")
		case reflect.Slice:
			f.Set(reflect.MakeSlice(f.Type(), 1, 1))
		default:
			t.Fatalf("field %s has kind %s: teach this test (and HasMarker) about it", typ.Field(i).Name, f.Kind())
		}
		if !out.HasMarker() {
			t.Errorf("an output with only %s set has no marker", typ.Field(i).Name)
		}
	}
}
