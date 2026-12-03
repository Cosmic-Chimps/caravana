package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// deployWriteDeadline replaces the server's 30 s write timeout for deploy
// requests: they may wait behind another deploy of the same app before their
// own 25 s of work (research R11).
const deployWriteDeadline = 60 * time.Second

// List limits for GET /v1/apps/{id}/deployments.
const (
	defaultListLimit = 20
	maxListLimit     = 100
)

// deploymentJSON is a deployment as the API shows it (schema Deployment).
type deploymentJSON struct {
	ID    string `json:"id"`
	AppID string `json:"appId"`
	// Project, Environment and AppName say where the app is, so a list of
	// deployments across apps (listRecentDeployments) names them.
	Project     string            `json:"project"`
	Environment string            `json:"environment"`
	AppName     string            `json:"appName"`
	Trigger     app.Trigger       `json:"trigger"`
	Status      store.Status      `json:"status"`
	JobVersion  *uint64           `json:"jobVersion,omitempty"`
	Digests     map[string]string `json:"digests"`
	Warnings    []app.Warning     `json:"warnings"`
	Error       string            `json:"error,omitempty"`
	// Source is the deployment of this app this one redeployed.
	Source string `json:"source,omitempty"`
	// PromotedFrom says where a promotion came from: the other app, its
	// environment and the deployment whose images this one runs. Absent unless
	// the deployment is a promotion.
	PromotedFrom *promotedFromJSON `json:"promotedFrom,omitempty"`
	// DefinitionRecorded says whether it can be redeployed (when healthy) and
	// exported: deployments from before feature 011 can't.
	DefinitionRecorded bool `json:"definitionRecorded"`
	// ComposeKept says getDeploymentCompose has a file to answer: the
	// deployment was made from a Compose file.
	ComposeKept bool `json:"composeKept"`
	// Origin says where the deploy came from (a CI run), when its caller said.
	Origin *originJSON `json:"origin,omitempty"`
	// TokenName is the name of the API token that made the deploy; absent for
	// the console, the webhook and deployments recorded before 0.23.0.
	TokenName string `json:"tokenName,omitempty"`
	// Actor is the email of the person who made the deploy, or whose token did (feature 053);
	// absent for the webhook, a schedule and deployments from before people.
	Actor string `json:"actor,omitempty"`
	// SecretsRefreshed is true only for a deployment made by Refresh secrets
	// (feature 037): the live version rolled out again with new secret values.
	SecretsRefreshed bool `json:"secretsRefreshed,omitempty"`
	// ReplacedServices names the services whose copies the deployment replaced.
	// nil (omitted) while that isn't known; a pointer to an empty list, written
	// as [], when it changed nothing. omitzero, not omitempty: the JSON encoder
	// drops anything that encodes as empty under omitempty, the [] included.
	ReplacedServices *[]string `json:"replacedServices,omitzero"`
	// RegisteredAt is when Nomad accepted the job; null until it did (and for
	// deployments recorded before migration 0016, or that failed before it).
	RegisteredAt *time.Time `json:"registeredAt"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	// Progress is only set while the deployment runs, and only by the reads
	// that look it up (getDeployment, and the newest running one in listDeployments).
	Progress *progressJSON `json:"progress,omitempty"`
	// Build is the build the deployment made its image with (feature 050); absent on a
	// deployment that didn't build.
	Build *buildSummaryJSON `json:"build,omitempty"`
	// Site is the static site the deployment served (feature 064), from its recorded definition;
	// absent on a deployment of anything else, and on one with no recorded definition.
	Site *deploymentSiteJSON `json:"site,omitempty"`
	// ImageUpdate is what an update of images moved (feature 066); absent on every other deployment.
	ImageUpdate *deploymentImageUpdateJSON `json:"imageUpdate,omitempty"`
	// Hardened says the deployment ran the app's services with the documented minimum (feature 067);
	// absent for an app with hardening off and for deployments from before it.
	Hardened bool `json:"hardened,omitempty"`
	// TeamPasswords is set only in the answer of the deploy that turned a
	// domain Team only (feature 023): host → its password, shown this once.
	TeamPasswords map[string]string `json:"teamPasswords,omitempty"`
}

// promotedFromJSON is the source of a promotion (schema PromotedFrom).
type promotedFromJSON struct {
	App         string `json:"app"`
	Environment string `json:"environment"`
	Deployment  string `json:"deployment"`
}

// progressJSON is a rollout's progress as the API shows it (schema Progress).
type progressJSON struct {
	Wanted         int    `json:"wanted"`
	Placed         int    `json:"placed"`
	Healthy        int    `json:"healthy"`
	Unhealthy      int    `json:"unhealthy"`
	CanariesWanted int    `json:"canariesWanted"`
	Promoted       bool   `json:"promoted"`
	Description    string `json:"description,omitempty"`
}

func toProgressJSON(p service.Progress) *progressJSON {
	return &progressJSON{Wanted: p.Wanted, Placed: p.Placed, Healthy: p.Healthy, Unhealthy: p.Unhealthy,
		CanariesWanted: p.CanariesWanted, Promoted: p.Promoted, Description: p.Description}
}

// withProgress adds the rollout's progress to a running deployment. Progress
// is a bonus: when Nomad can't be read the deployment is still answered, so
// the failure is logged and the field left out.
func (s *server) withProgress(r *http.Request, rec store.DeploymentRecord, d *deploymentJSON) {
	if rec.Status != store.StatusRunning {
		return
	}
	p, err := s.svc.Progress(r.Context(), rec)
	if err != nil {
		s.log.Warn("can't read rollout progress; answering without it", "deployment", rec.Deployment.ID, "error", err)
		return
	}
	if p != nil {
		d.Progress = toProgressJSON(*p)
	}
}

func toDeploymentJSON(rec store.DeploymentRecord) deploymentJSON {
	d := deploymentJSON{
		ID:      rec.Deployment.ID,
		AppID:   rec.AppID,
		Project: rec.Place.Project, Environment: rec.Place.Environment, AppName: rec.Place.Name,
		Trigger:    rec.Deployment.Trigger,
		Status:     rec.Status,
		JobVersion: rec.JobVersion,
		Digests:    rec.Deployment.Digests,
		Warnings:   rec.Warnings,
		Error:      rec.Error,
		CreatedAt:  rec.CreatedAt,
		UpdatedAt:  rec.UpdatedAt,
	}
	if rec.SourceApp != "" {
		// A promotion's source is another app's deployment: not a redeploy.
		d.PromotedFrom = &promotedFromJSON{App: rec.SourceApp, Environment: rec.SourceEnvironment, Deployment: rec.Source}
	} else {
		d.Source = rec.Source
	}
	d.DefinitionRecorded = rec.Definition != nil
	d.ComposeKept = rec.Compose != nil
	d.Origin = toOriginJSON(rec.Deployment.Origin)
	d.TokenName = rec.Deployment.TokenName
	d.Actor = rec.Deployment.Actor
	d.SecretsRefreshed = rec.Deployment.Refresh
	d.Hardened = rec.Deployment.Hardened
	d.ImageUpdate = toDeploymentImageUpdateJSON(rec.ImageUpdate)
	d.RegisteredAt = rec.RegisteredAt
	if services, known := rec.Replaced(); known {
		d.ReplacedServices = &services
	}
	d.Build = toBuildSummaryJSON(rec.Build)
	d.Site = siteOfDefinition(rec.Definition)
	// Never null in the JSON: clients can always iterate them.
	if d.Digests == nil {
		d.Digests = map[string]string{}
	}
	if d.Warnings == nil {
		d.Warnings = []app.Warning{}
	}
	return d
}

// deploymentPath is a deployment's URL, sent as Location.
func deploymentPath(appID, deploymentID string) string {
	return "/v1/apps/" + appID + "/deployments/" + deploymentID
}

// ifMatch reads the optional If-Match header of a deploy: the revision the
// client read (from getApp's ETag), as the service's condition. The value is
// one quoted revision; a weak tag (W/"x") counts as the same revision. An
// absent header is no condition. Anything else (a list, an unquoted value,
// `*`) is 400 naming the header, so a client never believes it is protected
// when it isn't.
func ifMatch(r *http.Request) (service.Condition, error) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		return service.Condition{}, nil
	}
	bad := func(msg string) error {
		return &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: "If-Match", Message: msg}
	}
	if len(values) > 1 {
		return service.Condition{}, bad("send one revision, as getApp's ETag gives it")
	}
	tag := strings.TrimPrefix(strings.TrimSpace(values[0]), "W/")
	quoted := len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"'
	rev := strings.Trim(tag, `"`)
	if !quoted || rev == "" || strings.ContainsAny(rev, `",`) {
		return service.Condition{}, bad(`must be one quoted revision, like "0123456789abcdef"`)
	}
	return service.Condition{IfRevision: rev}, nil
}

// ifNoneMatch reads the optional If-None-Match header of a create: only `*`
// (create only if the ID is free) is allowed; any other value is 400 naming
// the header.
func ifNoneMatch(r *http.Request) (bool, error) {
	values := r.Header.Values("If-None-Match")
	if len(values) == 0 {
		return false, nil
	}
	if len(values) > 1 || strings.TrimSpace(values[0]) != "*" {
		return false, &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: "If-None-Match",
			Message: "only * is supported (create only if the app doesn't exist)"}
	}
	return true, nil
}

// deploy answers POST /v1/apps/{id}/deployments. With a body it saves and
// deploys the app; with an empty body it redeploys the stored one. It answers
// 202 once Nomad has accepted the job; the client follows the Location.
//
// With a body, an If-Match header makes the save conditional on the stored
// app's revision (412 app_changed when it moved). Without a body the header
// is ignored: a redeploy changes no definition, so there is nothing to protect.
func (s *server) deploy(w http.ResponseWriter, r *http.Request) error {
	// Best effort: a writer that can't change deadlines keeps the server's.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(deployWriteDeadline))

	ctx, err := withOrigin(r)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	var a app.App
	present, err := decodeOptionalJSON(r, &a)
	if err != nil {
		return err
	}

	var res service.DeployResult
	if present {
		var cond service.Condition
		if cond, err = ifMatch(r); err != nil {
			return err
		}
		switch a.ID {
		case "":
			a.ID = id
		case id:
		default:
			return &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: "id",
				Message: fmt.Sprintf("%q doesn't match the app ID in the path (%q)", a.ID, id)}
		}
		res, err = s.svc.DeployIfResult(ctx, a, cond, app.TriggerManual)
	} else {
		res.DeploymentRecord, err = s.svc.Redeploy(ctx, id, app.TriggerManual)
	}
	if err != nil {
		return err
	}
	writeDeployResult(w, id, res)
	return nil
}

// writeDeployResult answers a deploy: 202, the deployment and its Location,
// and the passwords of the domains it turned Team only, shown this once (the
// answer is then no-store).
func writeDeployResult(w http.ResponseWriter, id string, res service.DeployResult) {
	d := toDeploymentJSON(res.DeploymentRecord)
	if len(res.TeamPasswords) > 0 {
		d.TeamPasswords = res.TeamPasswords
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("Location", deploymentPath(id, res.Deployment.ID))
	writeJSON(w, http.StatusAccepted, d)
}

// listLimit reads the optional ?limit= of a list route: 1 to maxListLimit,
// defaultListLimit when absent.
func listLimit(r *http.Request) (int, error) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return defaultListLimit, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxListLimit {
		return 0, &Error{Status: http.StatusBadRequest, Code: codeInvalidField, Field: "limit",
			Message: fmt.Sprintf("must be a whole number from 1 to %d, got %q", maxListLimit, v)}
	}
	return n, nil
}

// deploymentList is the DeploymentList schema.
func deploymentList(recs []store.DeploymentRecord) []deploymentJSON {
	list := make([]deploymentJSON, 0, len(recs))
	for _, rec := range recs {
		list = append(list, toDeploymentJSON(rec))
	}
	return list
}

// writeDeploymentList answers with the DeploymentList schema.
func writeDeploymentList(w http.ResponseWriter, list []deploymentJSON) {
	writeJSON(w, http.StatusOK, struct {
		Deployments []deploymentJSON `json:"deployments"`
	}{Deployments: list})
}

// listDeployments answers GET /v1/apps/{id}/deployments?limit=.
func (s *server) listDeployments(w http.ResponseWriter, r *http.Request) error {
	limit, err := listLimit(r)
	if err != nil {
		return err
	}
	recs, err := s.svc.ListDeployments(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		return err
	}
	list := deploymentList(recs)
	// Only the newest running deployment: older ones that still say running
	// are about to be superseded, and each lookup is a Nomad request.
	for i, rec := range recs {
		if rec.Status == store.StatusRunning {
			s.withProgress(r, rec, &list[i])
			break
		}
	}
	writeDeploymentList(w, list)
	return nil
}

// listRecentDeployments answers GET /v1/deployments?limit=: the newest
// deployments across all apps.
func (s *server) listRecentDeployments(w http.ResponseWriter, r *http.Request) error {
	limit, err := listLimit(r)
	if err != nil {
		return err
	}
	recs, err := s.svc.RecentDeployments(r.Context(), limit)
	if err != nil {
		return err
	}
	writeDeploymentList(w, deploymentList(recs))
	return nil
}

// getDeployment answers GET /v1/apps/{id}/deployments/{deploymentId}.
func (s *server) getDeployment(w http.ResponseWriter, r *http.Request) error {
	rec, err := s.svc.GetDeployment(r.Context(), r.PathValue("id"), r.PathValue("deploymentId"))
	if err != nil {
		return err
	}
	d := toDeploymentJSON(rec)
	s.withProgress(r, rec, &d)
	writeJSON(w, http.StatusOK, d)
	return nil
}
