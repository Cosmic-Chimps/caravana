// Package config reads Caravana's settings from environment variables and
// command-line flags. A flag wins over its environment variable, which wins
// over the built-in default.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/httpx"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// Config is everything the control plane needs to start.
type Config struct {
	// Listen is the HTTP address, host:port, for the API and the pages.
	// Loopback by default.
	Listen string
	// DataDir holds the SQLite store and its lock file.
	DataDir string
	// Settings are passed to the Nomad job translator.
	Settings nomadjob.Settings
	// NomadAddr is the Nomad HTTP API, e.g. "http://127.0.0.1:4646".
	NomadAddr string
	// WebhookListen is the optional webhook-only listener, host:port. It serves
	// nothing but POST /v1/webhooks/{id}, so it can be exposed while the rest of
	// the API stays on Listen. Empty means off.
	WebhookListen string
	// TrustedProxies are the proxies (Traefik) whose X-Forwarded-For and
	// X-Forwarded-Proto headers Caravana believes. Empty by default: nobody.
	TrustedProxies httpx.Proxies
	// NomadToken is the Nomad ACL token. It comes from the environment only:
	// a flag would show it in the process list.
	NomadToken Secret
	// VolumeBackupTimeout is how long a volume backup or restore may take
	// before it is given up (feature 016). The service stays stopped for as
	// long as the run lasts, so it bounds that too.
	VolumeBackupTimeout time.Duration
	// PublicURL is the console's own address, such as
	// "https://caravana.example.com", without a trailing slash (feature 018).
	// Notifications use it to link to the page about an event; empty means
	// messages have no links.
	PublicURL string
	// NotifyResolveAfter is how long a problem must be gone from the needs-you
	// list before "resolved" is sent, so one that flaps does not send a message
	// on every swing (feature 018).
	NotifyResolveAfter time.Duration
	// EdgeAddress is where Traefik's public HTTPS entrypoint answers, host:port,
	// as seen from this machine. The domain checks dial it with the domain as
	// the TLS server name to read the certificate it serves (feature 023).
	EdgeAddress string
	// DNSResolvers are the resolvers the domain checks ask directly, besides the
	// host's system resolver (feature 023, GitHub #54). CARAVANA_DNS_RESOLVERS
	// empty gives Cloudflare's and Google's (edge.PublicResolvers); "system"
	// gives none, so only the system resolver is asked; a comma list of
	// ip[:port] gives those, port 53 when it is not said.
	DNSResolvers []netip.AddrPort
	// ACME is the certificate authority the installation uses: "production" or
	// "staging" (Let's Encrypt), "none" (Traefik's own certificate), or empty
	// when it isn't said. The console words its certificate advice by it.
	ACME string
	// ACMEEmail is the address given to the certificate authority; empty when
	// it isn't said.
	ACMEEmail string
	// DockerRoot is the directory Docker keeps its images and layers in, as the
	// host's Docker says (`docker info`), so Monitoring can name the filesystem
	// they are on (feature 025). The installer writes it; /var/lib/docker
	// otherwise.
	DockerRoot string
	// TraefikMetricsURL is where Traefik serves its Prometheus numbers, on the
	// host's loopback (feature 025). Empty means Monitoring doesn't read them.
	TraefikMetricsURL string
	// HostRoot is the directory Caravana reads the host's operating system files
	// under (apt's history, the reboot marker; feature 027) in place of "/". Empty
	// means "/". For development and tests; the files are only ever read.
	HostRoot string
	// ReleaseURL is the address of GitHub's "latest release" answer the release check asks (feature
	// 027), in place of GitHub's own. Empty keeps GitHub's. https, or http to a loopback host: for
	// the lab and tests (feature 030).
	ReleaseURL string
	// TemplatesURL is the directory the template catalog check reads SHA256SUMS and catalog.json
	// from (feature 035), in place of the catalog repository's latest release. Empty keeps that.
	// https, or http to a loopback host: for the lab and tests.
	TemplatesURL string
	// UpdaterDir is the directory the root updater writes its marker, status and logs in (feature
	// 030); Caravana only reads it. /var/lib/caravana-update unless said.
	UpdaterDir string
	// ManualUpdates is true when CARAVANA_UPDATES is "manual": Caravana never starts an update
	// (console, API or automatic) and shows the command to run on the server instead. The installer
	// writes it with --manual-updates.
	ManualUpdates bool
}

// DefaultUpdaterDir is where the installer makes the root updater's directory (feature 030).
const DefaultUpdaterDir = "/var/lib/caravana-update"

// Secret is a string that never prints. Formatting it with fmt or logging it
// with slog gives "[redacted]"; Reveal returns the value for the one place
// that needs it.
type Secret string

const redacted = "[redacted]"

func (Secret) String() string   { return redacted }
func (Secret) GoString() string { return redacted }

// LogValue makes slog log "[redacted]" instead of the value. slog checks for
// this method (the slog.LogValuer interface) on every value it logs.
func (Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON covers the case LogValue can't: slog's JSON handler encodes a
// struct that contains a Secret with encoding/json, field by field.
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// Reveal returns the secret's value.
func (s Secret) Reveal() string { return string(s) }

// setting describes one setting's environment variable and flag.
type setting struct {
	env, flag string
}

func (s setting) String() string { return s.env + " / -" + s.flag }

var (
	listenSetting        = setting{"CARAVANA_LISTEN", "listen"}
	dataDirSetting       = setting{"CARAVANA_DATA_DIR", "data-dir"}
	entrypointSetting    = setting{"CARAVANA_TRAEFIK_ENTRYPOINT", "traefik-entrypoint"}
	certResolverSetting  = setting{"CARAVANA_CERT_RESOLVER", "cert-resolver"}
	cpuSetting           = setting{"CARAVANA_DEFAULT_CPU_MHZ", "default-cpu-mhz"}
	memorySetting        = setting{"CARAVANA_DEFAULT_MEMORY_MB", "default-memory-mb"}
	memoryMaxSetting     = setting{"CARAVANA_DEFAULT_MEMORY_MAX_MB", "default-memory-max-mb"}
	namesImageSetting    = setting{"CARAVANA_NAMES_IMAGE", "names-image"}
	backupImageSetting   = setting{"CARAVANA_BACKUP_IMAGE", "backup-image"}
	sqliteImageSetting   = setting{"CARAVANA_SQLITE_IMAGE", "sqlite-image"}
	scannerImageSetting  = setting{"CARAVANA_SCANNER_IMAGE", "scanner-image"}
	builderImageSetting  = setting{"CARAVANA_BUILDER_IMAGE", "builder-image"}
	gitImageSetting      = setting{"CARAVANA_GIT_IMAGE", "git-image"}
	staticImageSetting   = setting{"CARAVANA_STATIC_IMAGE", "static-image"}
	lingerImageSetting   = setting{"CARAVANA_LINGER_IMAGE", "linger-image"}
	volumeTimeoutSetting = setting{"CARAVANA_VOLUME_BACKUP_TIMEOUT", "volume-backup-timeout"}
	publicURLSetting     = setting{"CARAVANA_PUBLIC_URL", "public-url"}
	resolveAfterSetting  = setting{"CARAVANA_NOTIFY_RESOLVE_AFTER", "notify-resolve-after"}
	edgeAddressSetting   = setting{"CARAVANA_EDGE_ADDRESS", "edge-address"}
	dnsResolversSetting  = setting{"CARAVANA_DNS_RESOLVERS", "dns-resolvers"}
	acmeSetting          = setting{"CARAVANA_ACME", "acme"}
	acmeEmailSetting     = setting{"CARAVANA_ACME_EMAIL", "acme-email"}
	dockerRootSetting    = setting{"CARAVANA_DOCKER_ROOT", "docker-root"}
	metricsURLSetting    = setting{"CARAVANA_TRAEFIK_METRICS_URL", "traefik-metrics-url"}
	hostRootSetting      = setting{"CARAVANA_HOST_ROOT", "host-root"}
	releaseURLSetting    = setting{"CARAVANA_RELEASE_URL", "release-url"}
	templatesURLSetting  = setting{"CARAVANA_TEMPLATES_URL", "templates-url"}
	updaterDirSetting    = setting{"CARAVANA_UPDATER_DIR", "updater-dir"}
	updatesSetting       = setting{"CARAVANA_UPDATES", "updates"}
	// Nomad's own variable names, the ones `deploy/dev/lab.sh env` prints.
	webhookListenSetting  = setting{"CARAVANA_WEBHOOK_LISTEN", "webhook-listen"}
	nomadAddrSetting      = setting{"NOMAD_ADDR", "nomad-addr"}
	trustedProxiesSetting = setting{"CARAVANA_TRUSTED_PROXIES", "trusted-proxies"}
	nomadTokenEnv         = "NOMAD_TOKEN"
)

// translatorSettings maps nomadjob's field names to our settings, so its
// validation errors name the env var and flag the operator actually sets.
var translatorSettings = map[string]setting{
	"settings.entrypoint":         entrypointSetting,
	"settings.certResolver":       certResolverSetting,
	"settings.defaultCPUMHz":      cpuSetting,
	"settings.defaultMemoryMB":    memorySetting,
	"settings.defaultMemoryMaxMB": memoryMaxSetting,
	"settings.namesImage":         namesImageSetting,
	"settings.backupImage":        backupImageSetting,
	"settings.sqliteImage":        sqliteImageSetting,
	"settings.scannerImage":       scannerImageSetting,
	"settings.builderImage":       builderImageSetting,
	"settings.gitImage":           gitImageSetting,
	"settings.staticImage":        staticImageSetting,
	"settings.lingerImage":        lingerImageSetting,
}

// Load reads the configuration. args are the command-line arguments without
// the program name; getenv is os.Getenv, or a fake in tests.
func Load(args []string, getenv func(string) string) (Config, error) {
	envOr := func(s setting, def string) string {
		if v := getenv(s.env); v != "" {
			return v
		}
		return def
	}

	fs := flag.NewFlagSet("caravana", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // the caller prints the returned error
	listen := fs.String(listenSetting.flag, envOr(listenSetting, "127.0.0.1:7070"), "HTTP listen address, host:port")
	dataDir := fs.String(dataDirSetting.flag, envOr(dataDirSetting, "data"), "directory for the SQLite store")
	entrypoint := fs.String(entrypointSetting.flag, envOr(entrypointSetting, "websecure"), "Traefik entrypoint for app routers")
	certResolver := fs.String(certResolverSetting.flag, envOr(certResolverSetting, ""), "Traefik certificate resolver; empty means Traefik's default certificate")
	cpu := fs.String(cpuSetting.flag, envOr(cpuSetting, "100"), "default CPU per service, in MHz")
	memory := fs.String(memorySetting.flag, envOr(memorySetting, "256"), "default memory reserved per service, in MB")
	memoryMax := fs.String(memoryMaxSetting.flag, envOr(memoryMaxSetting, "1024"), "default memory a service may burst to while the node has it spare, in MB")
	namesImage := fs.String(namesImageSetting.flag, envOr(namesImageSetting, ""), "image of the sidecar that lets an app's services reach each other by name, pinned by digest; empty means the built-in busybox")
	backupImage := fs.String(backupImageSetting.flag, envOr(backupImageSetting, ""), "image that uploads and downloads backups (rclone), pinned by digest; empty means the built-in one")
	sqliteImage := fs.String(sqliteImageSetting.flag, envOr(sqliteImageSetting, ""), "image of the caravana-sqlite sidecar that makes and checks copies of a SQLite database (sqlite3), pinned by digest; empty means the built-in one")
	scannerImage := fs.String(scannerImageSetting.flag, envOr(scannerImageSetting, ""), "image of the vulnerability scanner (Grype) that scans deployed images, pinned by digest; empty means the built-in one")
	builderImage := fs.String(builderImageSetting.flag, envOr(builderImageSetting, ""), "image of the rootless BuildKit that builds a service's image from a Git repository, pinned by digest; empty means the built-in one")
	gitImage := fs.String(gitImageSetting.flag, envOr(gitImageSetting, ""), "image that clones a Git repository for a build, pinned by digest; empty means the built-in alpine/git")
	staticImage := fs.String(staticImageSetting.flag, envOr(staticImageSetting, ""), "image that serves an uploaded static site (Caddy), pinned by digest; empty means the built-in one")
	lingerImage := fs.String(lingerImageSetting.flag, envOr(lingerImageSetting, ""), "image whose busybox a schedule run copies in to keep the output of a command that ends at once, pinned by digest; empty means the built-in busybox (musl)")
	volumeTimeout := fs.String(volumeTimeoutSetting.flag, envOr(volumeTimeoutSetting, "30m"), "longest a volume backup or restore may take, as a duration such as 30m; the service stays stopped meanwhile")
	publicURL := fs.String(publicURLSetting.flag, envOr(publicURLSetting, ""), "the console's own address, such as https://caravana.example.com, used for links in notifications; empty means no links")
	resolveAfter := fs.String(resolveAfterSetting.flag, envOr(resolveAfterSetting, "5m"), "how long a problem must be gone before a notification says it is resolved, as a duration such as 5m; at least 10s")
	edgeAddress := fs.String(edgeAddressSetting.flag, envOr(edgeAddressSetting, "127.0.0.1:443"), "where Traefik's HTTPS entrypoint answers, host:port, for the domain certificate checks")
	dnsResolvers := fs.String(dnsResolversSetting.flag, envOr(dnsResolversSetting, ""), "the DNS resolvers the domain checks ask besides the system's: a comma list of ip[:port], or system for the system resolver only; empty means 1.1.1.1 and 8.8.8.8")
	acme := fs.String(acmeSetting.flag, envOr(acmeSetting, ""), "the certificate authority: production, staging or none; empty means not said")
	acmeEmail := fs.String(acmeEmailSetting.flag, envOr(acmeEmailSetting, ""), "the address given to the certificate authority; empty means not said")
	dockerRoot := fs.String(dockerRootSetting.flag, envOr(dockerRootSetting, "/var/lib/docker"), "the directory Docker keeps images and layers in (docker info's Docker Root Dir), an absolute path; Monitoring watches its disk")
	metricsURL := fs.String(metricsURLSetting.flag, envOr(metricsURLSetting, "http://127.0.0.1:8081/metrics"), "where Traefik serves its Prometheus numbers, an http:// URL on this machine's loopback; an empty flag value (-traefik-metrics-url=) turns the request numbers off")
	hostRoot := fs.String(hostRootSetting.flag, envOr(hostRootSetting, ""), "for development and tests: read the host's OS files (apt's history, the reboot marker) under this directory instead of /; the files are only read, never written; empty means /")
	templatesURL := fs.String(templatesURLSetting.flag, envOr(templatesURLSetting, ""), "for development and tests: the directory the template catalog check reads SHA256SUMS and catalog.json from, https:// or http:// on this machine's loopback; empty means the catalog repository's latest release")
	releaseURL := fs.String(releaseURLSetting.flag, envOr(releaseURLSetting, ""), "for development and tests: the address of the latest-release answer the release check asks, https:// or http:// on this machine's loopback; empty means GitHub's")
	updaterDir := fs.String(updaterDirSetting.flag, envOr(updaterDirSetting, DefaultUpdaterDir), "the directory the server's updater keeps its marker, status and logs in, an absolute path; Caravana only reads it")
	updates := fs.String(updatesSetting.flag, envOr(updatesSetting, ""), "who starts updates of Caravana: console (the default, an empty value is the same) lets the console, the API and the automatic setting start them; manual means they are made by running the installer on the server")
	webhookListen := fs.String(webhookListenSetting.flag, envOr(webhookListenSetting, ""), "optional webhook-only listener, host:port; empty means off")
	trustedProxies := fs.String(trustedProxiesSetting.flag, envOr(trustedProxiesSetting, ""), "comma-separated IPs or CIDRs of proxies whose X-Forwarded-* headers are trusted; empty means none")
	nomadAddr := fs.String(nomadAddrSetting.flag, envOr(nomadAddrSetting, "http://127.0.0.1:4646"), "Nomad HTTP API address; the token comes from "+nomadTokenEnv)
	if err := fs.Parse(args); err != nil {
		return Config{}, fmt.Errorf("command line: %w", err)
	}

	c := Config{
		Listen:        *listen,
		DataDir:       *dataDir,
		Settings:      nomadjob.Settings{Entrypoint: *entrypoint, CertResolver: *certResolver, NamesImage: *namesImage, BackupImage: *backupImage, SQLiteImage: *sqliteImage, ScannerImage: *scannerImage, BuilderImage: *builderImage, GitImage: *gitImage, StaticImage: *staticImage, LingerImage: *lingerImage},
		NomadAddr:     *nomadAddr,
		WebhookListen: *webhookListen,
		NomadToken:    Secret(getenv(nomadTokenEnv)),
	}

	var err error
	if c.Settings.DefaultCPUMHz, err = parseInt(cpuSetting, *cpu); err != nil {
		return Config{}, err
	}
	if c.Settings.DefaultMemoryMB, err = parseInt(memorySetting, *memory); err != nil {
		return Config{}, err
	}
	if c.Settings.DefaultMemoryMaxMB, err = parseInt(memoryMaxSetting, *memoryMax); err != nil {
		return Config{}, err
	}
	if c.VolumeBackupTimeout, err = time.ParseDuration(*volumeTimeout); err != nil || c.VolumeBackupTimeout < time.Minute {
		return Config{}, fmt.Errorf("%s: %q must be a duration of at least a minute, such as 30m", volumeTimeoutSetting, *volumeTimeout)
	}
	if c.NotifyResolveAfter, err = time.ParseDuration(*resolveAfter); err != nil || c.NotifyResolveAfter < 10*time.Second {
		return Config{}, fmt.Errorf("%s: %q must be a duration of at least 10 seconds, such as 5m", resolveAfterSetting, *resolveAfter)
	}
	if c.PublicURL, err = parsePublicURL(*publicURL); err != nil {
		return Config{}, fmt.Errorf("%s: %w", publicURLSetting, err)
	}
	if err := checkListen(*edgeAddress); err != nil {
		return Config{}, fmt.Errorf("%s: %w", edgeAddressSetting, err)
	}
	c.EdgeAddress = *edgeAddress
	if c.DNSResolvers, err = parseDNSResolvers(*dnsResolvers); err != nil {
		return Config{}, fmt.Errorf("%s: %w", dnsResolversSetting, err)
	}
	switch *acme {
	case "", "production", "staging", "none":
		c.ACME = *acme
	default:
		return Config{}, fmt.Errorf("%s: %q must be production, staging or none", acmeSetting, *acme)
	}
	c.ACMEEmail = strings.TrimSpace(*acmeEmail)
	if !path.IsAbs(*dockerRoot) {
		return Config{}, fmt.Errorf("%s: %q must be an absolute path, such as /var/lib/docker", dockerRootSetting, *dockerRoot)
	}
	c.DockerRoot = *dockerRoot
	if err := checkMetricsURL(*metricsURL); err != nil {
		return Config{}, fmt.Errorf("%s: %w", metricsURLSetting, err)
	}
	c.TraefikMetricsURL = *metricsURL
	c.HostRoot = strings.TrimSpace(*hostRoot)
	if c.HostRoot != "" && !path.IsAbs(c.HostRoot) {
		return Config{}, fmt.Errorf("%s: %q must be an absolute path, or empty for /", hostRootSetting, c.HostRoot)
	}
	c.ReleaseURL = strings.TrimSpace(*releaseURL)
	if err := checkReleaseURL(c.ReleaseURL); err != nil {
		return Config{}, fmt.Errorf("%s: %w", releaseURLSetting, err)
	}
	c.TemplatesURL = strings.TrimSpace(*templatesURL)
	if err := checkReleaseURL(c.TemplatesURL); err != nil {
		return Config{}, fmt.Errorf("%s: %w", templatesURLSetting, err)
	}
	if !path.IsAbs(*updaterDir) {
		return Config{}, fmt.Errorf("%s: %q must be an absolute path, such as %s", updaterDirSetting, *updaterDir, DefaultUpdaterDir)
	}
	c.UpdaterDir = *updaterDir
	switch *updates {
	case "", "console":
	case "manual":
		c.ManualUpdates = true
	default:
		return Config{}, fmt.Errorf("%s: %q must be console or manual", updatesSetting, *updates)
	}
	if err := checkListen(c.Listen); err != nil {
		return Config{}, fmt.Errorf("%s: %w", listenSetting, err)
	}
	if c.WebhookListen != "" {
		if err := checkListen(c.WebhookListen); err != nil {
			return Config{}, fmt.Errorf("%s: %w", webhookListenSetting, err)
		}
		if c.WebhookListen == c.Listen {
			return Config{}, fmt.Errorf("%s: %q is also the main listen address; use another port", webhookListenSetting, c.WebhookListen)
		}
	}
	if c.TrustedProxies, err = httpx.ParseProxies(*trustedProxies); err != nil {
		return Config{}, fmt.Errorf("%s: %w", trustedProxiesSetting, err)
	}
	if c.DataDir == "" {
		return Config{}, fmt.Errorf("%s: is required", dataDirSetting)
	}
	if err := checkNomadAddr(c.NomadAddr); err != nil {
		return Config{}, fmt.Errorf("%s: %w", nomadAddrSetting, err)
	}
	if err := c.Settings.Validate(); err != nil {
		var fe *app.FieldError
		if errors.As(err, &fe) {
			if s, ok := translatorSettings[fe.Field]; ok {
				return Config{}, fmt.Errorf("%s: %s", s, fe.Message)
			}
		}
		return Config{}, err
	}
	return c, nil
}

func parseInt(s setting, v string) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %q is not a whole number", s, v)
	}
	return n, nil
}

func checkListen(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%q is not host:port", addr)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("port %q must be between 1 and 65535", port)
	}
	return nil
}

// parsePublicURL checks the console's address and drops its trailing slashes,
// so a link is the address plus "/apps/..." whichever way the owner wrote it.
// Empty is fine: it means no links.
func parsePublicURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q must be an http:// or https:// URL with a host and no query, e.g. https://caravana.example.com", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}

// checkMetricsURL accepts an http:// URL whose host is this machine's loopback
// (an address in 127.0.0.0/8 or ::1, or "localhost"), or nothing at all. Traefik's
// numbers are served next to its unauthenticated dashboard, so Caravana only
// reads them where nobody else can.
func checkMetricsURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%q must be an http:// URL with a host and no query, e.g. http://127.0.0.1:8081/metrics", raw)
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); host != "localhost" && (err != nil || !ip.IsLoopback()) {
		return fmt.Errorf("%q must point at this machine's loopback (127.0.0.1, ::1 or localhost), not %q", raw, host)
	}
	return nil
}

// checkReleaseURL accepts nothing (GitHub's own address), an https:// URL, or an http:// URL whose
// host is this machine's loopback, as for a fake release server in the lab. The URL is asked with
// Caravana's own User-Agent and nothing else, so it carries no user name or password.
func checkReleaseURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%q must be an https:// URL (or http:// on this machine's loopback) with a host and no query", raw)
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		if ip, err := netip.ParseAddr(host); host != "localhost" && (err != nil || !ip.IsLoopback()) {
			return fmt.Errorf("%q: http:// is only accepted for this machine's loopback (127.0.0.1, ::1 or localhost), not %q; use https://", raw, host)
		}
	}
	return nil
}

// parseDNSResolvers reads CARAVANA_DNS_RESOLVERS: empty gives edge.PublicResolvers, "system" gives
// none, and a comma list of ip[:port] gives those, port 53 when it is not
// said. An IPv6 address with a port is written in brackets, [2001:db8::53]:53.
func parseDNSResolvers(raw string) ([]netip.AddrPort, error) {
	raw = strings.TrimSpace(raw)
	switch raw {
	case "":
		return edge.PublicResolvers(), nil
	case "system":
		return []netip.AddrPort{}, nil
	}
	var servers []netip.AddrPort
	for item := range strings.SplitSeq(raw, ",") {
		item = strings.TrimSpace(item)
		server, err := netip.ParseAddrPort(item)
		if err != nil {
			addr, aerr := netip.ParseAddr(item)
			if aerr != nil {
				return nil, fmt.Errorf("%q must be system, or a comma list of resolver addresses as ip or ip:port, such as 10.0.0.53 or 10.0.0.53:53", item)
			}
			server = netip.AddrPortFrom(addr, 53)
		}
		if server.Port() == 0 {
			return nil, fmt.Errorf("%q: the port must be between 1 and 65535", item)
		}
		if !slices.Contains(servers, server) { // a server named twice is asked once
			servers = append(servers, server)
		}
	}
	return servers, nil
}

func checkNomadAddr(addr string) error {
	u, err := url.Parse(addr)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%q must be an http:// or https:// URL with a host, e.g. http://127.0.0.1:4646", addr)
	}
	return nil
}
