package deploy

import (
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// The export of a static site (feature 064) writes the caravana-site task and its header names the variable the
// task reads, so a job run by hand isn't left waiting for it.
func TestExportOfAStaticSite(t *testing.T) {
	d, _, _ := newTestDeployer(t)
	archive := strings.Repeat("ab", 32)
	a := app.App{
		ID:     "landing",
		Source: app.Source{Kind: app.SourceSite},
		Services: []app.Service{{
			Name:    "web",
			Image:   nomadjob.DefaultStaticImage,
			Ports:   []app.Port{{Name: "http", ContainerPort: 80}},
			Domains: []app.Domain{{Host: "landing.example.com", Port: "http"}},
			Health:  &app.HealthCheck{Path: "/.well-known/caravana-health"},
			Files:   []app.File{{Path: "/etc/caddy/Caddyfile", Content: ":80 {\n\tfile_server\n}\n"}},
			Site:    &app.Site{Archive: archive, Size: 100, Files: 1, Destination: "main"},
		}},
	}
	dep := app.Deployment{ID: "d1", Trigger: app.TriggerManual, Digests: map[string]string{"web": "caddy@sha256:" + strings.Repeat("c", 64)}}

	got, err := d.Export(a, dep, time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# - Nomad Variable nomad/jobs/landing/web/caravana-site, which the caravana-site task of service web reads before the service starts.",
		`backup destination "main"`,
		"SITE_PATH",
		"# " + `  The archive ` + archive + ".tar.gz must be in that folder",
		`task "caravana-site" {`,
		`SITE_ARCHIVE" = "` + archive + `"`,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("export lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(string(got), "Nothing beyond") {
		t.Error("the header says the job needs nothing")
	}
}
