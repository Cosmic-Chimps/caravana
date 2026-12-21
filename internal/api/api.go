// Package api is Caravana's public HTTP API, described by api/openapi.yaml.
//
// Every response is JSON. Handlers return an error instead of writing error
// responses themselves; one adapter turns it into the standard body
// {"error": {"code", "message", "field"}} with the right status.
package api

import (
	"errors"
	"log/slog"
	"net/http"
	"path"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/httpx"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// handlerFunc is an HTTP handler that may fail. Returning an error is the Go
// way to do what a C# exception filter does: the adapter maps it to a status.
type handlerFunc func(w http.ResponseWriter, r *http.Request) error

// route is one endpoint. The routes table builds the mux and is what the
// contract test compares with api/openapi.yaml.
type route struct {
	method, path string
	handle       handlerFunc
	// public routes skip authentication: the health check, which answers
	// load balancers, and the webhook call, which has its own token.
	public bool
	// quiet routes check a browser session without renewing its idle time:
	// they serve streams that stay open for as long as someone watches, and a
	// forgotten tab must not keep a session alive for ever (research R11).
	quiet bool
}

type server struct {
	svc     *service.Service
	auth    *service.Auth
	store   *store.Store // for the health check only; everything else goes through svc
	version string       // answered by the health check
	proxies httpx.Proxies
	csrf    *http.CrossOriginProtection // for requests authenticated by a session cookie
	log     *slog.Logger

	// The timings of event streams; zero means the defaults (20 s and 30 s).
	// Tests set short ones.
	keepalive, recheck time.Duration

	// The timings of a terminal's connection (see terminal.go); zero means
	// the defaults (30 s and 60 s).
	pingEvery, pongWait time.Duration
}

func (s *server) routes() []route {
	return []route{
		{http.MethodGet, "/v1/health", s.health, true, false},
		// The cluster's discovery documents (spec 038): public, outside /v1, main listener only.
		{http.MethodGet, "/.well-known/openid-configuration", s.getOpenIDConfiguration, true, false},
		{http.MethodGet, "/.well-known/jwks.json", s.getJWKS, true, false},
		{http.MethodGet, "/v1/apps", s.listApps, false, false},
		{http.MethodPost, "/v1/apps", s.createApp, false, false},
		{http.MethodGet, "/v1/deployments", s.listRecentDeployments, false, false},
		{http.MethodGet, "/v1/attention", s.listAttention, false, false},
		{http.MethodGet, "/v1/metrics", s.getMetrics, false, false},
		{http.MethodGet, "/v1/host", s.getHost, false, false},
		{http.MethodGet, "/v1/activity", s.listActivity, false, false},
		{http.MethodGet, "/v1/addons", s.listAddons, false, false},
		{http.MethodPut, "/v1/addons/{name}", s.installAddon, false, false},
		{http.MethodDelete, "/v1/addons/{name}", s.removeAddon, false, false},
		{http.MethodGet, "/v1/scans", s.listImageScans, false, false},
		{http.MethodPost, "/v1/scans", s.requestScan, false, false},
		{http.MethodGet, "/v1/scans/runs", s.listScanRuns, false, false},
		{http.MethodGet, "/v1/scans/settings", s.getScanSettings, false, false},
		{http.MethodPut, "/v1/scans/settings", s.putScanSettings, false, false},
		{http.MethodGet, "/v1/updates", s.getUpdates, false, false},
		{http.MethodPut, "/v1/updates/settings", s.putUpdateSettings, false, false},
		{http.MethodPost, "/v1/updates/check", s.checkUpdates, false, false},
		{http.MethodPost, "/v1/updates/runs", s.requestUpdate, false, false},
		{http.MethodGet, "/v1/updates/runs", s.listUpdateRuns, false, false},
		{http.MethodGet, "/v1/console-address", s.getConsoleAddress, false, false},
		{http.MethodPost, "/v1/console-address/changes", s.startConsoleAddressChange, false, false},
		{http.MethodGet, "/v1/console-address/changes/{id}", s.getConsoleAddressChange, false, false},
		{http.MethodDelete, "/v1/console-address/changes/{id}", s.cancelConsoleAddressChange, false, false},
		{http.MethodPost, "/v1/console-address/changes/{id}/switch", s.switchConsoleAddress, false, false},
		{http.MethodGet, "/v1/templates", s.listTemplates, false, false},
		{http.MethodPost, "/v1/templates/check", s.checkTemplates, false, false},
		{http.MethodPut, "/v1/templates/settings", s.putTemplateSettings, false, false},
		{http.MethodGet, "/v1/templates/{name}", s.getTemplate, false, false},
		{http.MethodGet, "/v1/templates/{name}/logo", s.getTemplateLogo, false, false},
		{http.MethodPost, "/v1/templates/{name}/preview", s.previewTemplate, false, false},
		{http.MethodPost, "/v1/templates/{name}/install", s.installTemplate, false, false},
		{http.MethodGet, "/v1/servers", s.listServers, false, false},
		{http.MethodPost, "/v1/servers", s.addServer, false, false},
		{http.MethodGet, "/v1/servers/joins/{id}", s.getServerJoin, false, false},
		{http.MethodGet, "/v1/servers/{name}", s.getServer, false, false},
		{http.MethodDelete, "/v1/servers/{name}", s.removeServer, false, false},
		{http.MethodPut, "/v1/servers/{name}/labels", s.putServerLabels, false, false},
		{http.MethodPost, "/v1/servers/{name}/drain", s.drainServer, false, false},
		{http.MethodDelete, "/v1/servers/{name}/drain", s.undrainServer, false, false},
		{http.MethodGet, "/v1/servers/{name}/space", s.getServerSpace, false, false},
		{http.MethodGet, "/v1/servers/{name}/security", s.getServerSecurity, false, false},
		{http.MethodGet, "/v1/servers/{name}/cleanups", s.listServerCleanups, false, false},
		{http.MethodPost, "/v1/servers/{name}/cleanups", s.cleanServer, false, false},
		{http.MethodGet, "/v1/servers/{name}/cleanups/{id}", s.getServerCleanup, false, false},
		{http.MethodPost, "/v1/volumes/{name}/deletions", s.deleteOrphanVolume, false, false},
		{http.MethodGet, "/v1/volumes/{name}/deletions/{id}", s.getVolumeDeletion, false, false},
		{http.MethodGet, "/v1/cleanup/settings", s.getCleanupSettings, false, false},
		{http.MethodPut, "/v1/cleanup/settings", s.putCleanupSettings, false, false},
		{http.MethodGet, "/v1/alerts/settings", s.getAlertSettings, false, false},
		{http.MethodPut, "/v1/alerts/settings", s.putAlertSettings, false, false},
		{http.MethodGet, "/v1/projects", s.listProjects, false, false},
		{http.MethodPost, "/v1/projects", s.createProject, false, false},
		{http.MethodGet, "/v1/projects/{project}", s.getProject, false, false},
		{http.MethodPatch, "/v1/projects/{project}", s.updateProject, false, false},
		{http.MethodDelete, "/v1/projects/{project}", s.deleteProject, false, false},
		{http.MethodPost, "/v1/projects/{project}/environments", s.createEnvironment, false, false},
		{http.MethodDelete, "/v1/projects/{project}/environments/{environment}", s.deleteEnvironment, false, false},
		{http.MethodGet, "/v1/projects/{project}/environments/{environment}/apps", s.listEnvironmentApps, false, false},
		{http.MethodPost, "/v1/projects/{project}/environments/{environment}/apps", s.createEnvironmentApp, false, false},
		{http.MethodGet, "/v1/projects/{project}/environments/{environment}/apps/{name}", s.getEnvironmentApp, false, false},
		{http.MethodGet, "/v1/projects/{project}/previews", s.getPreviews, false, false},
		{http.MethodPut, "/v1/projects/{project}/previews/settings", s.putPreviewSettings, false, false},
		{http.MethodDelete, "/v1/projects/{project}/previews/{environment}", s.closePreview, false, false},
		{http.MethodGet, "/v1/apps/{id}", s.getApp, false, false},
		{http.MethodDelete, "/v1/apps/{id}", s.deleteApp, false, false},
		{http.MethodGet, "/v1/apps/{id}/copies", s.listCopies, false, false},
		{http.MethodGet, "/v1/apps/{id}/volumes", s.listVolumes, false, false},
		{http.MethodPost, "/v1/apps/{id}/copies/{copyId}/run", s.runCommand, false, false},
		{http.MethodGet, "/v1/apps/{id}/copies/{copyId}/files", s.listCopyFiles, false, false},
		{http.MethodGet, "/v1/apps/{id}/copies/{copyId}/files/download", s.downloadCopyFile, false, false},
		// A terminal is a stream like the logs: checking its session never renews it.
		{http.MethodGet, "/v1/apps/{id}/copies/{copyId}/terminal", s.openTerminal, false, true},
		{http.MethodPost, "/v1/apps/{id}/stop", s.stopApp, false, false},
		{http.MethodPost, "/v1/apps/{id}/start", s.startApp, false, false},
		{http.MethodPost, "/v1/apps/{id}/restart", s.restartApp, false, false},
		{http.MethodPost, "/v1/apps/{id}/secrets/refresh", s.refreshSecrets, false, false},
		{http.MethodGet, "/v1/apps/{id}/actions", s.listAppActions, false, false},
		{http.MethodGet, "/v1/apps/{id}/logs", s.getLogs, false, true},
		{http.MethodGet, "/v1/apps/{id}/metrics", s.getAppMetrics, false, false},
		{http.MethodGet, "/v1/logs", s.listLogs, false, false},
		{http.MethodGet, "/v1/logs/around", s.getLogsAround, false, false},
		{http.MethodGet, "/v1/logs/download", s.downloadLogs, false, false},
		{http.MethodGet, "/v1/requests", s.listRequests, false, false},
		{http.MethodPost, "/v1/apps/{id}/deployments", s.deploy, false, false},
		{http.MethodGet, "/v1/apps/{id}/compose", s.getCompose, false, false},
		{http.MethodPost, "/v1/apps/{id}/compose", s.deployCompose, false, false},
		{http.MethodPost, "/v1/apps/{id}/compose/preview", s.previewCompose, false, false},
		{http.MethodPut, "/v1/apps/{id}/site", s.deploySite, false, false},
		{http.MethodPost, "/v1/apps/{id}/promote/preview", s.previewPromotion, false, false},
		{http.MethodPost, "/v1/apps/{id}/promote", s.promoteApp, false, false},
		{http.MethodPost, "/v1/apps/{id}/copy", s.copyApp, false, false},
		{http.MethodGet, "/v1/backups/destination", s.getBackupDestination, false, false},
		{http.MethodPut, "/v1/backups/destination", s.setBackupDestination, false, false},
		{http.MethodGet, "/v1/backups/destinations", s.listBackupDestinations, false, false},
		{http.MethodPut, "/v1/backups/destinations/{name}", s.putBackupDestination, false, false},
		{http.MethodDelete, "/v1/backups/destinations/{name}", s.deleteBackupDestination, false, false},
		{http.MethodPost, "/v1/backups/destinations/{name}/test", s.testBackupDestination, false, false},
		{http.MethodGet, "/v1/registries", s.listRegistries, false, false},
		{http.MethodPut, "/v1/registries/{host}", s.putRegistry, false, false},
		{http.MethodDelete, "/v1/registries/{host}", s.deleteRegistry, false, false},
		{http.MethodPost, "/v1/registries/{host}/test", s.testRegistry, false, false},
		{http.MethodGet, "/v1/secret-providers", s.listSecretProviders, false, false},
		{http.MethodPut, "/v1/secret-providers/{name}", s.putSecretProvider, false, false},
		{http.MethodDelete, "/v1/secret-providers/{name}", s.deleteSecretProvider, false, false},
		{http.MethodPost, "/v1/secret-providers/{name}/test", s.testSecretProvider, false, false},
		{http.MethodGet, "/v1/dns/zones", s.listDNSZones, false, false},
		{http.MethodPut, "/v1/dns/zones/{zone}", s.putDNSZone, false, false},
		{http.MethodDelete, "/v1/dns/zones/{zone}", s.deleteDNSZone, false, false},
		{http.MethodPost, "/v1/dns/zones/{zone}/test", s.testDNSZone, false, false},
		{http.MethodGet, "/v1/dns/records", s.listDNSRecords, false, false},
		{http.MethodGet, "/v1/notifications/channels", s.listNotificationChannels, false, false},
		{http.MethodPost, "/v1/notifications/channels", s.createNotificationChannel, false, false},
		{http.MethodPatch, "/v1/notifications/channels/{id}", s.updateNotificationChannel, false, false},
		{http.MethodDelete, "/v1/notifications/channels/{id}", s.deleteNotificationChannel, false, false},
		{http.MethodPost, "/v1/notifications/channels/{id}/test", s.testNotificationChannel, false, false},
		{http.MethodGet, "/v1/notifications/channels/{id}/deliveries", s.listNotificationDeliveries, false, false},
		{http.MethodPost, "/v1/notifications/channels/{id}/secret", s.rotateNotificationSecret, false, false},
		{http.MethodGet, "/v1/schedules", s.listSchedules, false, false},
		{http.MethodPost, "/v1/schedules", s.createSchedule, false, false},
		{http.MethodGet, "/v1/schedules/{scheduleId}", s.getSchedule, false, false},
		{http.MethodPut, "/v1/schedules/{scheduleId}", s.updateSchedule, false, false},
		{http.MethodDelete, "/v1/schedules/{scheduleId}", s.deleteSchedule, false, false},
		{http.MethodPost, "/v1/schedules/{scheduleId}/run", s.runSchedule, false, false},
		{http.MethodPost, "/v1/schedules/{scheduleId}/pause", s.pauseSchedule, false, false},
		{http.MethodPost, "/v1/schedules/{scheduleId}/resume", s.resumeSchedule, false, false},
		{http.MethodGet, "/v1/schedules/{scheduleId}/runs", s.listScheduleRuns, false, false},
		{http.MethodGet, "/v1/schedules/{scheduleId}/runs/{runId}", s.getScheduleRun, false, false},
		{http.MethodPost, "/v1/schedules/{scheduleId}/runs/{runId}/stop", s.stopScheduleRun, false, false},
		{http.MethodGet, "/v1/schedules/{scheduleId}/runs/{runId}/output", s.getScheduleRunOutput, false, false},
		{http.MethodGet, "/v1/domains", s.listDomains, false, false},
		{http.MethodPost, "/v1/domains/check", s.checkDomain, false, false},
		{http.MethodGet, "/v1/domains/{host}", s.getDomain, false, false},
		{http.MethodPost, "/v1/domains/{host}/certificate/order", s.orderCertificate, false, false},
		{http.MethodPost, "/v1/apps/{id}/domains/{host}/team-password", s.rotateTeamPassword, false, false},
		{http.MethodGet, "/v1/settings/certificates", s.getCertificateSettings, false, false},
		{http.MethodPut, "/v1/settings/certificates", s.putCertificateSettings, false, false},
		{http.MethodPut, "/v1/settings/certificates/issuer", s.putCertificateIssuer, false, false},
		{http.MethodDelete, "/v1/settings/certificates/issuer", s.deleteCertificateIssuer, false, false},
		{http.MethodGet, "/v1/certificates", s.listCertificates, false, false},
		{http.MethodGet, "/v1/certificates/uploaded", s.listUploadedCertificates, false, false},
		{http.MethodPost, "/v1/certificates/uploaded", s.uploadCertificate, false, false},
		{http.MethodGet, "/v1/certificates/uploaded/{id}", s.getUploadedCertificate, false, false},
		{http.MethodDelete, "/v1/certificates/uploaded/{id}", s.deleteUploadedCertificate, false, false},
		{http.MethodPost, "/v1/certificates/drops", s.dropEarlierCertificates, false, false},
		{http.MethodGet, "/v1/certificates/drops", s.listCertificateDrops, false, false},
		{http.MethodGet, "/v1/certificates/drops/{id}", s.getCertificateDrop, false, false},
		{http.MethodGet, "/v1/apps/{id}/backups", s.listBackups, false, false},
		{http.MethodPost, "/v1/apps/{id}/backups", s.createBackup, false, false},
		{http.MethodPost, "/v1/apps/{id}/backups/{backupId}/restore", s.restoreBackup, false, false},
		{http.MethodPut, "/v1/apps/{id}/backups/{backupId}/pin", s.pinBackup, false, false},
		{http.MethodDelete, "/v1/apps/{id}/backups/{backupId}/pin", s.unpinBackup, false, false},
		{http.MethodGet, "/v1/apps/{id}/deployments", s.listDeployments, false, false},
		{http.MethodGet, "/v1/apps/{id}/deployments/{deploymentId}", s.getDeployment, false, false},
		{http.MethodGet, "/v1/apps/{id}/deployments/{deploymentId}/compose", s.getDeploymentCompose, false, false},
		{http.MethodPost, "/v1/apps/{id}/deployments/{deploymentId}/redeploy", s.redeployDeployment, false, false},
		{http.MethodGet, "/v1/apps/{id}/deployments/{deploymentId}/jobspec", s.exportDeployment, false, false},
		{http.MethodGet, "/v1/apps/{id}/jobspec", s.exportApp, false, false},
		{http.MethodGet, "/v1/apps/{id}/deployments/{deploymentId}/build", s.getDeploymentBuild, false, false},
		{http.MethodGet, "/v1/apps/{id}/services/{service}/git-access", s.getGitAccess, false, false},
		{http.MethodPost, "/v1/apps/{id}/services/{service}/git-access/deploy-key", s.createDeployKey, false, false},
		{http.MethodPut, "/v1/apps/{id}/services/{service}/git-access/token", s.putGitToken, false, false},
		{http.MethodDelete, "/v1/apps/{id}/services/{service}/git-access", s.deleteGitAccess, false, false},
		{http.MethodGet, "/v1/builds/settings", s.getBuildSettings, false, false},
		{http.MethodPut, "/v1/builds/settings", s.putBuildSettings, false, false},
		{http.MethodGet, "/v1/apps/{id}/scan", s.getAppScan, false, false},
		{http.MethodGet, "/v1/apps/{id}/hardening", s.getAppHardening, false, false},
		{http.MethodPut, "/v1/apps/{id}/hardening", s.putAppHardening, false, false},
		{http.MethodGet, "/v1/apps/{id}/image-updates", s.getImageUpdates, false, false},
		{http.MethodPost, "/v1/apps/{id}/image-updates", s.updateImages, false, false},
		{http.MethodPut, "/v1/apps/{id}/image-updates/settings", s.putImageUpdateSettings, false, false},
		{http.MethodPost, "/v1/apps/{id}/image-updates/check", s.checkAppImageUpdates, false, false},
		{http.MethodPost, "/v1/image-updates/check", s.checkImageUpdates, false, false},
		{http.MethodGet, "/v1/apps/{id}/deployments/{deploymentId}/scan", s.getDeploymentScan, false, false},
		{http.MethodPost, "/v1/apps/{id}/webhook", s.createWebhookToken, false, false},
		{http.MethodGet, "/v1/apps/{id}/webhook", s.getWebhook, false, false},
		{http.MethodDelete, "/v1/apps/{id}/webhook", s.deleteWebhookToken, false, false},
		{http.MethodGet, "/v1/audit", s.listAuditEvents, false, false},
		{http.MethodGet, "/v1/audit/export", s.exportAuditEvents, false, false},
		{http.MethodGet, "/v1/self-backups", s.getSelfBackups, false, false},
		{http.MethodPut, "/v1/self-backups/settings", s.putSelfBackupSettings, false, false},
		{http.MethodPost, "/v1/self-backups/recovery-key", s.createRecoveryKey, false, false},
		{http.MethodPost, "/v1/self-backups/runs", s.startSelfBackup, false, false},
		{http.MethodGet, "/v1/self-backups/runs", s.listSelfBackupRuns, false, false},
		{http.MethodGet, "/v1/self-backups/runs/{id}", s.getSelfBackupRun, false, false},
		{http.MethodGet, "/v1/self-restores/latest", s.getSelfRestore, false, false},
		{http.MethodPost, "/v1/self-restores/{id}/data", s.restoreSelfRestoreData, false, false},
		{http.MethodGet, "/v1/audit/settings", s.getAuditSettings, false, false},
		{http.MethodPut, "/v1/audit/settings", s.putAuditSettings, false, false},
		{http.MethodGet, "/v1/me", s.getMe, false, false},
		{http.MethodGet, "/v1/people", s.listPeople, false, false},
		{http.MethodPost, "/v1/people", s.invitePerson, false, false},
		{http.MethodGet, "/v1/people/{personId}", s.getPerson, false, false},
		{http.MethodPut, "/v1/people/{personId}", s.updatePerson, false, false},
		{http.MethodDelete, "/v1/people/{personId}", s.removePerson, false, false},
		{http.MethodPost, "/v1/people/{personId}/invite", s.reinvitePerson, false, false},
		{http.MethodPut, "/v1/account/password", s.changePassword, false, false},
		{http.MethodGet, "/v1/account/passkeys", s.listPasskeys, false, false},
		{http.MethodPatch, "/v1/account/passkeys/{passkeyId}", s.updatePasskey, false, false},
		{http.MethodDelete, "/v1/account/passkeys/{passkeyId}", s.deletePasskey, false, false},
		{http.MethodGet, "/v1/account/sign-in", s.getSignIn, false, false},
		{http.MethodPut, "/v1/account/sign-in", s.putSignIn, false, false},
		{http.MethodPost, "/v1/tokens", s.createToken, false, false},
		{http.MethodGet, "/v1/tokens", s.listTokens, false, false},
		{http.MethodDelete, "/v1/tokens/{tokenId}", s.revokeToken, false, false},
		// Accepting an invite (feature 053) is public: its token is the credential, and a wrong one is counted
		// against the address.
		{http.MethodPost, "/v1/invites/accept", s.acceptInvite, true, false},
		// The node calls (feature 031) carry their own credentials, so they skip authenticate: the join
		// token is in the body, the node token is the Bearer value (see nodecalls.go).
		{http.MethodPost, "/v1/join", s.joinServer, true, false},
		{http.MethodPost, "/v1/node/sync", s.syncNode, true, false},
		{http.MethodPost, "/v1/node/certificate", s.renewNodeCertificate, true, false},
		s.webhookRoute(),
	}
}

// webhookRoute is the one route the webhook-only listener serves.
func (s *server) webhookRoute() route {
	return route{http.MethodPost, "/v1/webhooks/{id}", s.callWebhook, true, false}
}

// Deps is what the API needs: both services (apps and deployments, then the
// admin, tokens and sessions), the store for the health check, and the
// trusted proxies that decide which forwarded headers to believe.
type Deps struct {
	Service *service.Service
	Auth    *service.Auth
	Store   *store.Store // only pinged by the health check
	Proxies httpx.Proxies
	Log     *slog.Logger
	// Version is the running build's version, answered by the health check.
	Version string
}

// New returns the API's HTTP handler. Everything goes through the service
// layer, the same one the UI and the webhook use (constitution V). Every
// route except the public ones needs credentials. It doesn't log requests:
// whoever mounts it wraps it in httpx.LogRequests, so pages and API share one
// request log.
func New(d Deps) http.Handler {
	s := newServer(d)
	return s.handler(s.routes())
}

// newServer builds the server's state. Tests use it to change the timings.
func newServer(d Deps) *server {
	return &server{svc: d.Service, auth: d.Auth, store: d.Store, proxies: d.Proxies, log: d.Log, version: d.Version,
		csrf: http.NewCrossOriginProtection()}
}

// NewWebhook returns the handler for the webhook-only listener: only
// POST /v1/webhooks/{id}, with the same JSON errors as New and its own request
// log. Every other path answers 404, so this listener can be exposed while
// the rest of the API stays private (research R7).
func NewWebhook(svc *service.Service, log *slog.Logger) http.Handler {
	s := &server{svc: svc, log: log}
	return httpx.LogRequests(log, s.handler([]route{s.webhookRoute()}))
}

// handler builds the HTTP handler for a route table.
func (s *server) handler(routes []route) http.Handler {
	mux := http.NewServeMux()
	dispatched := map[string]http.HandlerFunc{} // by the last segment of GET /v1/servers/{name}/<sub>
	for _, rt := range routes {
		h := rt.handle
		if !rt.public {
			h = s.authenticate(rt)
		}
		handle := s.handle(h)
		if writesNotLimited[rt.method+" "+rt.path] == "" {
			handle = s.limitNomadReads(handle)
		}
		if sub, ok := serverSubRoutes[rt.method+" "+rt.path]; ok {
			dispatched[sub] = handle
			continue
		}
		// Every write route opens an audit scope around the whole request, public ones included
		// (feature 057): authenticate tells it who, the handlers' service calls note what changed,
		// and it writes the entry once the status is known.
		if rt.method != http.MethodGet || auditedReads[rt.method+" "+rt.path] {
			handle = s.audited(rt, handle)
		}

		mux.Handle(rt.method+" "+rt.path, handle)
	}
	if len(dispatched) > 0 {
		mux.Handle("GET "+serverSubPattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if h, ok := dispatched[r.PathValue("sub")]; ok {
				h(w, r)
				return
			}
			writeError(w, &Error{Status: http.StatusNotFound, Code: codeNotFound, Message: "no such endpoint"})
		}))
	}
	return s.jsonOnly(mux)
}

// limitNomadReads gives a request the service's Nomad limit (75bk): a stalled Nomad answers 502
// nomad_unavailable, "didn't answer in time", after it. It covers what the request asks of Nomad on its
// own context, reads and short writes. What stays open by design (a follow, a download, the terminal's
// websocket, a command in a copy) drops the clock in the service, and so does work with a budget of its own.
func (s *server) limitNomadReads(h http.HandlerFunc) http.HandlerFunc {
	if s.svc == nil {
		return h
	}
	return func(w http.ResponseWriter, r *http.Request) {
		h(w, r.WithContext(s.svc.LimitNomadReads(r.Context())))
	}
}

// serverSubPattern and serverSubRoutes: Go's router can't tell GET /v1/servers/joins/{id} (getServerJoin)
// from GET /v1/servers/{name}/space, /cleanups or /security, since both match /v1/servers/joins/space and neither is
// more specific, so registering the pair panics. The routes table (and the contract) keep each operation
// at its own path; handler registers these under the one pattern below, of which joins/{id} is the more
// specific, and dispatches on the last segment. A request for a path that is neither answers the same 404
// as any unknown path.
const serverSubPattern = "/v1/servers/{name}/{sub}"

var serverSubRoutes = map[string]string{
	"GET /v1/servers/{name}/space":    "space",
	"GET /v1/servers/{name}/cleanups": "cleanups",
	"GET /v1/servers/{name}/security": "security",
}

// jsonOnly sits in front of the mux so the API never answers with a redirect
// or a plain-text error. The standard mux redirects unclean paths and answers
// unknown paths and wrong methods in plain text.
func (s *server) jsonOnly(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// "//v1/health", "/v1/health/" and "/v1/../v1/health" would get a 301
		// from the mux. path.Clean also strips a trailing slash, which no
		// route has.
		if path.Clean(r.URL.Path) != r.URL.Path {
			writeError(w, &Error{Status: http.StatusNotFound, Code: codeNotFound, Message: "no such endpoint"})
			return
		}

		// An empty pattern means no route matched: the mux would answer 404,
		// or 405 if the path exists for other methods. Let it decide, then
		// replace its plain-text answer with JSON.
		h, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		rec := &headerRecorder{header: http.Header{}}
		h.ServeHTTP(rec, r)
		if rec.status == http.StatusMethodNotAllowed {
			w.Header().Set("Allow", rec.header.Get("Allow"))
			writeError(w, &Error{Status: http.StatusMethodNotAllowed, Code: codeMethodNotAllowed,
				Message: r.Method + " is not allowed here"})
			return
		}
		writeError(w, &Error{Status: http.StatusNotFound, Code: codeNotFound, Message: "no such endpoint"})
	})
}

// headerRecorder captures the status and headers a handler writes, and
// throws the body away.
type headerRecorder struct {
	header http.Header
	status int
}

func (h *headerRecorder) Header() http.Header         { return h.header }
func (h *headerRecorder) Write(b []byte) (int, error) { return len(b), nil }
func (h *headerRecorder) WriteHeader(status int)      { h.status = status }

// handle adapts a handlerFunc to http.Handler, writing a returned error, or
// a panic, as the standard error body.
func (s *server) handle(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("handler panicked", "method", r.Method, "path", r.URL.Path, "panic", v)
				writeError(w, internalError())
			}
		}()
		if err := h(w, r); err != nil {
			writeError(w, s.toAPIError(r, err))
		}
	}
}

// toAPIError maps any error to the *Error the client sees. A failed deploy
// also points at the deployment record it left (FR-022a). Unexpected errors
// are logged and hidden behind a generic message.
func (s *server) toAPIError(r *http.Request, err error) *Error {
	e := s.mapError(r, err)
	var deployErr *service.DeployError
	if errors.As(err, &deployErr) {
		e.Location = deploymentPath(deployErr.AppID, deployErr.DeploymentID)
	}
	return e
}

func (s *server) mapError(r *http.Request, err error) *Error {
	var apiErr *Error
	var fieldErr *app.FieldError
	var imageErr *deploy.ImageError
	if e := accessError(err); e != nil {
		return e
	}
	if e := peopleError(err); e != nil {
		return e
	}
	// Before backupError: a site has its own words for a missing backup destination.
	if e := siteError(err); e != nil {
		return e
	}
	if e := backupError(err); e != nil {
		return e
	}
	if e := actionError(err); e != nil {
		return e
	}
	if e := versionError(err); e != nil {
		return e
	}
	if e := placeError(err); e != nil {
		return e
	}
	if e := scheduleError(err); e != nil {
		return e
	}
	if e := domainError(err); e != nil {
		return e
	}
	if e := certificatesError(err); e != nil {
		return e
	}
	if e := selfRestoreError(err); e != nil {
		return e
	}
	if e := selfBackupError(err); e != nil {
		return e
	}
	if e := dnsError(err); e != nil {
		return e
	}
	if e := portsError(err); e != nil {
		return e
	}
	if e := placementError(err); e != nil {
		return e
	}
	if e := updatesError(err); e != nil {
		return e
	}
	if e := templatesError(err); e != nil {
		return e
	}
	if e := serversError(err); e != nil {
		return e
	}
	if e := consoleAddressError(err); e != nil {
		return e
	}
	if e := spaceError(err); e != nil {
		return e
	}
	if e := passkeysError(err); e != nil {
		return e
	}
	if e := secretProvidersError(err); e != nil {
		return e
	}
	if e := scansError(err); e != nil {
		return e
	}
	if e := previewsError(err); e != nil {
		return e
	}
	if e := buildError(err); e != nil {
		return e
	}
	switch {
	case errors.As(err, &apiErr):
		return apiErr
	case errors.As(err, &fieldErr):
		return &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: fieldErr.Field, Message: fieldErr.Message}
	case errors.Is(err, service.ErrUnauthorized), errors.Is(err, service.ErrNotAuthenticated):
		return &Error{Status: http.StatusUnauthorized, Code: codeUnauthorized, Message: err.Error(), Authenticate: "Bearer"}
	case errors.Is(err, service.ErrWrongPassword):
		return &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: "currentPassword", Message: err.Error()}
	case errors.Is(err, service.ErrAppExists):
		return &Error{Status: http.StatusConflict, Code: codeAppExists, Field: "id", Message: err.Error()}
	case errors.Is(err, service.ErrAppNotDefined):
		return &Error{Status: http.StatusConflict, Code: codeAppNotDefined, Message: err.Error()}
	case errors.Is(err, service.ErrAppChanged):
		return &Error{Status: http.StatusPreconditionFailed, Code: codeAppChanged, Message: err.Error()}
	case errors.Is(err, service.ErrNotAWebhook):
		return &Error{Status: http.StatusConflict, Code: codeNotAWebhook, Message: err.Error()}
	case errors.Is(err, service.ErrTokenNameTaken):
		return &Error{Status: http.StatusConflict, Code: codeTokenNameTaken, Field: "name", Message: err.Error()}
	case errors.Is(err, store.ErrNotFound):
		return &Error{Status: http.StatusNotFound, Code: codeNotFound, Message: err.Error()}
	case errors.As(err, &imageErr) && errors.Is(err, deploy.ErrImageNotFound):
		return &Error{Status: http.StatusUnprocessableEntity, Code: codeImageNotFound, Field: imageErr.Field, Message: err.Error()}
	case errors.As(err, &imageErr) && errors.Is(err, deploy.ErrRegistryAuth):
		// The stored credentials are what to fix, so it is the request's to
		// answer (422), like a missing image, and not a registry failure (502).
		return &Error{Status: http.StatusUnprocessableEntity, Code: codeRegistryAuthFailed, Field: imageErr.Field, Message: err.Error()}
	case errors.As(err, &imageErr):
		return &Error{Status: http.StatusBadGateway, Code: codeRegistryUnavailable, Field: imageErr.Field, Message: err.Error()}
	case errors.Is(err, deploy.ErrJobConflict):
		return &Error{Status: http.StatusConflict, Code: codeJobConflict, Message: err.Error()}
	case errors.Is(err, deploy.ErrNomadRejected):
		return &Error{Status: http.StatusBadGateway, Code: codeNomadRejected, Message: err.Error()}
	case errors.Is(err, deploy.ErrNomadUnavailable):
		return &Error{Status: http.StatusBadGateway, Code: codeNomadUnavailable, Message: err.Error()}
	case errors.Is(err, secrets.ErrUnavailable):
		return &Error{Status: http.StatusBadGateway, Code: codeSecretStoreUnavail, Message: err.Error()}
	default:
		s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		return internalError()
	}
}

func internalError() *Error {
	return &Error{Status: http.StatusInternalServerError, Code: codeInternal, Message: "internal error"}
}
