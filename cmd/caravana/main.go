// Command caravana is the Caravana control plane: HTTP API, web UI and deploy engine.
//
// main only wires things together: config, store, the deploy engine and the
// HTTP server. Behavior lives in the internal packages.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cosmic-chimps/caravana/internal/api"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/cli"
	"github.com/cosmic-chimps/caravana/internal/config"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/dns"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/hostos"
	"github.com/cosmic-chimps/caravana/internal/httpx"
	"github.com/cosmic-chimps/caravana/internal/registry"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/ui"
)

// version is this build's version. Releases set it with
// -ldflags "-X main.version=<version>" (tools/release.sh); a plain go build
// says "dev".
var version = "dev"

// rootUsage is `caravana help`: the commands. With none of them, caravana runs the control plane,
// and its own flags are the ones of internal/config (CARAVANA_* settings).
const rootUsage = `usage: caravana [flags]                 run the control plane (settings: CARAVANA_* and flags)
       caravana <command> [args]

commands:
  admin     the owner's CLI on the host: the admin, API tokens (caravana admin --help)
  node      the root agent on every server: join, sync, up (caravana node --help)
  server    register this machine as the cluster's first server (caravana server --help)
  mcp       a Model Context Protocol server for coding agents (caravana mcp --help)
  template  check and bundle an app template catalog (caravana template --help)
  version   print this build's version
  help      print this text

remote commands, for CI and scripts: they call the API with a token (docs/cli.md)
  apps      list the apps and their state
  app       show one app
  deploy    deploy new images, a Compose file or a static site (--wait for the result)
  redeploy  deploy the app again, or an earlier version of it
  wait      wait for a deployment to end
  logs      read or follow an app's output
  promote   deploy an app's newest version into another environment
  status    what needs you
`

// shutdownTimeout is how long in-flight requests get to finish on SIGINT or SIGTERM. Streams are ended first, so
// only real requests wait: a Run a command request is stopped before its handler returns, and its command's stop
// has its own budget (deploy.DefaultStopWait); a Delete past the app's lock runs on its own context, whatever
// its client does, within service.DeleteBudget plus its copies' stop time (at most deploy.MaxVolumeStopWait) and
// service.DeleteCleanupBudget. Shutdown must wait for the longer of the two (45 s and 55 s) and 10 s more. The
// delete's lock wait is left out on purpose: stopping cancels every request's context (the servers' base context,
// streamContext), which ends a delete still waiting for the lock with service.ErrStopping.
const shutdownTimeout = max(deploy.DefaultStopWait, service.DeleteBudget+deploy.MaxVolumeStopWait+service.DeleteCleanupBudget) + 10*time.Second

// longestCleanStop is the longest a clean stop (SIGTERM) can take, and what systemd's
// TimeoutStopSec in deploy/install/caravana.service must allow for, or systemd kills Caravana
// before the runs it stopped are settled (a test ties the two). It is the parts, one after the other:
//   - shutdownTimeout (65 s): the HTTP servers drain, and a Run a command in flight stops its command or a
//     Delete past its lock finishes;
//   - deploy.DefaultStopWait: then the background context ends, and each schedule run in a copy stops its
//     command (the runs go in parallel, one goroutine each, and a run stops the command of one copy);
//   - service.DefaultBudget: and each of them then settles its run in the store;
//   - service.WaitPingTimeout: last, Wait asks the store a question.
const longestCleanStop = shutdownTimeout + deploy.DefaultStopWait + service.DefaultBudget + service.WaitPingTimeout

// serviceHook, when not nil, is called with the service just before it
// starts. Only the lab tests set it, to shorten the schedules' clock and run
// limit (feature 022, research R8) without a setting an owner could see; a
// real run never has one.
var serviceHook func(*service.Service)

func main() {
	// ctx is cancelled on Ctrl-C or SIGTERM, which starts a clean shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
}

// run starts the control plane and blocks until ctx is cancelled or the
// server fails. It returns the process exit code. `caravana admin ...` is the
// host CLI instead (admin.go), `caravana mcp` the agent's MCP server
// (mcp.go), the remote commands (`caravana deploy`, `wait`, ..., internal/cli), `caravana node` the root agent of a server (node.go) and `caravana server` the
// installer's registration of the first server (server.go). Taking
// its inputs as arguments lets tests run it in-process.
func run(ctx context.Context, args []string, getenv func(string) string,
	stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "admin" {
		// What the host's CLI changes is noted in the audit log as done by the host.
		return runAdmin(service.WithAuditDoor(ctx, audit.DoorHost), args[1:], getenv, stdin, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "mcp" {
		return runMCP(ctx, args[1:], getenv, stdin, stdout, stderr)
	}
	if len(args) > 0 && cli.IsCommand(args[0]) {
		return cli.Run(ctx, args, cli.Env{Version: version, Getenv: getenv, ReadFile: os.ReadFile,
			Stat: os.Stat, DirFS: os.DirFS, Stdin: stdin, Stdout: stdout, Stderr: stderr})
	}
	if len(args) > 0 && args[0] == "template" {
		return runTemplate(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "node" {
		return runNode(ctx, args[1:], getenv, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "server" {
		return runServerCommand(service.WithAuditDoor(ctx, audit.DoorHost), args[1:], getenv, stdout, stderr)
	}
	if len(args) == 1 && args[0] == "help" {
		fmt.Fprint(stdout, rootUsage)
		return 0
	}
	if len(args) == 1 && args[0] == "version" {
		fmt.Fprintln(stdout, version)
		return 0
	}
	// The configuration loader ignores positional arguments, so a mistyped command ("caravana servr
	// adopt-first") would start a whole second server. A first argument that isn't a flag and isn't
	// one of the commands above is a usage error.
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(stderr, "caravana: unknown command %q\n\n%s", args[0], rootUsage)
		return 2
	}
	log := slog.New(slog.NewJSONHandler(stderr, nil))

	cfg, err := config.Load(args, getenv)
	if err != nil {
		log.Error("invalid configuration", "error", err)
		return 1
	}
	// Never log cfg.NomadToken: it prints as [redacted] anyway.
	log.Info("starting", "version", version, "listen", cfg.Listen, "dataDir", cfg.DataDir, "nomadAddr", cfg.NomadAddr)

	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		log.Error("open store", "error", err)
		return 1
	}
	defer st.Close()
	log.Info("store ready", "dataDir", cfg.DataDir, "migrationsApplied", st.MigrationsApplied())

	nomad, err := deploy.NewNomadClient(cfg.NomadAddr, cfg.NomadToken.Reveal())
	if err != nil {
		log.Error("nomad client", "error", err)
		return 1
	}
	svc := service.New(st, deploy.New(nomad, &registry.Client{}, cfg.Settings), deploy.NewVariables(nomad), log)
	svc.SetVolumeBackupTimeout(cfg.VolumeBackupTimeout)
	svc.SetPublicURL(cfg.PublicURL)
	svc.SetVersion(version)
	// Secret providers (feature 037): Bella Baxter, through Bella's own SDK. Without this no provider
	// can be saved, tested or read.
	svc.SetSecretSources(service.BellaSource)
	// DNS providers (feature 048): Cloudflare, at its own address.
	svc.SetDNSProviders(dns.CloudflareFactory(""))
	svc.SetNotifyResolveAfter(cfg.NotifyResolveAfter)
	svc.SetEdgeAddress(cfg.EdgeAddress)
	svc.SetEdge(edgeResolvers(cfg), nil)
	svc.SetTraefikMetricsURL(cfg.TraefikMetricsURL)
	svc.SetDockerRoot(cfg.DockerRoot)
	svc.SetHostRoot(hostos.Dir(cfg.HostRoot))
	// Update from the console (feature 030): the request is a file in the data directory, the only
	// place Caravana can write that the root updater reads; the updater's own directory is read-only here.
	svc.SetReleaseURL(cfg.ReleaseURL)
	svc.SetTemplatesURL(cfg.TemplatesURL) // the template catalog check (feature 035); empty keeps the catalog repository's release
	svc.SetUpdaterDir(cfg.UpdaterDir)
	svc.SetManualUpdates(cfg.ManualUpdates)
	svc.SetUpdateRequestPath(filepath.Join(cfg.DataDir, "update-request"))
	// Package names come from the host's own pro command, on demand; pro keeps its
	// cache under HOME, which is the data directory (the service's own home isn't writable).
	svc.SetProRunner(hostos.Pro{Home: cfg.DataDir})
	svc.SetAptRunner(hostos.Apt{})
	svc.SetCertResolver(cfg.Settings.CertResolver)
	svc.SetACME(cfg.ACME, cfg.ACMEEmail)
	if serviceHook != nil {
		serviceHook(svc)
	}
	auth := service.NewAuth(st, log, service.AuthOptions{})
	svc.SetAuth(auth) // accepting an invite uses its sign-in limit and password hashing
	if _, err := auth.FirstOwnerEmail(ctx); errors.Is(err, service.ErrNoAdmin) {
		log.Warn("no admin yet: every API route refuses requests until one exists. On this host, run: caravana admin init --email <email>")
	} else if err != nil {
		log.Error("read admin", "error", err)
		return 1
	}
	// Rollout watchers live until bgCtx is cancelled. Deferred calls run
	// last-in, first-out, so on the way out the HTTP server has already shut
	// down, then the watchers stop and are waited for, then the store closes.
	bgCtx, stopWatchers := context.WithCancel(context.Background())
	defer func() {
		stopWatchers()
		svc.Wait()
	}()
	if err := svc.Start(bgCtx); err != nil {
		log.Error("start deploy service", "error", err)
		return 1
	}

	pages, err := ui.New(ui.Deps{Auth: auth, Service: svc, Proxies: cfg.TrustedProxies, Log: log, Version: version})
	if err != nil {
		log.Error("web pages", "error", err)
		return 1
	}
	apiHandler := api.New(api.Deps{Service: svc, Auth: auth, Store: st, Proxies: cfg.TrustedProxies, Log: log, Version: version})
	// streamCtx is the parent of every request's context. shutdownAll cancels
	// it first, which ends the open live streams; Shutdown alone waits for
	// active requests, and a stream never finishes by itself.
	streamCtx, endStreams := streamContext()
	defer endStreams()
	servers := []*http.Server{newServer(cfg.Listen, httpx.LogRequests(log, root(apiHandler, pages, svc)), streamCtx)}
	if cfg.WebhookListen != "" {
		// The webhook-only listener: just POST /v1/webhooks/{id}, so it can be
		// exposed while the API above stays private.
		servers = append(servers, newServer(cfg.WebhookListen, api.NewWebhook(svc, log), streamCtx))
	}

	// ListenAndServe blocks, so each server runs in its own goroutine and
	// reports how it ended on a shared channel.
	serveErr := make(chan error, len(servers))
	for _, s := range servers {
		go func() { serveErr <- s.ListenAndServe() }()
		log.Info("listening", "addr", s.Addr)
	}

	select {
	case err := <-serveErr:
		log.Error("server stopped", "error", err)
		shutdownAll(endStreams, servers)
		return 1
	case <-ctx.Done():
	}

	log.Info("shutting down", "timeout", shutdownTimeout.String())
	if err := shutdownAll(endStreams, servers); err != nil {
		log.Error("shutdown did not finish in time; open requests were cut off", "error", err)
		return 1
	}
	for range servers {
		if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
			log.Error("server stopped", "error", err)
			return 1
		}
	}
	log.Info("stopped")
	return 0
}

// oldConsole says where a request for a domain the console used to have goes (feature 051):
// *service.Service is one.
type oldConsole interface {
	ConsoleRedirect(host, requestURI string) (location string, ok bool)
}

// root sends /v1 and /.well-known (the cluster's discovery documents) to the API and everything else
// to the pages. It decides on the cleaned path, not by a ServeMux: a mux would redirect "//v1/health"
// to "/v1/health", and the API never redirects (it answers those with a JSON 404).
//
// A request for an old console domain whose redirect window hasn't ended is answered with 308 to the
// same path on the new address, except the API and the discovery documents, which are served as before:
// CI's tokens and Git hosts' webhooks don't follow a redirect to another host, and joined servers and
// Bella read the issuer's documents there. old may be nil.
func root(apiHandler, pages http.Handler, old oldConsole) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := path.Clean(r.URL.Path); p == "/v1" || strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/.well-known/") {
			apiHandler.ServeHTTP(w, r)
			return
		}
		if old != nil {
			if to, ok := old.ConsoleRedirect(r.Host, r.URL.RequestURI()); ok {
				http.Redirect(w, r, to, http.StatusPermanentRedirect)
				return
			}
		}
		pages.ServeHTTP(w, r)
	})
}

// newServer is an HTTP server with Caravana's timeouts. Every request's
// context is derived from base, so cancelling base cancels all of them.
func newServer(addr string, h http.Handler, base context.Context) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		BaseContext:       func(net.Listener) context.Context { return base },
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// streamContext returns the parent of every request's context and the function that ends
// it. It is ended with service.ErrStopping as its cause, so a Run a command that ends with
// it tells Caravana stopping from a client that went away.
func streamContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(context.Background())
	return ctx, func() { cancel(service.ErrStopping) }
}

// shutdownAll stops every server, letting open requests finish within one
// shared timeout. endStreams runs first: it cancels the context the servers'
// requests derive from, so event streams end now instead of holding Shutdown
// until the timeout.
func shutdownAll(endStreams context.CancelFunc, servers []*http.Server) error {
	endStreams()
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	var errs []error
	for _, s := range servers {
		errs = append(errs, s.Shutdown(ctx))
	}
	return errors.Join(errs...)
}

// edgeResolvers are the resolvers the domain checks ask: the system resolver and those of
// CARAVANA_DNS_RESOLVERS (1.1.1.1 and 8.8.8.8 unless said; none with "system").
func edgeResolvers(cfg config.Config) edge.Set { return edge.SystemAnd(cfg.DNSResolvers) }
