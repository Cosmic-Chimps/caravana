package deploy

import (
	"context"
	"maps"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// Static sites (feature 064). The service's caravana-site task reads the destination's rclone settings and the
// archive's folder from its own Nomad Variable (nomadjob.SiteVariablePath), which no other task can read.

// SiteArchivePrefix is where the archives of the app appID are kept in a destination, relative to the
// destination's own prefix: "_sites/<app ID>". No app ID starts with "_", so an app called "sites" and its
// backups under "sites/<service>/" can never be reached through it.
func SiteArchivePrefix(appID string) string { return "_sites/" + appID }

// SiteArchivePath is the archive's folder as the caravana-site task reads it: the bucket, the destination's
// prefix and SiteArchivePrefix, "bucket/prefix/_sites/<app ID>".
func SiteArchivePath(appID string, dest BackupDestination) string {
	return destinationBase(dest) + "/" + SiteArchivePrefix(appID)
}

// WriteSiteVariable writes the variable the caravana-site task of service reads: the destination's rclone
// settings (RCLONE_CONFIG_SITE_*, with its secret key) and SITE_PATH, the archive's folder. It replaces what was
// there, so a rotated key reaches the next start of the copy; a variable that already holds exactly that isn't
// written again. The app's delete removes it with the app's other
// variables (Variables.Delete lists everything under nomad/jobs/<app>/).
//
// Caravana writes it before Register: a template reading a missing variable blocks the task, and the copy would
// never start.
func (d *Deployer) WriteSiteVariable(ctx context.Context, appID, service string, dest BackupDestination) error {
	items := remoteKeys("SITE", dest)
	items["SITE_PATH"] = SiteArchivePath(appID, dest)
	path := nomadjob.SiteVariablePath(appID, service)
	have, found, err := d.readVariableIfAny(ctx, path)
	if err != nil {
		return err
	}
	if found && maps.Equal(have, items) {
		return nil
	}
	return d.writeVariable(ctx, path, items)
}

// SiteImage is the image that serves an uploaded static site under this deployer's settings (Caddy, pinned by
// digest): the one a new site's service is made with.
func (d *Deployer) SiteImage() string { return d.settings.SiteImage() }
