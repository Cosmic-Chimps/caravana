package deploy

import (
	"context"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

func TestWriteSiteVariable(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)
	dest := testDest
	dest.SecretAccessKey = "s3cr3t-site-key"
	if err := d.WriteSiteVariable(ctx, "shop--staging--home", "web", dest); err != nil {
		t.Fatal(err)
	}
	path := nomadjob.SiteVariablePath("shop--staging--home", "web")
	got := nomad.Variable(path)
	for k, want := range map[string]string{
		"RCLONE_CONFIG_SITE_TYPE":              "s3",
		"RCLONE_CONFIG_SITE_ENDPOINT":          dest.Endpoint,
		"RCLONE_CONFIG_SITE_SECRET_ACCESS_KEY": "s3cr3t-site-key",
		"SITE_PATH":                            "backups/caravana/_sites/shop--staging--home",
	} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
	for k := range got {
		if strings.HasPrefix(k, "RCLONE_CONFIG_DEST_") {
			t.Errorf("the site variable holds the backup remote's item %s", k)
		}
	}

	// A second write replaces it, so a rotated key reaches the next start.
	dest.SecretAccessKey = "rotated"
	if err := d.WriteSiteVariable(ctx, "shop--staging--home", "web", dest); err != nil {
		t.Fatal(err)
	}
	if k := nomad.Variable(path)["RCLONE_CONFIG_SITE_SECRET_ACCESS_KEY"]; k != "rotated" {
		t.Errorf("key after a rewrite = %q", k)
	}
}

func TestSiteArchivePathWithoutPrefix(t *testing.T) {
	if got := SiteArchivePath("web", BackupDestination{Bucket: "b"}); got != "b/_sites/web" {
		t.Errorf("path = %q", got)
	}
}

// TestDeleteRemovesTheSiteVariable: the app's delete lists everything under nomad/jobs/<app>/, the site
// variable included.
func TestDeleteRemovesTheSiteVariable(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)
	if err := d.WriteSiteVariable(ctx, "home", "web", testDest); err != nil {
		t.Fatal(err)
	}
	if err := NewVariables(d.nomad).Delete(ctx, "home"); err != nil {
		t.Fatal(err)
	}
	if v := nomad.Variable(nomadjob.SiteVariablePath("home", "web")); v != nil {
		t.Errorf("the site variable survived the app's delete: %v", v)
	}
}
