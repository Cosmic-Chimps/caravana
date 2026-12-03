package nomadjob

import (
	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// The caravana-site task (feature 064, plan D5). A service that serves an uploaded static site gets a prestart
// task beside its own. On every start of the copy it fetches the site's archive from the backup destination it
// is kept in, checks it against the SHA-256 the app's definition pins, and unpacks it where the service (Caddy)
// serves from. A copy that moves to another server fetches it again, so the running site never needs Caravana.
//
// The task fails loudly (a non-zero exit with one line naming the step) when it can't fetch or verify the
// archive, so the copy never starts and the deploy's health check reverts it. The destination's key is only in
// the task's own variable and its secrets directory: the Caddy task can't read either. Nomad's `artifact` block
// isn't used: an S3 artifact would carry the key in its URL, in the job.
//
// Like Translate, everything here is pure.

// DefaultStaticImage is Caravana's own Caddy (feature 065, deploy/static: Caddy 2.11.9 with its Go dependencies at
// their newest patch, no operating system packages), built and attested by static-image.yml on main on 2026-11-30,
// pinned by digest alone (an index, so it runs on amd64 and arm64): the image that serves a static site. A tag
// beside the digest would only make every deploy warn that the tag is ignored.
const DefaultStaticImage = "ghcr.io/cosmic-chimps/caravana-static@sha256:96e78761c5611f51afc6271ce5198cd72026275609436af1b2dc2acce9efc6ed"

// SiteImage is the image that serves a static site under these settings: StaticImage, or the built-in one.
func (s Settings) SiteImage() string { return s.staticImage() }

// staticImage is the static site image these settings use.
func (s Settings) staticImage() string {
	if s.StaticImage == "" {
		return DefaultStaticImage
	}
	return s.StaticImage
}

// SiteTaskName is the name of the task. app.Validate keeps a service from taking it.
const SiteTaskName = app.SiteTaskName

// SiteDir is where the task unpacks the site and Caddy serves it from, as both tasks see it: /alloc/data is the
// directory the tasks of a copy share.
const SiteDir = "/alloc/data/site"

// SiteVariablePath is the Nomad Variable the task reads the destination's key and the archive's folder from. It
// is under the service's own path, so Nomad's implicit policy lets this task, and no other, read it (like
// VolumeVariablePath). Caravana writes it before every register, so it always exists: a template reading a
// missing variable blocks the task, and the copy never starts.
func SiteVariablePath(appID, service string) string {
	return SecretsPath(appID, service) + "/" + SiteTaskName
}

// Where the task's template renders, as the script sees it. It is under secrets/, which Nomad's file system
// API never shows: the file holds the destination's secret key.
const (
	siteEnvDest = "secrets/site.env"
	siteEnvPath = "/secrets/site.env"
	// siteArchiveEnv is the task's environment variable that names the archive: its SHA-256.
	siteArchiveEnv = "SITE_ARCHIVE"
)

// Resources of the task. Nomad holds a prestart task's reservation for the copy's whole life, so it stays
// small; the ceiling is the burst of the download and the unpacking. The reservation is enough for rclone to
// download a 50 MB archive on its own: a Nomad without memory oversubscription ignores the ceiling.
const (
	siteCPUMHz      = 50
	siteMemoryMB    = 64
	siteMemoryMaxMB = 256
)

// siteTask is the caravana-site task of svc, which serves a site. The backup image is the task's image: it has
// rclone, tar and BusyBox.
func siteTask(appID string, svc app.Service, s Settings) *api.Task {
	return &api.Task{
		Name:      SiteTaskName,
		Driver:    "docker",
		Lifecycle: &api.TaskLifecycle{Hook: "prestart"},
		Config: helperSecurity(map[string]any{
			"image":      s.backupImage(),
			"entrypoint": []string{"/bin/sh", "-c"},
			"args":       []string{SiteScript},
		}, filesCapabilities...),
		Env: map[string]string{siteArchiveEnv: svc.Site.Archive},
		Resources: &api.Resources{
			CPU:         new(siteCPUMHz),
			MemoryMB:    new(siteMemoryMB),
			MemoryMaxMB: new(siteMemoryMaxMB),
		},
		Templates: []*api.Template{{
			EmbeddedTmpl: new(shellEnvTemplate(SiteVariablePath(appID, svc.Name), "")),
			DestPath:     new(siteEnvDest),
			Envvars:      new(false),
			ChangeMode:   new("noop"),
		}},
	}
}

// SiteScript is the task's command, run as /bin/sh -c in the backup image (BusyBox ash). It is POSIX sh, and
// uses $VAR and $(...) only: Nomad interpolates ${...} in task config before the shell sees it.
//
// SITE_ARCHIVE (the task's env) is the SHA-256 the definition pins. The rendered variable gives the
// destination's rclone settings (RCLONE_CONFIG_SITE_*) and SITE_PATH, the archive's folder in the bucket. The
// script downloads <SITE_PATH>/<SITE_ARCHIVE>.tar.gz, checks its SHA-256, and unpacks it into a fresh SITE_DIR.
//
// Every failure exits non-zero after one line on stderr that names the step. The lines never hold what rclone
// printed (its messages can name the endpoint and the key's ID), the key, or the settings file.
//
// DATA and SITE_ENV_FILE can be set in the environment, for tests; the defaults are the task's real paths.
const SiteScript = `[ -n "$DATA" ] || DATA=/alloc/data
[ -n "$SITE_ENV_FILE" ] || SITE_ENV_FILE=` + siteEnvPath + `

fail() {
  echo "caravana-site: $1" >&2
  exit 1
}

sha=$SITE_ARCHIVE
case "$sha" in
  ''|*[!0-9a-f]*) fail "the site's checksum is not a SHA-256" ;;
esac
[ "$(printf '%s' "$sha" | wc -c | tr -d ' ')" = 64 ] || fail "the site's checksum is not a SHA-256"

# The destination's settings. A damaged file ends a subshell first, so the script stops with a line of its own.
( . "$SITE_ENV_FILE" ) > /dev/null 2>&1 || fail "the site's storage settings are missing or unreadable"
set -a
. "$SITE_ENV_FILE"
set +a
[ -n "$SITE_PATH" ] || fail "the site has no storage path"

archive="$DATA/caravana-site.tar.gz"
rm -f "$archive"
timeout 300 rclone copyto "site:$SITE_PATH/$sha.tar.gz" "$archive" > /dev/null 2>&1 || {
  status=$?
  rm -f "$archive"
  fail "the download of the site failed (exit status $status)"
}

got=$(sha256sum "$archive" 2> /dev/null)
set -- $got
[ "$1" = "$sha" ] || {
  rm -f "$archive"
  fail "the downloaded site does not match its checksum"
}

rm -rf "$DATA/site.new" "$DATA/site"
mkdir -p "$DATA/site.new" || fail "the folder for the site can't be made"
tar -xzf "$archive" -C "$DATA/site.new" > /dev/null 2>&1 || {
  rm -rf "$DATA/site.new" "$archive"
  fail "unpacking the site failed"
}
mv "$DATA/site.new" "$DATA/site" || fail "the unpacked site can't be put in place"
rm -f "$archive"
echo "caravana-site: serving the site $sha"
`
