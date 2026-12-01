package site

import (
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// Run `go test ./internal/site -update` to rewrite the golden files, then review the diff.
var update = flag.Bool("update", false, "rewrite golden files")

func TestCaddyfile(t *testing.T) {
	for name, single := range map[string]bool{"caddyfile": false, "caddyfile-singlepage": true} {
		t.Run(name, func(t *testing.T) {
			got := Caddyfile(single)
			path := filepath.Join("testdata", name+".golden")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (run with -update to create it): %v", err)
			}
			if got != string(want) {
				t.Errorf("Caddyfile(%v) differs from %s:\n%s", single, path, got)
			}
			if strings.Contains(got, "try_files") != single {
				t.Errorf("try_files is in the Caddyfile = %v, want %v", !single, single)
			}
		})
	}
}

// nomadjob's goldens hold a copy of each Caddyfile (it can't import this package). Reading them here keeps the
// copies in step with what Caddyfile writes.
func TestCaddyfileMatchesTheJobGoldens(t *testing.T) {
	for golden, single := range map[string]bool{"site": false, "site-singlepage": true} {
		raw, err := os.ReadFile(filepath.Join("..", "nomadjob", "testdata", golden+".golden.json"))
		if err != nil {
			t.Fatal(err)
		}
		var job struct {
			Job struct {
				TaskGroups []struct {
					Tasks []struct {
						Templates []struct{ EmbeddedTmpl string }
					}
				}
			}
		}
		if err := json.Unmarshal(raw, &job); err != nil {
			t.Fatal(err)
		}
		var found bool
		for _, task := range job.Job.TaskGroups[0].Tasks {
			for _, tmpl := range task.Templates {
				found = found || tmpl.EmbeddedTmpl == Caddyfile(single)
			}
		}
		if !found {
			t.Errorf("nomadjob/testdata/%s.golden.json has no template equal to Caddyfile(%v): update its copy in site_test.go", golden, single)
		}
	}
}

// settings are the lab's.
func settings() nomadjob.Settings {
	return nomadjob.Settings{Entrypoint: "websecure", DefaultCPUMHz: 100, DefaultMemoryMB: 64, DefaultMemoryMaxMB: 256}
}

func deployment() app.Deployment {
	return app.Deployment{ID: "d1", Trigger: app.TriggerManual, Digests: map[string]string{ServiceName: "caddy@sha256:" + strings.Repeat("c", 64)}}
}

func testArchive(t *testing.T, items ...item) Archive {
	t.Helper()
	a, err := normalize(t, zipOf(t, items...), "")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestNewApp(t *testing.T) {
	a := testArchive(t, item{name: "index.html", data: "home"}, item{name: "a.css", data: "x"})
	got := NewApp("landing", a, Options{Domain: "landing.example.com", Destination: "main"})

	if got.ID != "landing" || got.Source.Kind != app.SourceSite || len(got.Services) != 1 {
		t.Fatalf("app = %+v", got)
	}
	svc := got.Services[0]
	if svc.Name != "web" || svc.Image != nomadjob.DefaultStaticImage {
		t.Errorf("service %q image %q", svc.Name, svc.Image)
	}
	if !reflect.DeepEqual(svc.Ports, []app.Port{{Name: "http", ContainerPort: 80}}) {
		t.Errorf("ports = %+v", svc.Ports)
	}
	if !reflect.DeepEqual(svc.Resources, app.Resources{CPUMHz: 100, MemoryMB: 64, MemoryMaxMB: 256}) {
		t.Errorf("resources = %+v", svc.Resources)
	}
	if !reflect.DeepEqual(svc.Domains, []app.Domain{{Host: "landing.example.com", Port: "http"}}) {
		t.Errorf("domains = %+v", svc.Domains)
	}
	if svc.Health == nil || svc.Health.Path != HealthPath {
		t.Errorf("health = %+v, want an HTTP check on %s", svc.Health, HealthPath)
	}
	if !reflect.DeepEqual(svc.Files, []app.File{{Path: "/etc/caddy/Caddyfile", Content: Caddyfile(false)}}) {
		t.Errorf("files = %+v", svc.Files)
	}
	want := &app.Site{Archive: a.SHA256, Size: a.Size, Files: 2, Destination: "main"}
	if !reflect.DeepEqual(svc.Site, want) {
		t.Errorf("site = %+v, want %+v", svc.Site, want)
	}
	if err := nomadjob.Check(got, settings()); err != nil {
		t.Errorf("the app isn't valid: %v", err)
	}
	if _, err := nomadjob.Translate(got, deployment(), settings(), nil); err != nil {
		t.Errorf("Translate: %v", err)
	}
}

func TestNewAppOptions(t *testing.T) {
	a := testArchive(t, item{name: "about.html", data: "no index"})
	yes := true
	got := NewApp("blog", a, Options{Image: "caddy@sha256:" + strings.Repeat("d", 64), Destination: "offsite", SinglePage: &yes})
	svc := got.Services[0]
	if svc.Image != "caddy@sha256:"+strings.Repeat("d", 64) {
		t.Errorf("image = %q", svc.Image)
	}
	if len(svc.Domains) != 0 {
		t.Errorf("domains = %+v, want none when the owner gave none", svc.Domains)
	}
	if svc.Health.Path != HealthPath {
		t.Errorf("health path = %q, want %q for a site without index.html", svc.Health.Path, HealthPath)
	}
	if !svc.Site.SinglePage || svc.Site.Destination != "offsite" || svc.Files[0].Content != Caddyfile(true) {
		t.Errorf("site = %+v, caddyfile single page = %v", svc.Site, svc.Files[0].Content == Caddyfile(true))
	}
	if err := nomadjob.Check(got, settings()); err != nil {
		t.Errorf("the app isn't valid: %v", err)
	}
}

// storedSite is a site app an owner has configured beyond what an upload gives it.
func storedSite(t *testing.T) app.App {
	t.Helper()
	a := NewApp("landing", testArchive(t, item{name: "index.html", data: "v1"}), Options{Domain: "landing.example.com", Destination: "main"})
	svc := &a.Services[0]
	svc.Env = []app.EnvVar{{Name: "X", Value: "1"}}
	svc.Domains[0].TeamOnly = true
	svc.Resources.MemoryMB = 128
	svc.Replicas = new(2)
	svc.Placement = &app.Placement{Avoid: []string{"one"}}
	svc.Health.Interval = 30e9
	return a
}

func TestApply(t *testing.T) {
	stored := storedSite(t)
	before, _ := json.Marshal(stored)
	next := testArchive(t, item{name: "index.html", data: "v2"}, item{name: "new.html", data: "n"})

	got, err := Apply(stored, next, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := json.Marshal(stored); string(after) != string(before) {
		t.Error("Apply changed the stored app")
	}
	svc, old := got.Services[0], stored.Services[0]
	if svc.Site.Archive != next.SHA256 || svc.Site.Files != 2 || svc.Site.Size != next.Size {
		t.Errorf("site = %+v, want the new archive", svc.Site)
	}
	if svc.Site.Destination != "main" || svc.Site.SinglePage {
		t.Errorf("site = %+v, want the stored destination and single-page choice kept", svc.Site)
	}
	// Everything else is the stored app's.
	want := old
	want.Site = svc.Site
	if !reflect.DeepEqual(svc, want) {
		t.Errorf("service = %+v\nwant     %+v", svc, want)
	}
	if got.ID != stored.ID || got.Source != stored.Source {
		t.Errorf("app = %+v", got)
	}
	if err := nomadjob.Check(got, settings()); err != nil {
		t.Errorf("the applied app isn't valid: %v", err)
	}
}

// Applying the archive the app already has changes nothing: the same payload twice is no change (constitution III).
func TestApplySameArchive(t *testing.T) {
	stored := storedSite(t)
	same := testArchive(t, item{name: "index.html", data: "v1"})
	got, err := Apply(stored, same, Options{})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(stored)
	b, _ := json.Marshal(got)
	if string(a) != string(b) {
		t.Errorf("applying the same archive changed the app:\n%s\n%s", a, b)
	}
}

func TestApplyOptions(t *testing.T) {
	stored := storedSite(t)
	noIndex := testArchive(t, item{name: "about.html", data: "x"})
	yes, no := true, false

	t.Run("single page on", func(t *testing.T) {
		got, err := Apply(stored, noIndex, Options{SinglePage: &yes, Destination: "offsite"})
		if err != nil {
			t.Fatal(err)
		}
		svc := got.Services[0]
		if !svc.Site.SinglePage || svc.Site.Destination != "offsite" {
			t.Errorf("site = %+v", svc.Site)
		}
		if len(svc.Files) != 1 || svc.Files[0].Content != Caddyfile(true) {
			t.Errorf("the Caddyfile isn't the single-page one: %+v", svc.Files)
		}
		if svc.Health.Path != HealthPath || svc.Health.Interval != 30e9 {
			t.Errorf("health = %+v, want the well-known path with the interval kept", svc.Health)
		}
	})
	t.Run("single page kept, then off", func(t *testing.T) {
		on, err := Apply(stored, noIndex, Options{SinglePage: &yes})
		if err != nil {
			t.Fatal(err)
		}
		kept, err := Apply(on, noIndex, Options{})
		if err != nil || !kept.Services[0].Site.SinglePage {
			t.Errorf("an unset choice must keep the stored one: %+v, %v", kept.Services[0].Site, err)
		}
		off, err := Apply(on, noIndex, Options{SinglePage: &no})
		if err != nil || off.Services[0].Site.SinglePage || off.Services[0].Files[0].Content != Caddyfile(false) {
			t.Errorf("an explicit false turns it off: %+v, %v", off.Services[0].Site, err)
		}
	})
	t.Run("an index appearing changes nothing but the site", func(t *testing.T) {
		without, err := Apply(stored, noIndex, Options{})
		if err != nil {
			t.Fatal(err)
		}
		with, err := Apply(without, testArchive(t, item{name: "index.html", data: "x"}), Options{})
		if err != nil || !reflect.DeepEqual(with.Services[0].Health, without.Services[0].Health) {
			t.Errorf("health = %+v, %v", with.Services[0].Health, err)
		}
		if field, ok := app.ImagesOnlyChange(without, with); !ok {
			t.Errorf("a new archive must be a deploy-level change, but %s differs", field)
		}
	})
	t.Run("the other files of the service stay", func(t *testing.T) {
		s := storedSite(t)
		s.Services[0].Files = append(s.Services[0].Files, app.File{Path: "/etc/other.conf", Content: "x"})
		got, err := Apply(s, noIndex, Options{SinglePage: &yes})
		if err != nil || len(got.Services[0].Files) != 2 || got.Services[0].Files[1].Path != "/etc/other.conf" {
			t.Errorf("files = %+v, %v", got.Services[0].Files, err)
		}
		if len(s.Services[0].Files) != 2 || s.Services[0].Files[0].Content != Caddyfile(false) {
			t.Error("Apply changed the stored app's files")
		}
	})
}

// A domain the site doesn't have is added beside the others, on their port; one it has (in any case) changes nothing.
func TestApplyDomain(t *testing.T) {
	stored := storedSite(t)
	same := testArchive(t, item{name: "index.html", data: "v1"})

	got, err := Apply(stored, same, Options{Domain: "www.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	doms := got.Services[0].Domains
	if len(doms) != 2 || doms[0] != stored.Services[0].Domains[0] || doms[1] != (app.Domain{Host: "www.example.com", Port: "http"}) {
		t.Errorf("domains = %+v, want the stored one kept and www.example.com added", doms)
	}
	if len(stored.Services[0].Domains) != 1 {
		t.Error("Apply changed the stored app's domains")
	}
	if err := nomadjob.Check(got, settings()); err != nil {
		t.Errorf("the applied app isn't valid: %v", err)
	}
	if field, ok := app.ImagesOnlyChange(stored, got); ok || field != "services[0].domains" {
		t.Errorf("a new domain is a configure-level change: ImagesOnlyChange = %q, %v", field, ok)
	}

	for _, host := range []string{"landing.example.com", "Landing.Example.com"} {
		kept, err := Apply(stored, same, Options{Domain: host})
		if err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(stored)
		b, _ := json.Marshal(kept)
		if string(a) != string(b) {
			t.Errorf("%s: a domain the site has changed the app:\n%s\n%s", host, a, b)
		}
	}

	bare := NewApp("bare", same, Options{Destination: "main"})
	got, err = Apply(bare, same, Options{Domain: "bare.example.com"})
	if err != nil || len(got.Services[0].Domains) != 1 || got.Services[0].Domains[0] != (app.Domain{Host: "bare.example.com", Port: "http"}) {
		t.Errorf("a site with no domain gets it on its port: %+v, %v", got.Services[0].Domains, err)
	}
}

func TestApplyRefusesAnAppThatIsNotASite(t *testing.T) {
	a := testArchive(t, item{name: "index.html", data: "x"})
	tests := map[string]app.App{
		"an image app": {ID: "web", Source: app.Source{Kind: app.SourceImage}, Services: []app.Service{{Name: "web", Image: "x/y:1"}}},
		"an undefined": {ID: "web", Source: app.Source{Kind: app.SourceImage}},
		"a site app without a site": func() app.App {
			s := storedSite(t)
			s.Services[0].Site = nil
			return s
		}(),
		"two services": func() app.App {
			s := storedSite(t)
			s.Services = append(s.Services, app.Service{Name: "w", Image: "x/y:1"})
			return s
		}(),
	}
	for name, stored := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Apply(stored, a, Options{}); !errors.Is(err, ErrNotASite) {
				t.Errorf("Apply = %v, want ErrNotASite", err)
			}
		})
	}
}

func TestFollowImage(t *testing.T) {
	const past = "caddy@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const owners = "caddy@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	cur := nomadjob.DefaultStaticImage
	own := func(ref string) bool { return ref == past || ref == cur }
	siteApp := func(image string) app.App {
		return NewApp("home", Archive{SHA256: strings.Repeat("a", 64), Size: 1, Files: 1}, Options{Image: image, Destination: "main"})
	}
	notASite := app.App{ID: "web", Services: []app.Service{{Name: "web", Image: past}}}

	tests := []struct {
		name      string
		in        app.App
		current   string
		wantImage string
		replaced  string
		changed   bool
	}{
		{"an earlier pin", siteApp(past), cur, cur, past, true},
		{"already current", siteApp(cur), cur, cur, "", false},
		{"the same digest under another name", siteApp("docker.io/library/" + cur), cur, "docker.io/library/" + cur, "", false},
		{"the owner's image", siteApp(owners), cur, owners, "", false},
		{"not a site", notASite, cur, past, "", false},
		{"a current image with no digest", siteApp(past), "caddy:2", past, "", false},
	}
	for _, tc := range tests {
		before := tc.in.Services[0].Image
		got, replaced, changed := FollowImage(tc.in, tc.current, own)
		if changed != tc.changed || replaced != tc.replaced || got.Services[0].Image != tc.wantImage {
			t.Errorf("%s: FollowImage = %q, %q, %v; want %q, %q, %v", tc.name, got.Services[0].Image, replaced, changed, tc.wantImage, tc.replaced, tc.changed)
		}
		if tc.in.Services[0].Image != before {
			t.Errorf("%s: the app that was passed in changed", tc.name)
		}
	}
}
