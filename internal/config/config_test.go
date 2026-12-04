package config

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/httpx"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// env returns a getenv function backed by a map, so tests never read the
// real environment.
func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestLoad(t *testing.T) {
	defaults := Config{
		Listen:  "127.0.0.1:7070",
		DataDir: "data",
		Settings: nomadjob.Settings{
			Entrypoint:         "websecure",
			CertResolver:       "",
			DefaultCPUMHz:      100,
			DefaultMemoryMB:    256,
			DefaultMemoryMaxMB: 1024,
		},
		NomadAddr:           "http://127.0.0.1:4646",
		VolumeBackupTimeout: 30 * time.Minute,
		NotifyResolveAfter:  5 * time.Minute,
		EdgeAddress:         "127.0.0.1:443",
		DNSResolvers:        edge.PublicResolvers(),
		DockerRoot:          "/var/lib/docker",
		TraefikMetricsURL:   "http://127.0.0.1:8081/metrics",
		UpdaterDir:          "/var/lib/caravana-update",
	}

	tests := []struct {
		name    string
		args    []string
		env     map[string]string
		want    func(c *Config) // changes from defaults; nil means defaults
		wantErr []string        // substrings the error must contain; nil means success
	}{
		{name: "defaults"},
		{
			name: "env sets every field",
			env: map[string]string{
				"CARAVANA_LISTEN":                "127.0.0.1:9000",
				"CARAVANA_DATA_DIR":              "/var/lib/caravana",
				"CARAVANA_TRAEFIK_ENTRYPOINT":    "https",
				"CARAVANA_CERT_RESOLVER":         "letsencrypt",
				"CARAVANA_DEFAULT_CPU_MHZ":       "250",
				"CARAVANA_DEFAULT_MEMORY_MB":     "128",
				"CARAVANA_DEFAULT_MEMORY_MAX_MB": "512",
			},
			want: func(c *Config) {
				c.Listen = "127.0.0.1:9000"
				c.DataDir = "/var/lib/caravana"
				c.Settings = nomadjob.Settings{Entrypoint: "https", CertResolver: "letsencrypt", DefaultCPUMHz: 250, DefaultMemoryMB: 128, DefaultMemoryMaxMB: 512}
			},
		},
		{
			name: "flag beats env",
			args: []string{"-listen", "127.0.0.1:9100", "-default-memory-mb", "256"},
			env:  map[string]string{"CARAVANA_LISTEN": "127.0.0.1:9000", "CARAVANA_DEFAULT_MEMORY_MB": "128"},
			want: func(c *Config) {
				c.Listen = "127.0.0.1:9100"
				c.Settings.DefaultMemoryMB = 256
			},
		},
		{name: "listen not host:port", args: []string{"-listen", "nope"}, wantErr: []string{"CARAVANA_LISTEN", "-listen"}},
		{name: "listen port zero", args: []string{"-listen", "127.0.0.1:0"}, wantErr: []string{"CARAVANA_LISTEN", "-listen"}},
		{name: "listen port too high", args: []string{"-listen", "127.0.0.1:99999"}, wantErr: []string{"CARAVANA_LISTEN", "-listen"}},
		{name: "data dir empty", args: []string{"-data-dir", ""}, wantErr: []string{"CARAVANA_DATA_DIR", "-data-dir"}},
		{name: "cpu not a number", env: map[string]string{"CARAVANA_DEFAULT_CPU_MHZ": "abc"}, wantErr: []string{"CARAVANA_DEFAULT_CPU_MHZ", "-default-cpu-mhz"}},
		{name: "memory negative", env: map[string]string{"CARAVANA_DEFAULT_MEMORY_MB": "-5"}, wantErr: []string{"CARAVANA_DEFAULT_MEMORY_MB", "-default-memory-mb"}},
		{name: "memory ceiling below the reservation", env: map[string]string{"CARAVANA_DEFAULT_MEMORY_MAX_MB": "128"}, wantErr: []string{"CARAVANA_DEFAULT_MEMORY_MAX_MB", "-default-memory-max-mb"}},
		{name: "entrypoint list", env: map[string]string{"CARAVANA_TRAEFIK_ENTRYPOINT": "a,b"}, wantErr: []string{"CARAVANA_TRAEFIK_ENTRYPOINT", "-traefik-entrypoint"}},
		{name: "cert resolver with space", env: map[string]string{"CARAVANA_CERT_RESOLVER": "le tls"}, wantErr: []string{"CARAVANA_CERT_RESOLVER", "-cert-resolver"}},
		{name: "unknown flag", args: []string{"-nope"}, wantErr: []string{"-nope"}},

		{
			name: "nomad from env",
			env:  map[string]string{"NOMAD_ADDR": "https://nomad.example:4646", "NOMAD_TOKEN": "tok"},
			want: func(c *Config) {
				c.NomadAddr = "https://nomad.example:4646"
				c.NomadToken = "tok"
			},
		},
		{
			name: "nomad addr flag beats env",
			args: []string{"-nomad-addr", "http://10.0.0.5:4646"},
			env:  map[string]string{"NOMAD_ADDR": "http://127.0.0.1:1"},
			want: func(c *Config) { c.NomadAddr = "http://10.0.0.5:4646" },
		},
		{name: "webhook listener from env", env: map[string]string{"CARAVANA_WEBHOOK_LISTEN": "0.0.0.0:7071"},
			want: func(c *Config) { c.WebhookListen = "0.0.0.0:7071" }},
		{name: "webhook listener flag beats env", args: []string{"-webhook-listen", "127.0.0.1:7072"},
			env: map[string]string{"CARAVANA_WEBHOOK_LISTEN": "127.0.0.1:7071"}, want: func(c *Config) { c.WebhookListen = "127.0.0.1:7072" }},
		{name: "webhook listener invalid", args: []string{"-webhook-listen", "nope"}, wantErr: []string{"CARAVANA_WEBHOOK_LISTEN", "-webhook-listen"}},
		{name: "webhook listener same as main", args: []string{"-webhook-listen", "127.0.0.1:7070"}, wantErr: []string{"CARAVANA_WEBHOOK_LISTEN", "main listen address"}},
		{name: "trusted proxies from env", env: map[string]string{"CARAVANA_TRUSTED_PROXIES": "10.0.0.5, 172.18.0.0/16"},
			want: func(c *Config) {
				c.TrustedProxies = httpx.Proxies{netip.MustParsePrefix("10.0.0.5/32"), netip.MustParsePrefix("172.18.0.0/16")}
			}},
		{name: "trusted proxies flag beats env", args: []string{"-trusted-proxies", "::1"},
			env:  map[string]string{"CARAVANA_TRUSTED_PROXIES": "10.0.0.5"},
			want: func(c *Config) { c.TrustedProxies = httpx.Proxies{netip.MustParsePrefix("::1/128")} }},
		{name: "trusted proxies bad entry", env: map[string]string{"CARAVANA_TRUSTED_PROXIES": "10.0.0.5,traefik"},
			wantErr: []string{"CARAVANA_TRUSTED_PROXIES / -trusted-proxies", `"traefik"`}},
		{name: "names image pinned", env: map[string]string{"CARAVANA_NAMES_IMAGE": "ghcr.io/acme/busybox@sha256:" + strings.Repeat("a", 64)},
			want: func(c *Config) { c.Settings.NamesImage = "ghcr.io/acme/busybox@sha256:" + strings.Repeat("a", 64) }},
		{name: "names image with a tag", args: []string{"-names-image", "busybox:1.37"}, wantErr: []string{"CARAVANA_NAMES_IMAGE / -names-image", "pinned by digest"}},
		{name: "sqlite image pinned", env: map[string]string{"CARAVANA_SQLITE_IMAGE": "ghcr.io/acme/sqlite@sha256:" + strings.Repeat("b", 64)},
			want: func(c *Config) { c.Settings.SQLiteImage = "ghcr.io/acme/sqlite@sha256:" + strings.Repeat("b", 64) }},
		{name: "sqlite image flag beats env", args: []string{"-sqlite-image", "ghcr.io/acme/sqlite@sha256:" + strings.Repeat("c", 64)},
			env:  map[string]string{"CARAVANA_SQLITE_IMAGE": "ghcr.io/acme/sqlite@sha256:" + strings.Repeat("b", 64)},
			want: func(c *Config) { c.Settings.SQLiteImage = "ghcr.io/acme/sqlite@sha256:" + strings.Repeat("c", 64) }},
		{name: "sqlite image with a tag", args: []string{"-sqlite-image", "alpine/sqlite:latest"}, wantErr: []string{"CARAVANA_SQLITE_IMAGE / -sqlite-image", "pinned by digest"}},
		{name: "scanner image pinned", env: map[string]string{"CARAVANA_SCANNER_IMAGE": "ghcr.io/acme/grype@sha256:" + strings.Repeat("d", 64)},
			want: func(c *Config) { c.Settings.ScannerImage = "ghcr.io/acme/grype@sha256:" + strings.Repeat("d", 64) }},
		{name: "scanner image flag beats env", args: []string{"-scanner-image", "ghcr.io/acme/grype@sha256:" + strings.Repeat("e", 64)},
			env:  map[string]string{"CARAVANA_SCANNER_IMAGE": "ghcr.io/acme/grype@sha256:" + strings.Repeat("d", 64)},
			want: func(c *Config) { c.Settings.ScannerImage = "ghcr.io/acme/grype@sha256:" + strings.Repeat("e", 64) }},
		{name: "scanner image with a tag", args: []string{"-scanner-image", "anchore/grype:v0.117.0"}, wantErr: []string{"CARAVANA_SCANNER_IMAGE / -scanner-image", "pinned by digest"}},
		{name: "builder image pinned", env: map[string]string{"CARAVANA_BUILDER_IMAGE": "moby/buildkit:v0.26.2-rootless@sha256:" + strings.Repeat("a", 64)},
			want: func(c *Config) {
				c.Settings.BuilderImage = "moby/buildkit:v0.26.2-rootless@sha256:" + strings.Repeat("a", 64)
			}},
		{name: "git image flag beats env", args: []string{"-git-image", "alpine/git@sha256:" + strings.Repeat("b", 64)},
			env:  map[string]string{"CARAVANA_GIT_IMAGE": "alpine/git@sha256:" + strings.Repeat("c", 64)},
			want: func(c *Config) { c.Settings.GitImage = "alpine/git@sha256:" + strings.Repeat("b", 64) }},
		{name: "builder image with only a tag", args: []string{"-builder-image", "moby/buildkit:v0.26.2-rootless"}, wantErr: []string{"CARAVANA_BUILDER_IMAGE / -builder-image", "pinned by digest"}},
		{name: "git image with only a tag", env: map[string]string{"CARAVANA_GIT_IMAGE": "alpine/git:latest"}, wantErr: []string{"CARAVANA_GIT_IMAGE / -git-image", "pinned by digest"}},
		{name: "static image pinned", env: map[string]string{"CARAVANA_STATIC_IMAGE": "caddy@sha256:" + strings.Repeat("a", 64)},
			want: func(c *Config) { c.Settings.StaticImage = "caddy@sha256:" + strings.Repeat("a", 64) }},
		{name: "static image flag beats env", args: []string{"-static-image", "caddy@sha256:" + strings.Repeat("b", 64)},
			env:  map[string]string{"CARAVANA_STATIC_IMAGE": "caddy@sha256:" + strings.Repeat("c", 64)},
			want: func(c *Config) { c.Settings.StaticImage = "caddy@sha256:" + strings.Repeat("b", 64) }},
		{name: "static image with only a tag", args: []string{"-static-image", "caddy:2.11-alpine"}, wantErr: []string{"CARAVANA_STATIC_IMAGE / -static-image", "pinned by digest"}},
		{name: "linger image pinned", env: map[string]string{"CARAVANA_LINGER_IMAGE": "busybox@sha256:" + strings.Repeat("a", 64)},
			want: func(c *Config) { c.Settings.LingerImage = "busybox@sha256:" + strings.Repeat("a", 64) }},
		{name: "linger image with only a tag", args: []string{"-linger-image", "busybox:1.37-musl"}, wantErr: []string{"CARAVANA_LINGER_IMAGE / -linger-image", "pinned by digest"}},
		{name: "volume backup timeout from env", env: map[string]string{"CARAVANA_VOLUME_BACKUP_TIMEOUT": "2h"},
			want: func(c *Config) { c.VolumeBackupTimeout = 2 * time.Hour }},
		{name: "volume backup timeout flag beats env", args: []string{"-volume-backup-timeout", "45m"},
			env: map[string]string{"CARAVANA_VOLUME_BACKUP_TIMEOUT": "2h"}, want: func(c *Config) { c.VolumeBackupTimeout = 45 * time.Minute }},
		{name: "volume backup timeout not a duration", env: map[string]string{"CARAVANA_VOLUME_BACKUP_TIMEOUT": "30"},
			wantErr: []string{"CARAVANA_VOLUME_BACKUP_TIMEOUT / -volume-backup-timeout", `"30"`}},
		{name: "volume backup timeout under a minute", args: []string{"-volume-backup-timeout", "10s"},
			wantErr: []string{"CARAVANA_VOLUME_BACKUP_TIMEOUT", "at least a minute"}},
		{name: "edge address from env", env: map[string]string{"CARAVANA_EDGE_ADDRESS": "10.0.0.5:8443"},
			want: func(c *Config) { c.EdgeAddress = "10.0.0.5:8443" }},
		{name: "edge address flag beats env", args: []string{"-edge-address", "127.0.0.1:8443"},
			env: map[string]string{"CARAVANA_EDGE_ADDRESS": "10.0.0.5:443"}, want: func(c *Config) { c.EdgeAddress = "127.0.0.1:8443" }},
		{name: "edge address without a port", env: map[string]string{"CARAVANA_EDGE_ADDRESS": "10.0.0.5"},
			wantErr: []string{"CARAVANA_EDGE_ADDRESS / -edge-address", `"10.0.0.5"`}},
		{name: "dns resolvers system only", env: map[string]string{"CARAVANA_DNS_RESOLVERS": "system"},
			want: func(c *Config) { c.DNSResolvers = []netip.AddrPort{} }},
		{name: "dns resolvers listed, port 53 unless said", env: map[string]string{"CARAVANA_DNS_RESOLVERS": " 10.0.0.53, 10.0.0.54:5353,2001:db8::53,[2001:db8::54]:53 "},
			want: func(c *Config) {
				c.DNSResolvers = []netip.AddrPort{
					netip.MustParseAddrPort("10.0.0.53:53"), netip.MustParseAddrPort("10.0.0.54:5353"),
					netip.MustParseAddrPort("[2001:db8::53]:53"), netip.MustParseAddrPort("[2001:db8::54]:53"),
				}
			}},
		{name: "dns resolvers a server named twice is asked once", env: map[string]string{"CARAVANA_DNS_RESOLVERS": "10.0.0.53,10.0.0.53:53"},
			want: func(c *Config) { c.DNSResolvers = []netip.AddrPort{netip.MustParseAddrPort("10.0.0.53:53")} }},
		{name: "dns resolvers flag beats env", args: []string{"-dns-resolvers", "system"},
			env: map[string]string{"CARAVANA_DNS_RESOLVERS": "10.0.0.53"}, want: func(c *Config) { c.DNSResolvers = []netip.AddrPort{} }},
		{name: "dns resolvers empty flag keeps the public ones", args: []string{"-dns-resolvers="}},
		{name: "dns resolvers a host name", env: map[string]string{"CARAVANA_DNS_RESOLVERS": "dns.example.com"},
			wantErr: []string{"CARAVANA_DNS_RESOLVERS / -dns-resolvers", `"dns.example.com"`}},
		{name: "dns resolvers system in a list", env: map[string]string{"CARAVANA_DNS_RESOLVERS": "system,10.0.0.53"},
			wantErr: []string{"CARAVANA_DNS_RESOLVERS", `"system"`}},
		{name: "dns resolvers an empty item", env: map[string]string{"CARAVANA_DNS_RESOLVERS": "10.0.0.53,,10.0.0.54"},
			wantErr: []string{"CARAVANA_DNS_RESOLVERS", `""`}},
		{name: "dns resolvers port zero", env: map[string]string{"CARAVANA_DNS_RESOLVERS": "10.0.0.53:0"},
			wantErr: []string{"CARAVANA_DNS_RESOLVERS", "between 1 and 65535"}},
		{name: "docker root from env", env: map[string]string{"CARAVANA_DOCKER_ROOT": "/mnt/data/docker"},
			want: func(c *Config) { c.DockerRoot = "/mnt/data/docker" }},
		{name: "docker root flag beats env", args: []string{"-docker-root", "/srv/docker"},
			env: map[string]string{"CARAVANA_DOCKER_ROOT": "/mnt/data/docker"}, want: func(c *Config) { c.DockerRoot = "/srv/docker" }},
		{name: "docker root relative", env: map[string]string{"CARAVANA_DOCKER_ROOT": "var/lib/docker"},
			wantErr: []string{"CARAVANA_DOCKER_ROOT / -docker-root", `"var/lib/docker"`, "absolute"}},
		{name: "host root empty is the host's own", env: map[string]string{"CARAVANA_HOST_ROOT": ""}},
		{name: "host root from env", env: map[string]string{"CARAVANA_HOST_ROOT": "/tmp/fixture"},
			want: func(c *Config) { c.HostRoot = "/tmp/fixture" }},
		{name: "host root flag beats env", args: []string{"-host-root", "/srv/host"},
			env: map[string]string{"CARAVANA_HOST_ROOT": "/tmp/fixture"}, want: func(c *Config) { c.HostRoot = "/srv/host" }},
		{name: "host root relative", env: map[string]string{"CARAVANA_HOST_ROOT": "fixture"},
			wantErr: []string{"CARAVANA_HOST_ROOT / -host-root", `"fixture"`, "absolute"}},
		{name: "release URL empty keeps GitHub's", env: map[string]string{"CARAVANA_RELEASE_URL": ""}},
		{name: "release URL over https", env: map[string]string{"CARAVANA_RELEASE_URL": "https://releases.example.com/latest"},
			want: func(c *Config) { c.ReleaseURL = "https://releases.example.com/latest" }},
		{name: "release URL on loopback over http", args: []string{"-release-url", "http://127.0.0.1:8099/repos/x/releases/latest"},
			want: func(c *Config) { c.ReleaseURL = "http://127.0.0.1:8099/repos/x/releases/latest" }},
		{name: "release URL on localhost over http", env: map[string]string{"CARAVANA_RELEASE_URL": "http://localhost:8099/latest"},
			want: func(c *Config) { c.ReleaseURL = "http://localhost:8099/latest" }},
		{name: "release URL flag beats env", args: []string{"-release-url", "https://a.example.com/x"},
			env:  map[string]string{"CARAVANA_RELEASE_URL": "https://b.example.com/x"},
			want: func(c *Config) { c.ReleaseURL = "https://a.example.com/x" }},
		{name: "release URL over http to another machine", env: map[string]string{"CARAVANA_RELEASE_URL": "http://10.0.0.5/latest"},
			wantErr: []string{"CARAVANA_RELEASE_URL / -release-url", "loopback", `"10.0.0.5"`}},
		{name: "release URL without a scheme", args: []string{"-release-url", "releases.example.com/latest"},
			wantErr: []string{"CARAVANA_RELEASE_URL", "https://"}},
		{name: "release URL with a password", args: []string{"-release-url", "https://a:b@releases.example.com/latest"},
			wantErr: []string{"CARAVANA_RELEASE_URL"}},
		{name: "templates URL empty keeps the repository's", env: map[string]string{"CARAVANA_TEMPLATES_URL": ""}},
		{name: "templates URL over https", env: map[string]string{"CARAVANA_TEMPLATES_URL": "https://catalog.example.com/latest/download/"},
			want: func(c *Config) { c.TemplatesURL = "https://catalog.example.com/latest/download/" }},
		{name: "templates URL on loopback over http", args: []string{"-templates-url", "http://127.0.0.1:8099/catalog"},
			want: func(c *Config) { c.TemplatesURL = "http://127.0.0.1:8099/catalog" }},
		{name: "templates URL flag beats env", args: []string{"-templates-url", "https://a.example.com/x"},
			env:  map[string]string{"CARAVANA_TEMPLATES_URL": "https://b.example.com/x"},
			want: func(c *Config) { c.TemplatesURL = "https://a.example.com/x" }},
		{name: "templates URL over http to another machine", env: map[string]string{"CARAVANA_TEMPLATES_URL": "http://10.0.0.5/catalog"},
			wantErr: []string{"CARAVANA_TEMPLATES_URL / -templates-url", "loopback", `"10.0.0.5"`}},
		{name: "templates URL without a scheme", args: []string{"-templates-url", "catalog.example.com"},
			wantErr: []string{"CARAVANA_TEMPLATES_URL", "https://"}},
		{name: "templates URL with a password", args: []string{"-templates-url", "https://a:b@catalog.example.com/x"},
			wantErr: []string{"CARAVANA_TEMPLATES_URL"}},
		{name: "updater dir from env", env: map[string]string{"CARAVANA_UPDATER_DIR": "/tmp/updater"},
			want: func(c *Config) { c.UpdaterDir = "/tmp/updater" }},
		{name: "updater dir flag beats env", args: []string{"-updater-dir", "/srv/updater"},
			env: map[string]string{"CARAVANA_UPDATER_DIR": "/tmp/updater"}, want: func(c *Config) { c.UpdaterDir = "/srv/updater" }},
		{name: "updater dir relative", env: map[string]string{"CARAVANA_UPDATER_DIR": "updater"},
			wantErr: []string{"CARAVANA_UPDATER_DIR / -updater-dir", `"updater"`, "absolute"}},
		{name: "updates console is the default", env: map[string]string{"CARAVANA_UPDATES": "console"}},
		{name: "updates empty is the default", env: map[string]string{"CARAVANA_UPDATES": ""}},
		{name: "updates manual from env", env: map[string]string{"CARAVANA_UPDATES": "manual"},
			want: func(c *Config) { c.ManualUpdates = true }},
		{name: "updates flag beats env", args: []string{"-updates", "console"},
			env: map[string]string{"CARAVANA_UPDATES": "manual"}},
		{name: "updates manual by flag", args: []string{"-updates=manual"},
			want: func(c *Config) { c.ManualUpdates = true }},
		{name: "updates unknown value", env: map[string]string{"CARAVANA_UPDATES": "never"},
			wantErr: []string{"CARAVANA_UPDATES / -updates", `"never"`, "console or manual"}},
		{name: "docker root empty by flag", args: []string{"-docker-root="},
			wantErr: []string{"CARAVANA_DOCKER_ROOT / -docker-root", "absolute"}},
		{name: "traefik metrics URL from env", env: map[string]string{"CARAVANA_TRAEFIK_METRICS_URL": "http://127.0.0.1:8088/metrics"},
			want: func(c *Config) { c.TraefikMetricsURL = "http://127.0.0.1:8088/metrics" }},
		{name: "traefik metrics URL on localhost", args: []string{"-traefik-metrics-url", "http://localhost:8081/metrics"},
			want: func(c *Config) { c.TraefikMetricsURL = "http://localhost:8081/metrics" }},
		{name: "traefik metrics URL on the IPv6 loopback", args: []string{"-traefik-metrics-url", "http://[::1]:8081/metrics"},
			want: func(c *Config) { c.TraefikMetricsURL = "http://[::1]:8081/metrics" }},
		{name: "traefik metrics URL on another 127 address", args: []string{"-traefik-metrics-url", "http://127.0.0.2:8081/metrics"},
			want: func(c *Config) { c.TraefikMetricsURL = "http://127.0.0.2:8081/metrics" }},
		{name: "traefik metrics URL flag beats env", args: []string{"-traefik-metrics-url", "http://127.0.0.1:9/metrics"},
			env:  map[string]string{"CARAVANA_TRAEFIK_METRICS_URL": "http://127.0.0.1:8/metrics"},
			want: func(c *Config) { c.TraefikMetricsURL = "http://127.0.0.1:9/metrics" }},
		{name: "traefik metrics URL empty by flag turns them off", args: []string{"-traefik-metrics-url="},
			want: func(c *Config) { c.TraefikMetricsURL = "" }},
		{name: "traefik metrics URL on another machine", env: map[string]string{"CARAVANA_TRAEFIK_METRICS_URL": "http://10.0.0.5:8081/metrics"},
			wantErr: []string{"CARAVANA_TRAEFIK_METRICS_URL / -traefik-metrics-url", "loopback", `"10.0.0.5"`}},
		{name: "traefik metrics URL on a name", args: []string{"-traefik-metrics-url", "http://traefik.example.com/metrics"},
			wantErr: []string{"CARAVANA_TRAEFIK_METRICS_URL", "loopback"}},
		{name: "traefik metrics URL over https", args: []string{"-traefik-metrics-url", "https://127.0.0.1:8081/metrics"},
			wantErr: []string{"CARAVANA_TRAEFIK_METRICS_URL", "http://"}},
		{name: "traefik metrics URL without a scheme", env: map[string]string{"CARAVANA_TRAEFIK_METRICS_URL": "127.0.0.1:8081/metrics"},
			wantErr: []string{"CARAVANA_TRAEFIK_METRICS_URL", "http://"}},
		{name: "traefik metrics URL with a password", args: []string{"-traefik-metrics-url", "http://a:b@127.0.0.1:8081/metrics"},
			wantErr: []string{"CARAVANA_TRAEFIK_METRICS_URL"}},
		{name: "acme and email from env", env: map[string]string{"CARAVANA_ACME": "staging", "CARAVANA_ACME_EMAIL": " me@example.com "},
			want: func(c *Config) { c.ACME = "staging"; c.ACMEEmail = "me@example.com" }},
		{name: "acme flag beats env", args: []string{"-acme", "none"}, env: map[string]string{"CARAVANA_ACME": "production"},
			want: func(c *Config) { c.ACME = "none" }},
		{name: "acme production", args: []string{"-acme", "production"}, want: func(c *Config) { c.ACME = "production" }},
		{name: "acme unknown", env: map[string]string{"CARAVANA_ACME": "yes"},
			wantErr: []string{"CARAVANA_ACME / -acme", `"yes"`, "production, staging or none"}},
		{name: "public URL from env", env: map[string]string{"CARAVANA_PUBLIC_URL": "https://caravana.example.com"},
			want: func(c *Config) { c.PublicURL = "https://caravana.example.com" }},
		{name: "public URL loses its trailing slash", args: []string{"-public-url", "https://caravana.example.com//"},
			want: func(c *Config) { c.PublicURL = "https://caravana.example.com" }},
		{name: "public URL keeps a path and a port", args: []string{"-public-url", "http://10.0.0.5:7070/caravana/"},
			want: func(c *Config) { c.PublicURL = "http://10.0.0.5:7070/caravana" }},
		{name: "public URL flag beats env", args: []string{"-public-url", "https://b.example.com"},
			env: map[string]string{"CARAVANA_PUBLIC_URL": "https://a.example.com"}, want: func(c *Config) { c.PublicURL = "https://b.example.com" }},
		{name: "public URL without a scheme", env: map[string]string{"CARAVANA_PUBLIC_URL": "caravana.example.com"},
			wantErr: []string{"CARAVANA_PUBLIC_URL / -public-url", `"caravana.example.com"`}},
		{name: "public URL ftp", args: []string{"-public-url", "ftp://caravana.example.com"}, wantErr: []string{"CARAVANA_PUBLIC_URL"}},
		{name: "public URL without a host", args: []string{"-public-url", "https://"}, wantErr: []string{"CARAVANA_PUBLIC_URL"}},
		{name: "public URL with a query", args: []string{"-public-url", "https://caravana.example.com/?a=b"}, wantErr: []string{"CARAVANA_PUBLIC_URL"}},
		{name: "notify resolve-after from env", env: map[string]string{"CARAVANA_NOTIFY_RESOLVE_AFTER": "10s"},
			want: func(c *Config) { c.NotifyResolveAfter = 10 * time.Second }},
		{name: "notify resolve-after flag beats env", args: []string{"-notify-resolve-after", "1h"},
			env: map[string]string{"CARAVANA_NOTIFY_RESOLVE_AFTER": "10s"}, want: func(c *Config) { c.NotifyResolveAfter = time.Hour }},
		{name: "notify resolve-after not a duration", env: map[string]string{"CARAVANA_NOTIFY_RESOLVE_AFTER": "5"},
			wantErr: []string{"CARAVANA_NOTIFY_RESOLVE_AFTER / -notify-resolve-after", `"5"`}},
		{name: "notify resolve-after under 10 seconds", args: []string{"-notify-resolve-after", "9s"},
			wantErr: []string{"CARAVANA_NOTIFY_RESOLVE_AFTER", "at least 10 seconds"}},
		{name: "no token flag", args: []string{"-nomad-token", "x"}, wantErr: []string{"-nomad-token"}},
		{name: "nomad addr without scheme", env: map[string]string{"NOMAD_ADDR": "127.0.0.1:4646"}, wantErr: []string{"NOMAD_ADDR", "-nomad-addr"}},
		{name: "nomad addr ftp", args: []string{"-nomad-addr", "ftp://x"}, wantErr: []string{"NOMAD_ADDR", "-nomad-addr"}},
		{name: "nomad addr without host", args: []string{"-nomad-addr", "http://"}, wantErr: []string{"NOMAD_ADDR", "-nomad-addr"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Load(tc.args, env(tc.env))
			if tc.wantErr != nil {
				if err == nil {
					t.Fatalf("Load() = %+v, want an error", got)
				}
				for _, s := range tc.wantErr {
					if !strings.Contains(err.Error(), s) {
						t.Errorf("error %q does not mention %q", err, s)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			want := defaults
			if tc.want != nil {
				tc.want(&want)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Load() = %+v, want %+v", got, want)
			}
		})
	}
}

// TestTokenNeverPrints formats and logs a config every usual way and checks
// the token appears in none of them (spec FR-021, SC-009).
func TestTokenNeverPrints(t *testing.T) {
	const token = "s3cr3t-token"
	c, err := Load(nil, env(map[string]string{"NOMAD_TOKEN": token}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.NomadToken.Reveal() != token {
		t.Fatalf("Reveal() = %q, want the token", c.NomadToken.Reveal())
	}

	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	log.Info("config", "config", c, "token", c.NomadToken)
	log.Info("config", slog.Any("config", c))

	outputs := []string{
		fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c),
		fmt.Sprint(c.NomadToken), fmt.Sprintf("%s %q", c.NomadToken, c.NomadToken),
		logs.String(),
	}
	for _, out := range outputs {
		if strings.Contains(out, token) {
			t.Errorf("token printed: %s", out)
		}
	}
}
