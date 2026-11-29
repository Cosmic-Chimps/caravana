package nomadjob

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// siteCaddyfile is a copy of what site.Caddyfile(false) writes, for the golden. internal/site's test finds the
// golden's copy in step with it (nomadjob can't import site: site imports nomadjob).
const siteCaddyfile = "{\n\tadmin off\n\tauto_https off\n\tpersist_config off\n}\n\n" +
	":80 {\n\troot * /alloc/data/site\n\tencode zstd gzip\n" +
	"\thandle /.well-known/caravana-health {\n\t\trespond 200\n\t}\n" +
	"\thandle {\n\t\tfile_server\n\t}\n" +
	"\thandle_errors 404 {\n\t\trewrite * /404.html\n\t\tfile_server\n\t}\n}\n"

// siteSinglePageCaddyfile is site.Caddyfile(true).
const siteSinglePageCaddyfile = "{\n\tadmin off\n\tauto_https off\n\tpersist_config off\n}\n\n" +
	":80 {\n\troot * /alloc/data/site\n\tencode zstd gzip\n" +
	"\thandle /.well-known/caravana-health {\n\t\trespond 200\n\t}\n" +
	"\thandle {\n\t\ttry_files {path} {path}/ /index.html\n\t\tfile_server\n\t}\n" +
	"\thandle_errors 404 {\n\t\trewrite * /404.html\n\t\tfile_server\n\t}\n}\n"

// siteCases are a static site (feature 064), as site.NewApp makes it, and the same as a single-page app. Both
// check the path Caddy answers itself.
func siteCases() []goldenCase {
	siteApp := func(caddyfile string, singlePage bool, health string) app.App {
		return app.App{
			ID:     "landing",
			Source: app.Source{Kind: app.SourceSite},
			Services: []app.Service{{
				Name:      "web",
				Image:     DefaultStaticImage,
				Ports:     []app.Port{{Name: "http", ContainerPort: 80}},
				Domains:   []app.Domain{{Host: "landing.example.com", Port: "http"}},
				Resources: app.Resources{CPUMHz: 100, MemoryMB: 64, MemoryMaxMB: 256},
				Health:    &app.HealthCheck{Path: health},
				Files:     []app.File{{Path: "/etc/caddy/Caddyfile", Content: caddyfile}},
				Site: &app.Site{
					Archive:     strings.Repeat("ab", 32),
					Size:        176000,
					Files:       12,
					Destination: "main",
					SinglePage:  singlePage,
				},
			}},
		}
	}
	dep := app.Deployment{ID: "d1", Trigger: app.TriggerManual, Digests: map[string]string{
		"web": "caddy@sha256:" + strings.Repeat("c", 64),
	}}
	return []goldenCase{
		{name: "site", app: siteApp(siteCaddyfile, false, "/.well-known/caravana-health"), deployment: dep, settings: labSettings()},
		{name: "site-singlepage", app: siteApp(siteSinglePageCaddyfile, true, "/.well-known/caravana-health"), deployment: dep, settings: labSettings()},
	}
}

func TestSiteTask(t *testing.T) {
	tc := siteCases()[0]
	res, err := Translate(tc.app, tc.deployment, tc.settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	g := res.Job.TaskGroups[0]
	var site, web bool
	for _, task := range g.Tasks {
		switch task.Name {
		case SiteTaskName:
			site = true
			if task.Lifecycle == nil || task.Lifecycle.Hook != "prestart" || task.Lifecycle.Sidecar {
				t.Errorf("lifecycle = %+v, want a prestart task that is not a sidecar", task.Lifecycle)
			}
			if got := task.Config["image"]; got != DefaultBackupImage {
				t.Errorf("image = %v, want the backup image %s", got, DefaultBackupImage)
			}
			if task.Env[siteArchiveEnv] != strings.Repeat("ab", 32) {
				t.Errorf("env = %v, want the archive's SHA-256", task.Env)
			}
			if len(task.Templates) != 1 || *task.Templates[0].DestPath != "secrets/site.env" || *task.Templates[0].ChangeMode != "noop" {
				t.Errorf("templates = %+v, want one noop template at secrets/site.env", task.Templates)
			}
			if !strings.Contains(*task.Templates[0].EmbeddedTmpl, `nomadVar "nomad/jobs/landing/web/caravana-site"`) {
				t.Errorf("template reads %q, want the task's own variable", *task.Templates[0].EmbeddedTmpl)
			}
		case "web":
			web = true
			// The Caddyfile is a template of this task; nothing of the site's variable is.
			for _, tmpl := range task.Templates {
				if strings.Contains(*tmpl.EmbeddedTmpl, "caravana-site") || strings.Contains(*tmpl.DestPath, "site.env") {
					t.Errorf("the Caddy task renders %s: the destination's key must not reach it", *tmpl.DestPath)
				}
			}
			if task.Env != nil {
				t.Errorf("the Caddy task has env %v", task.Env)
			}
		}
	}
	if !site || !web {
		t.Errorf("tasks have site=%v web=%v, want both", site, web)
	}
	if tasks := g.Tasks; tasks[0].Name != "web" {
		t.Errorf("the service's own task is %q, want it first", tasks[0].Name)
	}
}

func TestOnlyASiteGetsTheSiteTask(t *testing.T) {
	for _, tc := range goldenCases() {
		res, err := Translate(tc.app, tc.deployment, tc.settings, tc.private)
		if err != nil {
			t.Fatalf("%s: Translate: %v", tc.name, err)
		}
		var has bool
		for _, g := range res.Job.TaskGroups {
			for _, task := range g.Tasks {
				has = has || task.Name == SiteTaskName
			}
		}
		if want := tc.app.Source.Kind == app.SourceSite; has != want {
			t.Errorf("%s: has the %s task = %v, want %v", tc.name, SiteTaskName, has, want)
		}
	}
}

func TestSiteVariablePath(t *testing.T) {
	if got, want := SiteVariablePath("landing", "web"), "nomad/jobs/landing/web/caravana-site"; got != want {
		t.Errorf("SiteVariablePath = %q, want %q", got, want)
	}
}

func TestStaticImageSetting(t *testing.T) {
	s := labSettings()
	if got := s.HelperImages(); !slices.Contains(got, DefaultStaticImage) {
		t.Errorf("HelperImages = %v, want the Caddy image among them", got)
	}
	s.StaticImage = "caddy@sha256:" + strings.Repeat("d", 64)
	if err := s.Validate(); err != nil {
		t.Errorf("a pinned image is refused: %v", err)
	}
	if got := s.HelperImages(); !slices.Contains(got, s.StaticImage) || slices.Contains(got, DefaultStaticImage) {
		t.Errorf("HelperImages = %v, want the configured image instead of the default", got)
	}
	s.StaticImage = "caddy:2"
	err := s.Validate()
	fe, ok := err.(*app.FieldError)
	if !ok || fe.Field != "settings.staticImage" {
		t.Errorf("Validate = %v, want a field error on settings.staticImage", err)
	}
}

// The volume task's template still renders what it did before shellEnvTemplate was shared with the site task.
func TestShellEnvTemplate(t *testing.T) {
	got := shellEnvTemplate("nomad/jobs/a/b/c", "")
	want := `{{ with nomadVar "nomad/jobs/a/b/c" }}{{ range .Tuples }}{{ .K }}='{{ .V | replaceAll "'" "'\\''" }}'` + "\n" + `{{ end }}{{ end }}`
	if got != want {
		t.Errorf("template =\n%s\nwant\n%s", got, want)
	}
}

// --- The script, under a real sh with a fake rclone.

const siteKey = "SITE-SECRET-KEY-SENTINEL"

// siteFakeRclone stands for rclone: copyto from the fake bucket. Like the real one, it needs the remote's
// settings in its environment, which the script has to export.
const siteFakeRclone = `#!/bin/sh
echo "rclone $*" >> "$FAKE_LOG"
[ "$RCLONE_CONFIG_SITE_TYPE" = s3 ] || { echo "rclone: remote site is not configured" >&2; exit 4; }
if [ -n "$FAKE_RCLONE_FAIL" ]; then
  echo "rclone: s3 request failed for key ` + siteKey + ` at https://s3.example.com" >&2
  exit 3
fi
[ "$1" = copyto ] || { echo "fake rclone: unknown command $1" >&2; exit 2; }
src=${2#site:}
[ -f "$FAKE_BUCKET/$src" ] || { echo "rclone: object not found" >&2; exit 3; }
cp "$FAKE_BUCKET/$src" "$3"
`

// siteFakeTimeout stands for timeout: it runs the command without a limit.
const siteFakeTimeout = "#!/bin/sh\nshift\nexec \"$@\"\n"

// siteFakeSHA stands for sha256sum where the host has none (macOS has shasum).
const siteFakeSHA = "#!/bin/sh\nexec shasum -a 256 \"$@\"\n"

type siteRun struct {
	t       *testing.T
	dir     string
	bin     string
	data    string // the task's /alloc/data
	bucket  string
	log     string
	envFile string
	sh      string
	env     []string // more of the script's environment, for the fake tools
}

func newSiteRun(t *testing.T) *siteRun {
	t.Helper()
	r := &siteRun{t: t, dir: t.TempDir()}
	r.bin = filepath.Join(r.dir, "bin")
	r.data = filepath.Join(r.dir, "data")
	r.bucket = filepath.Join(r.dir, "bucket")
	r.log = filepath.Join(r.dir, "calls.log")
	r.envFile = filepath.Join(r.dir, "site.env")
	for _, d := range []string{r.bin, r.data, r.bucket} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"sh", "rm", "mkdir", "mv", "tar", "gzip", "wc", "tr", "cp", "cat"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s not found: %v", tool, err)
		}
		if tool == "sh" {
			r.sh = path
		}
		if err := os.Symlink(path, filepath.Join(r.bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	if path, err := exec.LookPath("sha256sum"); err == nil {
		if err := os.Symlink(path, filepath.Join(r.bin, "sha256sum")); err != nil {
			t.Fatal(err)
		}
	} else if _, err := exec.LookPath("shasum"); err == nil {
		r.fake("sha256sum", siteFakeSHA)
		if shasum, _ := exec.LookPath("shasum"); shasum != "" {
			if err := os.Symlink(shasum, filepath.Join(r.bin, "shasum")); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		t.Skip("neither sha256sum nor shasum found")
	}
	r.fake("rclone", siteFakeRclone)
	r.fake("timeout", siteFakeTimeout)
	// The sourced file as the template writes it: KEY='value', one per line.
	r.writeEnv("RCLONE_CONFIG_SITE_TYPE='s3'\nRCLONE_CONFIG_SITE_SECRET_ACCESS_KEY='" + siteKey + "'\nSITE_PATH='bkt/pre/_sites/landing'\n")
	return r
}

func (r *siteRun) fake(name, text string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.bin, name), []byte(text), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *siteRun) writeEnv(text string) {
	r.t.Helper()
	if err := os.WriteFile(r.envFile, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// put stores an object in the fake destination.
func (r *siteRun) put(rel string, content []byte) {
	r.t.Helper()
	p := filepath.Join(r.bucket, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, content, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// run runs the script as the task does; env is the task's own environment (SITE_ARCHIVE).
func (r *siteRun) run(env ...string) (stdout, stderr string, code int) {
	r.t.Helper()
	cmd := exec.Command(r.sh, "-c", SiteScript)
	cmd.Dir = r.dir
	cmd.Env = append([]string{"PATH=" + r.bin, "FAKE_LOG=" + r.log, "FAKE_BUCKET=" + r.bucket,
		"DATA=" + r.data, "SITE_ENV_FILE=" + r.envFile}, append(r.env, env...)...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	code = exitCode(r.t, cmd.Run())
	return out.String(), errOut.String(), code
}

func (r *siteRun) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(r.data, rel))
	return err == nil
}

// siteArchive packs files as the task expects, and returns the bytes with their SHA-256.
func siteArchive(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range files {
			if !yield(n) {
				return
			}
		}
	}) {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: int64(len(files[name])), Mode: 0o644}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func (r *siteRun) noLeak(stdout, stderr string) {
	r.t.Helper()
	for name, text := range map[string]string{"stdout": stdout, "stderr": stderr} {
		if strings.Contains(text, siteKey) || strings.Contains(text, "s3.example.com") {
			r.t.Errorf("%s shows what rclone or the settings said:\n%s", name, text)
		}
	}
	if b, err := os.ReadFile(r.log); err == nil && strings.Contains(string(b), siteKey) {
		r.t.Errorf("the key is in a tool's arguments:\n%s", b)
	}
}

func TestSiteScriptUnpacksTheArchive(t *testing.T) {
	r := newSiteRun(t)
	archive, sha := siteArchive(t, map[string]string{"index.html": "<h1>hi</h1>", "css/site.css": "body{}"})
	r.put("bkt/pre/_sites/landing/"+sha+".tar.gz", archive)
	// A site left by an earlier start is replaced, not merged.
	if err := os.MkdirAll(filepath.Join(r.data, "site"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.data, "site", "old.html"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := r.run("SITE_ARCHIVE=" + sha)
	if code != 0 {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if b, err := os.ReadFile(filepath.Join(r.data, "site", "index.html")); err != nil || string(b) != "<h1>hi</h1>" {
		t.Errorf("index.html = %q, %v", b, err)
	}
	if !r.exists("site/css/site.css") {
		t.Error("css/site.css was not unpacked")
	}
	if r.exists("site/old.html") {
		t.Error("the earlier site's files stayed")
	}
	for _, leftover := range []string{"caravana-site.tar.gz", "site.new"} {
		if r.exists(leftover) {
			t.Errorf("%s is left behind", leftover)
		}
	}
	calls, _ := os.ReadFile(r.log)
	if want := "rclone copyto site:bkt/pre/_sites/landing/" + sha + ".tar.gz " + filepath.Join(r.data, "caravana-site.tar.gz"); !strings.Contains(string(calls), want) {
		t.Errorf("rclone calls = %q, want %q", calls, want)
	}
	r.noLeak(stdout, stderr)
}

func TestSiteScriptFailsLoudly(t *testing.T) {
	good, goodSHA := siteArchive(t, map[string]string{"index.html": "ok"})
	notGzip := []byte("this is not an archive")
	notGzipSum := sha256.Sum256(notGzip)
	notGzipSHA := hex.EncodeToString(notGzipSum[:])

	tests := []struct {
		name    string
		setup   func(r *siteRun)
		sha     string
		want    string // in stderr
		noSite  bool   // $DATA/site must not exist
		noLeftB bool   // the downloaded archive must be removed
	}{
		{"wrong checksum", func(r *siteRun) {
			// The object under the pinned name is another archive.
			other, _ := siteArchive(t, map[string]string{"index.html": "tampered"})
			r.put("bkt/pre/_sites/landing/"+goodSHA+".tar.gz", other)
		}, goodSHA, "does not match its checksum", true, true},
		{"object missing", func(r *siteRun) {}, goodSHA, "download of the site failed (exit status 3)", true, true},
		{"rclone fails and says the key", func(r *siteRun) {
			r.put("bkt/pre/_sites/landing/"+goodSHA+".tar.gz", good)
			r.env = append(r.env, "FAKE_RCLONE_FAIL=1")
		}, goodSHA, "download of the site failed (exit status 3)", true, true},
		{"archive that isn't a tar.gz", func(r *siteRun) {
			r.put("bkt/pre/_sites/landing/"+notGzipSHA+".tar.gz", notGzip)
		}, notGzipSHA, "unpacking the site failed", true, true},
		{"settings file missing", func(r *siteRun) {
			if err := os.Remove(r.envFile); err != nil {
				t.Fatal(err)
			}
		}, goodSHA, "storage settings are missing or unreadable", true, false},
		{"settings file damaged", func(r *siteRun) {
			r.writeEnv("RCLONE_CONFIG_SITE_SECRET_ACCESS_KEY='" + siteKey + "\nSITE_PATH='x'\nfi\n")
		}, goodSHA, "storage settings are missing or unreadable", true, false},
		{"settings without a path", func(r *siteRun) {
			r.writeEnv("RCLONE_CONFIG_SITE_TYPE='s3'\n")
		}, goodSHA, "no storage path", true, false},
		{"no checksum", func(r *siteRun) {}, "", "checksum is not a SHA-256", true, false},
		{"checksum in capitals", func(r *siteRun) {}, strings.ToUpper(goodSHA), "checksum is not a SHA-256", true, false},
		{"checksum too short", func(r *siteRun) {}, goodSHA[:60], "checksum is not a SHA-256", true, false},
		{"checksum with a path in it", func(r *siteRun) {}, "../" + goodSHA[:61], "checksum is not a SHA-256", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newSiteRun(t)
			tt.setup(r)
			stdout, stderr, code := r.run("SITE_ARCHIVE=" + tt.sha)
			if code == 0 {
				t.Fatalf("exit 0, want a failure\nstdout: %s\nstderr: %s", stdout, stderr)
			}
			if !strings.Contains(stderr, "caravana-site: ") || !strings.Contains(stderr, tt.want) {
				t.Errorf("stderr = %q, want a line naming %q", stderr, tt.want)
			}
			if strings.Count(strings.TrimSpace(stderr), "\n") != 0 {
				t.Errorf("stderr is more than one line:\n%s", stderr)
			}
			if tt.noSite && r.exists("site") {
				t.Error("a site was left in place")
			}
			if tt.noLeftB && (r.exists("caravana-site.tar.gz") || r.exists("site.new")) {
				t.Error("a half-done download or unpack is left behind")
			}
			r.noLeak(stdout, stderr)
		})
	}
}
