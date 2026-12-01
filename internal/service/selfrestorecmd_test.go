package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/selfbackup"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/store/storetest"
)

// restoreTarget is a new server: an empty data folder and a Nomad that knows nothing.
type restoreTarget struct {
	dir   string
	nomad *deploytest.Nomad
}

func deployDestination(e *selfEnv) deploy.BackupDestination {
	return deploy.BackupDestination{Endpoint: e.s3.URL, Region: e.s3.Region, Bucket: e.s3.Bucket, Prefix: "caravana",
		AccessKeyID: e.s3.AccessKeyID, SecretAccessKey: e.s3.SecretAccessKey}
}

func newRestoreTarget(t *testing.T, e *selfEnv) restoreTarget {
	t.Helper()
	return restoreTarget{dir: filepath.Join(t.TempDir(), "data"), nomad: deploytest.New(t)}
}

func (e *selfEnv) hostRestore(t *testing.T, to restoreTarget, key selfbackup.RecoveryKey, object string) HostRestore {
	t.Helper()
	return HostRestore{DataDir: to.dir, Client: e.svc.selfBackup.client(deployDestination(e)), Prefix: "caravana", Key: key, Object: object,
		Variables: newDeployer(t, e.registry, to.nomad)}
}

// seedForBackup gives the database of the backup an app, a person-less store with unfinished deployments and the
// variables. The backup of the key's own run is the one a restore reads.
func (e *selfEnv) seedForBackup(t *testing.T) {
	t.Helper()
	e.variables()
	seedDomainApp(t, e.env, whoamiAs("web"), true)
	ctx := context.Background()
	for _, st := range []store.Status{store.StatusPending, store.StatusRunning} {
		id := "web-" + string(st)
		d := app.Deployment{ID: id, Trigger: app.TriggerManual, Digests: map[string]string{}}
		if _, err := e.store.CreateDeployment(ctx, "web", d, nil, nil, ""); err != nil {
			t.Fatal(err)
		}
		if st == store.StatusRunning {
			if _, err := e.store.UpdateDeployment(ctx, id, store.DeploymentUpdate{Status: store.StatusRunning, JobVersion: new(uint64(2))}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func openRestored(t *testing.T, dir string) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("open the restored store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestRestoreFromBackupBringsBackTheDatabaseAndTheVariables(t *testing.T) {
	e := newSelfEnv(t, true)
	e.seedForBackup(t)
	key := e.makeKey(t)
	run := e.backupNow(t)
	to := newRestoreTarget(t, e)

	res, err := RestoreFromBackup(context.Background(), e.hostRestore(t, to, key, ""))
	if err != nil {
		t.Fatalf("RestoreFromBackup: %v", err)
	}
	if res.Object != run.Object || res.Apps != 1 || res.People != 0 || res.Variables != 3 || res.FailedDeployments != 2 || len(res.ID) != 32 {
		t.Errorf("result = %+v (the backup run is %s)", res, run.Object)
	}
	if res.Meta.KeyFingerprint != key.Fingerprint() || res.Manifest.Variables != 3 || res.Manifest.Apps != 1 {
		t.Errorf("meta = %+v, manifest = %+v", res.Meta, res.Manifest)
	}

	// Nomad has the secret sets and the settings, and not what a backup leaves out.
	if got := to.nomad.Variable("nomad/jobs/web/web"); got["PASSWORD"] != selfVariableSentinel {
		t.Errorf("the secret set = %v", got)
	}
	if got := to.nomad.Variable("caravana/backup-destinations/main"); got["secretAccessKey"] != e.s3.SecretAccessKey {
		t.Errorf("the destination's key was not written back: %v", got)
	}
	for _, p := range []string{"caravana/cluster/ca", "nomad/jobs/web/web/web", "nomad/jobs/traefik/traefik"} {
		if to.nomad.Variable(p) != nil {
			t.Errorf("%s was written, a backup doesn't hold it", p)
		}
	}

	// The data folder has the database and nothing else of the restore.
	entries, _ := os.ReadDir(to.dir)
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	if strings.Join(names, ",") != "caravana.db" {
		t.Errorf("the data folder holds %v", names)
	}
	info, err := os.Stat(filepath.Join(to.dir, "caravana.db"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode().Perm())
	}
	if dirInfo, _ := os.Stat(to.dir); dirInfo.Sys().(*syscall.Stat_t).Uid != info.Sys().(*syscall.Stat_t).Uid {
		t.Error("the database isn't owned like the data folder")
	}

	st := openRestored(t, to.dir)
	ctx := context.Background()
	// The restore is recorded as pending, with where it came from.
	r, ok, err := st.LatestSelfRestore(ctx)
	if err != nil || !ok || r.ID != res.ID || r.Status != store.SelfRestorePending || r.Object != run.Object || !r.BackupCreatedAt.Equal(res.Meta.CreatedAt) || r.BackupCreatedAt.IsZero() {
		t.Fatalf("restore = %+v, %v, %v", r, ok, err)
	}
	// The backup run the copy was made during is gone: no false "backup failed" at the next start.
	runs, _ := st.ListSelfBackups(ctx, 50)
	for _, b := range runs {
		if b.Status == store.SelfBackupRunning {
			t.Errorf("a run is still running in the restored database: %+v", b)
		}
	}
	if open, running, _ := st.OpenSelfBackup(ctx); running {
		t.Errorf("an open run: %+v", open)
	}
	// The deployments that were unfinished are failed, so resume won't follow them; the healthy one stays.
	unfinished, _ := st.ListUnfinishedDeployments(ctx)
	if len(unfinished) != 0 {
		t.Errorf("unfinished deployments: %d", len(unfinished))
	}
	for _, id := range []string{"web-pending", "web-running"} {
		rec, err := st.GetDeployment(ctx, id)
		if err != nil || rec.Status != store.StatusFailed || rec.Error != restoreInterrupted {
			t.Errorf("%s = %+v, %v", id, rec, err)
		}
	}
	if rec, _ := st.LatestHealthyDeployment(ctx, "web"); rec.Deployment.ID != "web-d1" {
		t.Errorf("the healthy deployment = %s", rec.Deployment.ID)
	}
}

func TestRestoreFromBackupPicksTheNewestOrTheNamedObject(t *testing.T) {
	e := newSelfEnv(t, true)
	e.variables()
	key := e.makeKey(t)
	first := e.backupNow(t)
	second := e.backupNow(t)
	to := newRestoreTarget(t, e)
	if res, err := RestoreFromBackup(context.Background(), e.hostRestore(t, to, key, "")); err != nil || res.Object != second.Object {
		t.Fatalf("latest = %+v, %v (want %s)", res, err, second.Object)
	}
	named := newRestoreTarget(t, e)
	if res, err := RestoreFromBackup(context.Background(), e.hostRestore(t, named, key, first.Object)); err != nil || res.Object != first.Object {
		t.Fatalf("named = %+v, %v", res, err)
	}
	// A key that isn't a backup's, or is under another prefix, is refused before any download.
	before := e.s3.Requests()
	for _, bad := range []string{"caravana/_caravana/x/y.cvbackup", "other/_caravana/1/caravana-1.cvbackup", "caravana/anything"} {
		if _, err := RestoreFromBackup(context.Background(), e.hostRestore(t, newRestoreTarget(t, e), key, bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if e.s3.Requests() != before {
		t.Error("a refused object name still reached the bucket")
	}
}

func TestListSelfBackupObjectsReadsHeadersNewestFirst(t *testing.T) {
	e := newSelfEnv(t, true)
	e.variables()
	key := e.makeKey(t)
	first := e.backupNow(t)
	second := e.backupNow(t)
	e.s3.Put("caravana/_caravana/9/caravana-9.cvbackup", []byte("not a backup at all"))
	e.s3.Put("caravana/_caravana/notes.txt", []byte("x"))
	e.s3.Put("caravana/web/1.dump", []byte("an app's"))

	list, err := ListSelfBackupObjects(context.Background(), e.svc.selfBackup.client(deployDestination(e)), "caravana")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range list {
		got = append(got, l.Object)
	}
	// The unreadable one is listed, flagged, with the oldest time in its name (9).
	// (the key's own backup comes after them in the list: the fake clock gives each its own second)
	want := append([]string{second.Object, first.Object}, got[2:]...)
	if len(got) != 4 || got[3] != "caravana/_caravana/9/caravana-9.cvbackup" {
		t.Fatalf("objects = %v", got)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("objects = %v, want %v", got, want)
	}
	if list[0].Unreadable || list[0].Meta.KeyFingerprint != key.Fingerprint() || list[0].Meta.Schema == 0 || list[0].Size == 0 {
		t.Errorf("first = %+v", list[0])
	}
	if !list[len(list)-1].Unreadable {
		t.Errorf("the object that isn't a backup isn't flagged: %+v", list[len(list)-1])
	}
}

// A file that is cut short, changed or made for another key writes nothing: no variable in Nomad, no
// database, no leftover in the data folder.
func TestRestoreFromBackupThatIsDamagedWritesNothing(t *testing.T) {
	e := newSelfEnv(t, true)
	e.seedForBackup(t)
	key := e.makeKey(t)
	run := e.backupNow(t)
	good, ok := e.s3.Object(run.Object)
	if !ok {
		t.Fatal("no backup object")
	}
	other, err := selfbackup.NewKey(bytes.NewReader(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	flip := func(at int) []byte {
		b := bytes.Clone(good)
		b[at] ^= 0x01
		return b
	}
	for name, c := range map[string]struct {
		data []byte
		key  selfbackup.RecoveryKey
		want string
	}{
		"last byte changed":      {flip(len(good) - 1), key, "damaged"},
		"a byte in the middle":   {flip(len(good) / 2), key, "damaged"},
		"cut a few bytes short":  {good[:len(good)-5], key, "damaged"},
		"cut in half":            {good[:len(good)/2], key, "damaged"},
		"the header's key moved": {bytes.Replace(good, []byte(key.Fingerprint()), []byte(strings.Repeat("0", 16)), 1), key, ""},
		"not a backup":           {[]byte("hello"), key, "isn't a Caravana backup"},
		"another key":            {good, other, "fingerprint"},
	} {
		t.Run(name, func(t *testing.T) {
			e.s3.Put(run.Object, c.data)
			to := newRestoreTarget(t, e)
			_, err := RestoreFromBackup(context.Background(), e.hostRestore(t, to, c.key, run.Object))
			if err == nil {
				t.Fatal("the restore went through")
			}
			if c.want != "" && !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %v, want it to say %q", err, c.want)
			}
			if paths := to.nomad.VariablePaths(); len(paths) != 0 {
				t.Errorf("Nomad got %v", paths)
			}
			entries, _ := os.ReadDir(to.dir)
			if len(entries) != 0 {
				var names []string
				for _, en := range entries {
					names = append(names, en.Name())
				}
				t.Errorf("the data folder holds %v", names)
			}
			var mismatch *selfbackup.KeyMismatchError
			if name == "another key" && !errors.As(err, &mismatch) {
				t.Errorf("the mismatch isn't a KeyMismatchError: %v", err)
			}
		})
	}
	e.s3.Put(run.Object, good)
}

func TestRestoreFromBackupRefusesADataFolderThatIsInUseOrHasData(t *testing.T) {
	e := newSelfEnv(t, true)
	e.seedForBackup(t)
	key := e.makeKey(t)
	e.backupNow(t)
	ctx := context.Background()

	// A running Caravana holds the folder's lock.
	live := newRestoreTarget(t, e)
	running, err := store.Open(ctx, live.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreFromBackup(ctx, e.hostRestore(t, live, key, "")); !errors.Is(err, ErrRestoreTargetInUse) {
		t.Errorf("a folder in use: %v", err)
	}
	running.Close()
	// Once it has stopped, an empty store is overwritten: nothing there to lose.
	if _, err := RestoreFromBackup(ctx, e.hostRestore(t, live, key, "")); err != nil {
		t.Errorf("over an empty store: %v", err)
	}

	// A store with an app is refused, with its counts, until --replace.
	full := newRestoreTarget(t, e)
	st, err := store.Open(ctx, full.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertApp(ctx, whoamiAs("keepme"), nil); err != nil {
		t.Fatal(err)
	}
	st.Close()
	before, _ := os.ReadFile(filepath.Join(full.dir, "caravana.db"))
	_, err = RestoreFromBackup(ctx, e.hostRestore(t, full, key, ""))
	if !errors.Is(err, ErrRestoreTargetNotEmpty) || !strings.Contains(err.Error(), "1 apps") || !strings.Contains(err.Error(), "--replace") {
		t.Fatalf("a folder with data: %v", err)
	}
	if paths := full.nomad.VariablePaths(); len(paths) != 0 {
		t.Errorf("a refused restore wrote %v to Nomad", paths)
	}
	if after, _ := os.ReadFile(filepath.Join(full.dir, "caravana.db")); !bytes.Equal(before, after) {
		t.Error("the refused restore changed the database")
	}
	// The inspection changed nothing: no migration, no lock file made where there was none.
	hr := e.hostRestore(t, full, key, "")
	hr.Replace = true
	res, err := RestoreFromBackup(ctx, hr)
	if err != nil {
		t.Fatalf("--replace: %v", err)
	}
	if res.MovedAside == "" || !strings.Contains(res.MovedAside, ".replaced-") {
		t.Fatalf("moved aside = %q", res.MovedAside)
	}
	if kept, err := os.ReadFile(res.MovedAside); err != nil || !bytes.Equal(kept, before) {
		t.Errorf("the old database wasn't kept intact: %v", err)
	}
	restored := openRestored(t, full.dir)
	if _, err := restored.GetApp(ctx, "keepme"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the old app is still there: %v", err)
	}
	if _, err := restored.GetApp(ctx, "web"); err != nil {
		t.Errorf("the restored app isn't there: %v", err)
	}
}

func TestRestoreFromBackupWithNoBackupsOrANewerStore(t *testing.T) {
	e := newSelfEnv(t, true)
	key := e.makeKey(t)
	for _, k := range e.s3.Keys() {
		e.s3.Remove(k)
	}
	to := newRestoreTarget(t, e)
	if _, err := RestoreFromBackup(context.Background(), e.hostRestore(t, to, key, "")); !errors.Is(err, ErrNoSelfBackups) {
		t.Errorf("an empty bucket: %v", err)
	}

	// A backup of a database a newer Caravana migrated is refused with a sentence, and writes nothing.
	dir := storetest.Dir(t)
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "caravana.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (9999, 'future', '2030-01-01T00:00:00Z')`); err != nil {
		db.Close()
		t.Skipf("can't make a newer database: %v", err)
	}
	db.Close()
	raw, _ := os.ReadFile(filepath.Join(dir, "caravana.db"))
	vars, _ := json.Marshal([]selfbackup.Variable{})
	var buf bytes.Buffer
	meta := selfbackup.Meta{CreatedAt: time.Now(), Version: "9.9.9", Schema: 9999, KeyFingerprint: key.Fingerprint()}
	if err := selfbackup.Write(&buf, bytes.NewReader(bytes.Repeat([]byte{3}, 32)), key.Public(), meta, []selfbackup.File{
		{Name: selfbackup.DatabaseFile, Size: int64(len(raw)), Body: bytes.NewReader(raw)},
		{Name: selfbackup.VariablesFile, Size: int64(len(vars)), Body: bytes.NewReader(vars)},
	}); err != nil {
		t.Fatal(err)
	}
	obj := selfbackup.ObjectKey("caravana", time.Now().Unix())
	e.s3.Put(obj, buf.Bytes())
	to = newRestoreTarget(t, e)
	_, err = RestoreFromBackup(context.Background(), e.hostRestore(t, to, key, obj))
	if !errors.Is(err, ErrRestoreStoreTooNew) || !strings.Contains(err.Error(), "install that version") {
		t.Fatalf("a newer store: %v", err)
	}
	if entries, _ := os.ReadDir(to.dir); len(entries) != 0 {
		t.Errorf("the data folder holds %d entries", len(entries))
	}
}

// A backup that names a variable a backup never keeps, or has none, is not restored.
func TestRestoreFromBackupRefusesVariablesItNeverWrites(t *testing.T) {
	e := newSelfEnv(t, true)
	key := e.makeKey(t)
	dir := storetest.Dir(t)
	raw, _ := os.ReadFile(filepath.Join(dir, "caravana.db"))
	for name, vars := range map[string][]selfbackup.Variable{
		"the cluster's CA":         {{Path: "caravana/cluster/ca", Items: map[string]string{"key": "x"}}},
		"traefik's":                {{Path: "nomad/jobs/traefik/traefik", Items: map[string]string{"a": "b"}}},
		"a variable with no items": {{Path: "caravana/acme"}},
	} {
		t.Run(name, func(t *testing.T) {
			body, _ := json.Marshal(vars)
			var buf bytes.Buffer
			meta := selfbackup.Meta{CreatedAt: time.Now(), Schema: 49, KeyFingerprint: key.Fingerprint()}
			if err := selfbackup.Write(&buf, bytes.NewReader(bytes.Repeat([]byte{4}, 32)), key.Public(), meta, []selfbackup.File{
				{Name: selfbackup.DatabaseFile, Size: int64(len(raw)), Body: bytes.NewReader(raw)},
				{Name: selfbackup.VariablesFile, Size: int64(len(body)), Body: bytes.NewReader(body)},
			}); err != nil {
				t.Fatal(err)
			}
			obj := selfbackup.ObjectKey("caravana", time.Now().Unix()+int64(len(name)))
			e.s3.Put(obj, buf.Bytes())
			to := newRestoreTarget(t, e)
			if _, err := RestoreFromBackup(context.Background(), e.hostRestore(t, to, key, obj)); err == nil {
				t.Fatal("went through")
			}
			if len(to.nomad.VariablePaths()) != 0 {
				t.Errorf("Nomad got %v", to.nomad.VariablePaths())
			}
			if entries, _ := os.ReadDir(to.dir); len(entries) != 0 {
				t.Errorf("the data folder holds %d entries", len(entries))
			}
		})
	}
}

// Nothing secret is in an error or the result: not the recovery key, a variable's item, the destination's key.
func TestRestoreFromBackupSentinels(t *testing.T) {
	e := newSelfEnv(t, true)
	e.seedForBackup(t)
	res, err := e.svc.CreateRecoveryKey(e.own, false)
	if err != nil {
		t.Fatal(err)
	}
	e.waitIdle(t)
	key, _ := selfbackup.ParseKey(res.Key)
	run := e.backupNow(t)
	secrets := []string{res.Key, strings.TrimPrefix(res.Key, "cvrk_"), selfVariableSentinel, e.s3.SecretAccessKey}
	var seen []string
	good, _ := e.s3.Object(run.Object)

	to := newRestoreTarget(t, e)
	ok, err := RestoreFromBackup(context.Background(), e.hostRestore(t, to, key, ""))
	if err != nil {
		t.Fatal(err)
	}
	seen = append(seen, fmt.Sprintf("%+v", ok))
	e.s3.Put(run.Object, good[:len(good)-3])
	_, err = RestoreFromBackup(context.Background(), e.hostRestore(t, newRestoreTarget(t, e), key, ""))
	seen = append(seen, err.Error())
	e.s3.Put(run.Object, good)
	e.s3.Fail("GET", 500)
	_, err = RestoreFromBackup(context.Background(), e.hostRestore(t, newRestoreTarget(t, e), key, ""))
	if err == nil {
		t.Fatal("a failing GET went through")
	}
	seen = append(seen, err.Error())
	e.s3.Fail("GET", 0)
	_, err = RestoreFromBackup(context.Background(), e.hostRestore(t, to, key, ""))
	seen = append(seen, err.Error())
	for _, hay := range seen {
		for _, s := range secrets {
			if strings.Contains(hay, s) {
				t.Errorf("%q holds a secret", hay)
			}
		}
	}
	// The restored database holds none of them either (the variables live in Nomad only).
	raw, _ := os.ReadFile(filepath.Join(to.dir, "caravana.db"))
	for _, s := range secrets {
		if bytes.Contains(raw, []byte(s)) {
			t.Errorf("the restored database holds %q", s)
		}
	}
}
