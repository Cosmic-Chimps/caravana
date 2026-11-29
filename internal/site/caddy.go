package site

import (
	"strings"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// Where the Caddy service finds things.
const (
	// CaddyfilePath is where the image reads its configuration.
	CaddyfilePath = "/etc/caddy/Caddyfile"
	// HealthPath is the path the health check asks for, which Caddy answers itself. It doesn't depend on the
	// files, so an upload that adds or removes index.html doesn't change the definition beyond the archive; the
	// caravana-site task has already checked the files against their SHA-256 before Caddy starts.
	HealthPath = "/.well-known/caravana-health"
)

// Caddyfile is the configuration that serves a site unpacked at nomadjob.SiteDir. It turns off everything that
// needs the network or the disk beyond serving: the admin endpoint, automatic HTTPS (Traefik owns the
// certificates) and the saved configuration. A missing path answers 404.html with status 404 when the site has
// one. With singlePage, a path the site has no file for serves /index.html (a single-page app's router takes
// it from there). HealthPath is answered by Caddy itself in both.
func Caddyfile(singlePage bool) string {
	var b strings.Builder
	b.WriteString("{\n\tadmin off\n\tauto_https off\n\tpersist_config off\n}\n\n")
	b.WriteString(":80 {\n")
	b.WriteString("\troot * " + nomadjob.SiteDir + "\n")
	b.WriteString("\tencode zstd gzip\n")
	// The health path is its own route: with try_files before file_server, a path the site has no file for
	// would otherwise become /index.html, and a site without one could never pass its check.
	b.WriteString("\thandle " + HealthPath + " {\n\t\trespond 200\n\t}\n")
	b.WriteString("\thandle {\n")
	if singlePage {
		b.WriteString("\t\ttry_files {path} {path}/ /index.html\n")
	}
	b.WriteString("\t\tfile_server\n\t}\n")
	b.WriteString("\thandle_errors 404 {\n\t\trewrite * /404.html\n\t\tfile_server\n\t}\n")
	b.WriteString("}\n")
	return b.String()
}
