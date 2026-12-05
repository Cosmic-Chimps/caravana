package nomadjob

import "strings"

// Caravana's own images (feature 065, plan D1). Caravana pins a handful of images by digest: the tools its
// helper tasks and jobs run, and the server of a static site. This is the one list of them, so a finding in one
// is known to be Caravana's (an owner can't rebuild it) and the weekly check scans exactly what the code pins.
//
// Like Translate, everything here is pure.

// OwnImage is one image Caravana pins.
type OwnImage struct {
	// Role is what Caravana uses it for: "static", "backup", "names", "linger", "sqlite", "scanner", "builder" or "git".
	Role string
	// Name is what it is, in the console's words: "Caddy for static sites".
	Name string
	// Image is the default Caravana pins now (the Default*Image constant).
	Image string
	// Follows is the upstream tag a newer pin would be taken from, for the weekly check: the moving tag of the
	// line Caravana stays on ("caddy:2-alpine", "rclone/rclone:latest"), never a frozen release, which would
	// never show a fix. Its current digest says whether upstream already ships one.
	Follows string
	// Past is the defaults earlier releases pinned, newest first. A site made under one of them still follows
	// Caravana's image (plan D4).
	Past []string
}

// The roles of OwnImages.
const (
	OwnRoleStatic  = "static"
	OwnRoleBackup  = "backup"
	OwnRoleNames   = "names"
	OwnRoleLinger  = "linger"
	OwnRoleSQLite  = "sqlite"
	OwnRoleScanner = "scanner"
	OwnRoleBuilder = "builder"
	OwnRoleGit     = "git"
)

// OwnImages is every image Caravana pins by default, with the ones earlier releases pinned. It returns a new
// list each time.
func OwnImages() []OwnImage {
	return []OwnImage{
		{Role: OwnRoleStatic, Name: "Caddy for static sites", Image: DefaultStaticImage,
			Follows: "ghcr.io/cosmic-chimps/caravana-static:latest",
			Past: []string{
				// Caddy's official 2.11.9 on Alpine (the tag 2.11-alpine), the pin up to the release that moved to
				// Caravana's own build.
				"caddy@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0",
			}},
		{Role: OwnRoleBackup, Name: "rclone for backups and sites", Image: DefaultBackupImage, Follows: "rclone/rclone:latest",
			Past: []string{
				// rclone 1.71.2 on Alpine 3.22.2, the pin up to release 0.24.0.
				"rclone/rclone@sha256:3103526c506266a9ecdf064efe99bf3677d92ef6407af124d8c56b4f49cbaa51",
			}},
		{Role: OwnRoleNames, Name: "BusyBox for service names", Image: DefaultNamesImage, Follows: "busybox:latest"},
		{Role: OwnRoleLinger, Name: "BusyBox for short runs' output", Image: DefaultLingerImage, Follows: "busybox:musl"},
		{Role: OwnRoleSQLite, Name: "SQLite for SQLite file backups", Image: DefaultSQLiteImage, Follows: "alpine/sqlite:latest",
			Past: []string{
				// SQLite 3.53.4 on Alpine 3.24.3, the pin up to release 0.24.0.
				"alpine/sqlite@sha256:8df11342ae10bd360896a1f721d6e9e0a606520b58289e8a0398854d513b6555",
			}},
		{Role: OwnRoleScanner, Name: "Grype for image scanning", Image: DefaultScannerImage, Follows: "anchore/grype:latest",
			Past: []string{
				// Grype 0.117.0, the pin up to release 0.24.0.
				"anchore/grype@sha256:ddf9e9f204049f3a4a0955ef70873cabab6a31432125ad4f20a490b54950a253",
			}},
		{Role: OwnRoleBuilder, Name: "BuildKit for builds from Git", Image: DefaultBuilderImage, Follows: "moby/buildkit:rootless",
			Past: []string{
				// BuildKit 0.26.2, the pin up to release 0.24.0.
				"moby/buildkit:v0.26.2-rootless@sha256:0ffa2fcf6b8757c47d569b3ef0f03f9d5eb3b9ff5ce68d858f994f89b749da0c",
			}},
		{Role: OwnRoleGit, Name: "Git for builds from Git", Image: DefaultGitImage, Follows: "alpine/git:latest"},
	}
}

// OwnImageOf is the Caravana image that ref names, if it is one: ref's sha256 digest is the digest of an image
// Caravana pins now or pinned before. Only the digest counts, so "caddy@sha256:X" and
// "docker.io/library/caddy@sha256:X" are the same image. This says what the image is, not whether Caravana put
// it where it runs: the service layer counts it as Caravana's only under a static site's service
// (service.ownServiceImage), so an owner's app that runs the same digest is the owner's. One with no digest
// never matches.
func OwnImageOf(ref string) (OwnImage, bool) { return matchOwnImage(OwnImages(), ref) }

// matchOwnImage is OwnImageOf over list.
func matchOwnImage(list []OwnImage, ref string) (OwnImage, bool) {
	d := ImageDigest(ref)
	if d == "" {
		return OwnImage{}, false
	}
	for _, o := range list {
		if ImageDigest(o.Image) == d {
			return o, true
		}
		for _, p := range o.Past {
			if ImageDigest(p) == d {
				return o, true
			}
		}
	}
	return OwnImage{}, false
}

// ImageDigest is the "sha256:<hex>" part of an image reference, or "" when it has none.
func ImageDigest(ref string) string {
	_, d, ok := strings.Cut(ref, "@")
	if !ok || !strings.HasPrefix(d, "sha256:") {
		return ""
	}
	return d
}

// ShortImage is an image reference as the console names it: the repository's last segment and the first 12 hex
// digits of its digest, "caddy@003a97808e78". A reference with no sha256 digest comes back as it is.
func ShortImage(ref string) string {
	repo, d, ok := strings.Cut(ref, "@")
	hex, isSHA := strings.CutPrefix(d, "sha256:")
	if !ok || !isSHA {
		return ref
	}
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		repo = repo[i+1:]
	}
	repo, _, _ = strings.Cut(repo, ":") // a tag beside the digest
	return repo + "@" + hex[:min(12, len(hex))]
}

// IsOwnStaticImage reports whether ref is one of Caravana's own images for serving static sites, the current
// pin or an earlier release's.
func IsOwnStaticImage(ref string) bool {
	o, ok := OwnImageOf(ref)
	return ok && o.Role == OwnRoleStatic
}
