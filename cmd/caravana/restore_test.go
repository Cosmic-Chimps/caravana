package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/s3/s3test"
	"github.com/cosmic-chimps/caravana/internal/selfbackup"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/store/storetest"
)

const (
	restoreVariableSentinel = "s3cret-sentinel-063-cli-variable"
	restoreBucketPrefix     = "caravana"
)

// restoreRig is a bucket holding one backup of Caravana's, a Nomad that knows nothing and the key.
type restoreRig struct {
	s3     *s3test.Server
	nomad  *deploytest.Nomad
	key    selfbackup.RecoveryKey
	object string
	dir    string // the data folder
}

func newRestoreRig(t *testing.T) *restoreRig {
	t.Helper()
	srv := s3test.New()
	srv.SecretAccessKey = "s3cret-sentinel-063-cli-destination-key"
	t.Cleanup(srv.Close)
	key, err := selfbackup.NewKey(bytes.NewReader(bytes.Repeat([]byte{9}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	// A database with an app in it, made like Caravana makes its own.
	src := storetest.Dir(t)
	st, err := store.Open(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "copy.db")
	if err := st.CopyTo(context.Background(), copyPath); err != nil {
		t.Fatal(err)
	}
	st.Close()
	raw, err := os.ReadFile(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	vars := `[{"path":"caravana/acme","items":{"email":"a@b.c","eab_hmac":"` + restoreVariableSentinel + `"}},{"path":"nomad/jobs/web/web","items":{"PW":"` + restoreVariableSentinel + `"}}]`
	manifest := `{"apps":0,"people":0,"variables":2}`
	made := time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	if err := selfbackup.Write(&buf, bytes.NewReader(bytes.Repeat([]byte{5}, 32)), key.Public(),
		selfbackup.Meta{CreatedAt: made, Version: "0.24.0", Schema: 49, KeyFingerprint: key.Fingerprint()}, []selfbackup.File{
			{Name: selfbackup.DatabaseFile, Size: int64(len(raw)), Body: bytes.NewReader(raw)},
			{Name: selfbackup.VariablesFile, Size: int64(len(vars)), Body: strings.NewReader(vars)},
			{Name: selfbackup.ManifestFile, Size: int64(len(manifest)), Body: strings.NewReader(manifest)},
		}); err != nil {
		t.Fatal(err)
	}
	object := selfbackup.ObjectKey(restoreBucketPrefix, made.Unix())
	srv.Put(object, buf.Bytes())
	return &restoreRig{s3: srv, nomad: deploytest.New(t), key: key, object: object, dir: filepath.Join(t.TempDir(), "data")}
}

// run is `caravana admin restore` with the secrets in the environment, as the installer gives them.
func (r *restoreRig) run(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	probeListen = func(string) bool { return false }
	getenv := func(k string) string {
		switch k {
		case "CARAVANA_RESTORE_SECRET_KEY":
			return r.s3.SecretAccessKey
		case "CARAVANA_RECOVERY_KEY":
			return r.key.String()
		case "NOMAD_ADDR":
			return r.nomad.Addr()
		case "NOMAD_TOKEN":
			return "token"
		}
		return env[k]
	}
	readSecretFromTTY = func(string) (string, error) { return "", errors.New("no terminal in the test") }
	args = append([]string{"restore", "--endpoint", r.s3.URL, "--region", r.s3.Region, "--bucket", r.s3.Bucket, "--prefix", restoreBucketPrefix,
		"--access-key-id", r.s3.AccessKeyID, "--data-dir", r.dir}, args...)
	var out, errOut bytes.Buffer
	code = runAdmin(context.Background(), args, getenv, strings.NewReader(""), &out, &errOut)
	return code, out.String(), errOut.String()
}

func (r *restoreRig) noSecrets(t *testing.T, what, text string) {
	t.Helper()
	for _, s := range []string{r.key.String(), strings.TrimPrefix(r.key.String(), "cvrk_"), restoreVariableSentinel, r.s3.SecretAccessKey} {
		if strings.Contains(text, s) {
			t.Errorf("%s holds a secret: %q", what, text)
		}
	}
}

func TestAdminRestoreList(t *testing.T) {
	r := newRestoreRig(t)
	code, out, errOut := r.run(t, nil, "--list")
	if code != exitOK || errOut != "" {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"MADE (UTC)", "2026-11-30 03:00:00", "0.24.0", "49", r.key.Fingerprint(), r.object} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}
	r.noSecrets(t, "the list", out+errOut)
	// Listing needs no recovery key, no Nomad and writes nothing.
	if entries, _ := os.ReadDir(r.dir); len(entries) != 0 {
		t.Errorf("--list wrote to the data folder: %v", entries)
	}
	if len(r.nomad.VariablePaths()) != 0 {
		t.Error("--list wrote to Nomad")
	}
	// An empty prefix finds nothing, and says to check it.
	r.s3.Remove(r.object)
	code, _, errOut = r.run(t, nil, "--list")
	if code != exitState || !strings.Contains(errOut, "--prefix") {
		t.Errorf("an empty bucket: code %d, %q", code, errOut)
	}
}

func TestAdminRestoreLatest(t *testing.T) {
	r := newRestoreRig(t)
	code, out, errOut := r.run(t, nil, "--latest")
	if code != exitOK {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, want := range []string{"Restored " + r.object, "Caravana 0.24.0", "2 variables written", "Start Caravana"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	r.noSecrets(t, "stdout", out)
	r.noSecrets(t, "stderr", errOut)
	if got := r.nomad.Variable("nomad/jobs/web/web"); got["PW"] != restoreVariableSentinel {
		t.Errorf("variable = %v", got)
	}
	st, err := store.Open(context.Background(), r.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if rest, ok, err := st.LatestSelfRestore(context.Background()); err != nil || !ok || rest.Status != store.SelfRestorePending || rest.Object != r.object || rest.BackupVersion != "0.24.0" {
		t.Errorf("restore = %+v, %v, %v", rest, ok, err)
	}
}

func TestAdminRestoreByObjectAndReplace(t *testing.T) {
	r := newRestoreRig(t)
	if code, out, errOut := r.run(t, nil, "--object", r.object); code != exitOK {
		t.Fatalf("--object: %d %q %q", code, out, errOut)
	}
	// The folder now holds a database; a second restore is refused, and --replace keeps the old one beside it.
	st, _ := store.Open(context.Background(), r.dir)
	if _, err := st.InsertApp(context.Background(), app.App{ID: "kept", Name: "kept", Source: app.Source{Kind: app.SourceImage}}, nil); err != nil {
		t.Fatal(err)
	}
	st.Close()
	code, _, errOut := r.run(t, nil, "--latest")
	if code != exitState || !strings.Contains(errOut, "--replace") {
		t.Fatalf("without --replace: %d %q", code, errOut)
	}
	code, out, errOut := r.run(t, nil, "--latest", "--replace")
	if code != exitOK || !strings.Contains(out, "caravana.db.replaced-") {
		t.Fatalf("--replace: %d %q %q", code, out, errOut)
	}
	if m, _ := filepath.Glob(filepath.Join(r.dir, "caravana.db.replaced-*")); len(m) != 1 {
		t.Errorf("the old database isn't kept: %v", m)
	}
}

func TestAdminRestoreRefusals(t *testing.T) {
	r := newRestoreRig(t)
	for name, c := range map[string]struct {
		args []string
		want int
		say  string
	}{
		"no action":         {nil, exitUsage, "exactly one of"},
		"two actions":       {[]string{"--list", "--latest"}, exitUsage, "exactly one of"},
		"replace with list": {[]string{"--list", "--replace"}, exitUsage, "--replace"},
		"a stray argument":  {[]string{"--latest", "now"}, exitUsage, "unexpected argument"},
		"not a backup key":  {[]string{"--object", "caravana/_caravana/x"}, exitFailed, "not a backup"},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, errOut := r.run(t, nil, c.args...)
			if code != c.want || !strings.Contains(errOut, c.say) {
				t.Errorf("code %d (want %d), stderr %q (want %q)", code, c.want, errOut, c.say)
			}
		})
	}
	// A missing required flag.
	var out, errOut bytes.Buffer
	if code := runAdmin(context.Background(), []string{"restore", "--list"}, noEnv, strings.NewReader(""), &out, &errOut); code != exitUsage || !strings.Contains(errOut.String(), "--endpoint is required") {
		t.Errorf("no destination: %d %q", code, errOut.String())
	}
	// A mistyped recovery key is refused as mistyped, naming nothing of it.
	typo := strings.Replace(r.key.String(), "cvrk_", "cvrk_a", 1)
	code, out2, errOut2 := runWithKey(r, typo)
	if code != exitUsage || strings.Contains(out2+errOut2, typo) {
		t.Errorf("a typo: %d %q %q", code, out2, errOut2)
	}
	// Caravana answering on its address stops the restore before anything else.
	code, _, errOut3 := runListening(r)
	if code != exitState || !strings.Contains(errOut3, "stop Caravana first") {
		t.Errorf("a running Caravana: %d %q", code, errOut3)
	}
	if entries, _ := os.ReadDir(r.dir); len(entries) != 0 {
		t.Errorf("a refusal wrote to the data folder: %v", entries)
	}
}

func runWithKey(r *restoreRig, key string) (int, string, string) {
	probeListen = func(string) bool { return false }
	getenv := func(k string) string {
		switch k {
		case "CARAVANA_RESTORE_SECRET_KEY":
			return r.s3.SecretAccessKey
		case "CARAVANA_RECOVERY_KEY":
			return key
		}
		return ""
	}
	var out, errOut bytes.Buffer
	code := runAdmin(context.Background(), []string{"restore", "--latest", "--endpoint", r.s3.URL, "--bucket", r.s3.Bucket, "--access-key-id", r.s3.AccessKeyID, "--data-dir", r.dir},
		getenv, strings.NewReader(""), &out, &errOut)
	return code, out.String(), errOut.String()
}

func runListening(r *restoreRig) (int, string, string) {
	r2 := *r
	var asked string
	probeListen = func(addr string) bool { asked = addr; return true }
	getenv := func(k string) string {
		switch k {
		case "CARAVANA_RESTORE_SECRET_KEY":
			return r2.s3.SecretAccessKey
		case "CARAVANA_RECOVERY_KEY":
			return r2.key.String()
		case "NOMAD_ADDR":
			return r2.nomad.Addr()
		case "NOMAD_TOKEN":
			return "t"
		case "CARAVANA_LISTEN":
			return "127.0.0.1:7999"
		}
		return ""
	}
	var out, errOut bytes.Buffer
	code := runAdmin(context.Background(), []string{"restore", "--latest", "--endpoint", r2.s3.URL, "--bucket", r2.s3.Bucket, "--access-key-id", r2.s3.AccessKeyID, "--data-dir", r2.dir},
		getenv, strings.NewReader(""), &out, &errOut)
	if asked != "127.0.0.1:7999" {
		errOut.WriteString("probed " + asked)
	}
	return code, out.String(), errOut.String()
}

func TestAdminRestoreAsksOnTheTerminalForWhatIsNotSet(t *testing.T) {
	r := newRestoreRig(t)
	probeListen = func(string) bool { return false }
	var asked []string
	readSecretFromTTY = func(prompt string) (string, error) {
		asked = append(asked, prompt)
		if strings.Contains(prompt, "Recovery key") {
			return r.key.String(), nil
		}
		return r.s3.SecretAccessKey, nil
	}
	getenv := func(k string) string {
		switch k {
		case "NOMAD_ADDR":
			return r.nomad.Addr()
		case "NOMAD_TOKEN":
			return "t"
		}
		return ""
	}
	var out, errOut bytes.Buffer
	code := runAdmin(context.Background(), []string{"restore", "--latest", "--endpoint", r.s3.URL, "--bucket", r.s3.Bucket, "--access-key-id", r.s3.AccessKeyID,
		"--prefix", restoreBucketPrefix, "--data-dir", r.dir}, getenv, strings.NewReader(""), &out, &errOut)
	if code != exitOK || len(asked) != 2 {
		t.Fatalf("code %d, asked %v, stderr %q", code, asked, errOut.String())
	}
	r.noSecrets(t, "stdout", out.String())
	r.noSecrets(t, "stderr", errOut.String())
}

// A damaged file writes nothing and says so without a byte of it.
func TestAdminRestoreOfADamagedBackupWritesNothing(t *testing.T) {
	r := newRestoreRig(t)
	data, _ := r.s3.Object(r.object)
	r.s3.Put(r.object, data[:len(data)-7])
	code, out, errOut := r.run(t, nil, "--latest")
	if code != exitFailed || !strings.Contains(errOut, "damaged or cut short") {
		t.Fatalf("code %d, %q, %q", code, out, errOut)
	}
	r.noSecrets(t, "stderr", errOut)
	if entries, _ := os.ReadDir(r.dir); len(entries) != 0 {
		t.Errorf("the data folder holds %v", entries)
	}
	if len(r.nomad.VariablePaths()) != 0 {
		t.Errorf("Nomad got %v", r.nomad.VariablePaths())
	}
}
