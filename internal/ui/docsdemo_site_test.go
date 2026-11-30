package ui

// The static site of the documentation demo (TestDocsDemo): the app docs of shop › production.

import (
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/site"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// siteArchiveOf is the made-up SHA-256 of a seeded site archive: the first digits are the ones the
// console shows as the version, the rest is made from them.
func siteArchiveOf(prefix string) string {
	return prefix + strings.TrimPrefix(demoDigest("site/"+prefix), "sha256:")[:64-len(prefix)]
}

// seedStaticSiteApp makes the app docs of production: a static site, three uploads (two from the
// console, one from CI), served by Caddy at docs.shop.example.com. The archives are not in the
// demo's bucket (nothing leaves the process); the pages never read them.
func (d *docsDemo) seedStaticSiteApp(t *testing.T) {
	t.Helper()
	id := shopID("production", "docs")
	upload := func(prefix string, size int64, files int) *app.Site {
		return &app.Site{Archive: siteArchiveOf(prefix), Size: size, Files: files, Destination: "main"}
	}
	last := upload("a1b2c3d4", 176*1024+300, 12)
	a := site.NewApp(id, site.Archive{SHA256: last.Archive, Size: last.Size, Files: last.Files},
		site.Options{Domain: "docs.shop.example.com", Destination: "main"})
	a.Name = "docs"
	ci := &app.Origin{Commit: "4be07d3", Ref: "refs/heads/main", Actor: "ana", Repository: "acme/shop-docs",
		Run: "https://github.com/acme/shop-docs/actions/runs/" + strings.Repeat("5", 10)}
	d.history(t, a,
		demoDeploy{ID: "docs-p1", Ago: 6 * 24 * time.Hour, Took: 33 * time.Second, Trigger: app.TriggerConsole, Actor: docsDemoEmail,
			Status: store.StatusHealthy, Version: 1, Site: upload("5c8d20ae", 141*1024+700, 9)},
		demoDeploy{ID: "docs-p2", Ago: 2*24*time.Hour + 2*time.Hour, Took: 31 * time.Second, Trigger: app.TriggerManual, Token: "shop-ci", Actor: docsDemoEmail,
			Origin: ci, Status: store.StatusHealthy, Version: 2, Site: upload("7e03f9b1", 163*1024+900, 11)},
		demoDeploy{ID: "docs-p3", Ago: 3 * time.Hour, Took: 32 * time.Second, Trigger: app.TriggerConsole, Actor: docsDemoEmail,
			Status: store.StatusHealthy, Version: 3, Site: last, Image: nomadjob.DefaultStaticImage},
	)
	stubs, _ := d.copyStubs(id, "web", 3, 1, 3*time.Hour, 6, 24)
	// Caddy reserves little: 100 MHz and 64 MB, a burst up to 256 MB.
	for i := range stubs {
		stubs[i].AllocatedResources.Tasks["web"] = &api.AllocatedTaskResources{
			Cpu:    api.AllocatedCpuResources{CpuShares: 100},
			Memory: api.AllocatedMemoryResources{MemoryMB: 64, MemoryMaxMB: 256},
		}
	}
	d.Nomad.SetCopies(id, stubs...)
}
