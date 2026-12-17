package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/compose"
)

// Status is where a deployment stands.
type Status string

// A deployment starts pending, usually runs, and ends in one final status.
const (
	StatusPending    Status = "pending"    // created, not yet registered with Nomad
	StatusRunning    Status = "running"    // registered; Nomad is rolling it out
	StatusHealthy    Status = "healthy"    // final: the rollout succeeded
	StatusFailed     Status = "failed"     // final: it failed (before or during the rollout)
	StatusReverted   Status = "reverted"   // final: it failed and Nomad rolled back to the previous version
	StatusSuperseded Status = "superseded" // final: a newer deploy replaced it mid-rollout
)

// allowedNext lists the statuses each status may change to. Final statuses
// have no entry, so nothing can change them.
var allowedNext = map[Status][]Status{
	StatusPending: {StatusRunning, StatusFailed, StatusSuperseded},
	StatusRunning: {StatusRunning, StatusHealthy, StatusFailed, StatusReverted, StatusSuperseded},
}

// DeploymentRecord is a stored deployment.
type DeploymentRecord struct {
	Deployment app.Deployment
	AppID      string
	Status     Status
	JobVersion *uint64 // nil until Nomad registers the job
	Warnings   []app.Warning
	Error      string
	// Definition is the app as this deployment deployed it, secret values
	// left out. nil for deployments recorded before feature 011.
	Definition *app.App
	// Compose is the app's kept Compose file when this deployment ran, secret
	// values left out. nil for deployments not made from a file and for those
	// recorded before feature 015.
	Compose *compose.Request
	// Source is the deployment this one redeployed, or "".
	Source string
	// SourceApp is the app Source belongs to when that is another app: the
	// deployment is a promotion from there. "" for a redeploy of the app's own
	// deployment and for no source at all.
	SourceApp string
	// SourceEnvironment is the environment SourceApp is in ("" when SourceApp
	// is), which is what "promoted from staging" says.
	SourceEnvironment string
	// Build is the deployment's build (without its log: GetBuild has it); nil
	// when the deployment didn't build (feature 050).
	Build *BuildRecord
	// Place is where the deployment's app is: the stored place, read with the
	// record so a list of deployments across apps names project and
	// environment without a lookup per row.
	Place     app.Place
	CreatedAt time.Time
	// RegisteredAt is when Nomad accepted the job (the first update that gave
	// the deployment its job version); nil until then, and for deployments
	// recorded before feature 021.
	RegisteredAt *time.Time
	UpdatedAt    time.Time
	// Markers is the deployment ID each service's group was registered with
	// (service name to ID): this deployment's own for a service whose copies it
	// replaced, an earlier one's for a service it left alone. nil until Nomad
	// accepted the job and for deployments recorded before task sg56. An empty,
	// non-nil map is not stored: a deployment always has at least one service.
	Markers map[string]string
	// ImageUpdate is the update this deployment made, when it was an update of
	// images (feature 066): which services moved to which image. nil for every
	// other deployment.
	ImageUpdate *app.ImageUpdate
}

// Replaced says which services' copies the deployment replaced: those whose
// marker is its own ID, sorted. known is false when the markers aren't
// recorded (see Markers); then nothing can be said. known with no services
// means the deployment changed nothing.
func (r DeploymentRecord) Replaced() (services []string, known bool) {
	if r.Markers == nil {
		return nil, false
	}
	services = []string{}
	for name, id := range r.Markers {
		if id == r.Deployment.ID {
			services = append(services, name)
		}
	}
	slices.Sort(services)
	return services, true
}

// DeploymentUpdate changes a deployment. Zero values keep what's stored.
type DeploymentUpdate struct {
	Status     Status            // required
	JobVersion *uint64           // nil keeps the stored value
	Digests    map[string]string // nil keeps the stored value
	Warnings   []app.Warning     // nil keeps the stored value
	Error      string            // "" keeps the stored value, except that a pending deployment that starts running loses its error (NoteDeploymentError)
	Markers    map[string]string // nil keeps the stored value
}

// CreateDeployment records a new, pending deployment of an existing app,
// with the definition it deploys (stored without secret values; nil stores
// none), the Compose file the app keeps (file, likewise without secret
// values; nil stores none) and the deployment it redeploys (source, or "").
// d.Origin, d.TokenName, d.Refresh and d.Hardened, when set, are recorded too. None of them changes afterwards. source may name a deployment of another app
// (a promotion); the record then has SourceApp.
func (s *Store) CreateDeployment(ctx context.Context, appID string, d app.Deployment, definition *app.App, file *compose.Request, source string) (DeploymentRecord, error) {
	return s.createDeployment(ctx, appID, d, definition, file, source, nil)
}

// createDeployment is CreateDeployment, and with a build also writes the
// deployment's queued build row in the same transaction, so a deployment that
// waits for its build is never without it.
func (s *Store) createDeployment(ctx context.Context, appID string, d app.Deployment, definition *app.App, file *compose.Request, source string, build *BuildRecord) (DeploymentRecord, error) {
	if d.ID == "" {
		return DeploymentRecord{}, errors.New("create deployment: ID is required")
	}
	digests, err := json.Marshal(d.Digests)
	if err != nil {
		return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
	}
	var def, src, origin, tokenName, actor sql.NullString
	if d.TokenName != "" {
		tokenName = sql.NullString{String: d.TokenName, Valid: true}
	}
	if d.Actor != "" {
		actor = sql.NullString{String: d.Actor, Valid: true}
	}
	refresh := boolInt(d.Refresh)
	if d.Origin != nil && !d.Origin.IsZero() {
		doc, err := json.Marshal(d.Origin)
		if err != nil {
			return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
		}
		origin = sql.NullString{String: string(doc), Valid: true}
	}
	if definition != nil {
		doc, err := json.Marshal(definition.WithoutSecretValues())
		if err != nil {
			return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
		}
		def = sql.NullString{String: string(doc), Valid: true}
	}
	kept, err := composeColumn(file)
	if err != nil {
		return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
	}
	if source != "" {
		src = sql.NullString{String: source, Valid: true}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
	}
	defer tx.Rollback() // does nothing once Commit succeeds

	if ok, err := exists(ctx, tx, "SELECT 1 FROM apps WHERE id = ?", appID); err != nil {
		return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
	} else if !ok {
		return DeploymentRecord{}, fmt.Errorf("create deployment %q: app %q: %w", d.ID, appID, ErrNotFound)
	}
	if ok, err := exists(ctx, tx, "SELECT 1 FROM deployments WHERE id = ?", d.ID); err != nil {
		return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
	} else if ok {
		return DeploymentRecord{}, fmt.Errorf("deployment %q: %w", d.ID, ErrAlreadyExists)
	}

	now := formatTime(s.now())
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO deployments (id, app_id, trigger, digests, status, definition, compose, source_deployment, origin, token_name, actor, refresh, hardened, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, appID, string(d.Trigger), string(digests), string(StatusPending), def, kept, src, origin, tokenName, actor, refresh, boolInt(d.Hardened), now, now); err != nil {
		return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
	}
	if build != nil {
		if err := insertBuild(ctx, tx, *build, d.ID, appID, s.now()); err != nil {
			return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return DeploymentRecord{}, fmt.Errorf("create deployment %q: %w", d.ID, err)
	}
	return s.GetDeployment(ctx, d.ID)
}

// GetDeployment returns the deployment with the given ID, or ErrNotFound.
func (s *Store) GetDeployment(ctx context.Context, id string) (DeploymentRecord, error) {
	return getDeployment(ctx, s.db, id)
}

// UpdateDeployment changes a deployment's status and, optionally, its job
// version, digests, warnings and error. A status change the lifecycle doesn't allow
// returns ErrInvalidTransition and changes nothing.
func (s *Store) UpdateDeployment(ctx context.Context, id string, u DeploymentUpdate) (DeploymentRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return DeploymentRecord{}, fmt.Errorf("update deployment %q: %w", id, err)
	}
	defer tx.Rollback()

	// Reading and writing in one transaction means nobody can change the
	// status between the check and the update.
	cur, err := getDeployment(ctx, tx, id)
	if err != nil {
		return DeploymentRecord{}, err
	}
	if !slices.Contains(allowedNext[cur.Status], u.Status) {
		return DeploymentRecord{}, fmt.Errorf("deployment %q: %s -> %q: %w", id, cur.Status, u.Status, ErrInvalidTransition)
	}

	jobVersion := cur.JobVersion
	if u.JobVersion != nil {
		jobVersion = u.JobVersion
	}
	digests := cur.Deployment.Digests
	if u.Digests != nil {
		digests = u.Digests
	}
	warnings := cur.Warnings
	if u.Warnings != nil {
		warnings = u.Warnings
	}
	errText := cur.Error
	switch {
	case u.Error != "":
		errText = u.Error
	case cur.Status == StatusPending && u.Status == StatusRunning:
		// A pending record holds an error only from NoteDeploymentError: Nomad's answer to
		// the register was lost, and the deployment has now been found there.
		errText = ""
	}
	markers := cur.Markers
	if u.Markers != nil {
		markers = u.Markers
	}
	var markersJSON sql.NullString
	if markers != nil {
		doc, err := json.Marshal(markers)
		if err != nil {
			return DeploymentRecord{}, fmt.Errorf("update deployment %q: %w", id, err)
		}
		markersJSON = sql.NullString{String: string(doc), Valid: true}
	}
	digestsJSON, err := json.Marshal(digests)
	if err != nil {
		return DeploymentRecord{}, fmt.Errorf("update deployment %q: %w", id, err)
	}
	warningsJSON, err := json.Marshal(warnings)
	if err != nil {
		return DeploymentRecord{}, fmt.Errorf("update deployment %q: %w", id, err)
	}

	// The first update that brings a job version is the moment Nomad accepted the job.
	now := formatTime(s.now())
	registered := sql.NullString{}
	if cur.RegisteredAt != nil {
		registered = sql.NullString{String: formatTime(*cur.RegisteredAt), Valid: true}
	} else if cur.JobVersion == nil && jobVersion != nil {
		registered = sql.NullString{String: now, Valid: true}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE deployments
		SET status = ?, job_version = ?, digests = ?, warnings = ?, error = ?, registered_at = ?, markers = ?, updated_at = ?
		WHERE id = ?`,
		string(u.Status), jobVersion, string(digestsJSON), string(warningsJSON), errText, registered, markersJSON, now, id); err != nil {
		return DeploymentRecord{}, fmt.Errorf("update deployment %q: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return DeploymentRecord{}, fmt.Errorf("update deployment %q: %w", id, err)
	}
	return s.GetDeployment(ctx, id)
}

// NoteDeploymentError stores text as the error of a pending deployment and changes nothing
// else: its register ran out of time, and the record says so while Caravana looks for the job
// in Nomad. The next write that gives it a status takes the error with it (a running one
// clears it). A deployment that isn't pending is ErrInvalidTransition; an unknown one is
// ErrNotFound.
func (s *Store) NoteDeploymentError(ctx context.Context, id, text string) (DeploymentRecord, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE deployments SET error = ?, updated_at = ? WHERE id = ? AND status = ?`,
		text, formatTime(s.now()), id, string(StatusPending))
	if err != nil {
		return DeploymentRecord{}, fmt.Errorf("note error of deployment %q: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		cur, err := s.GetDeployment(ctx, id)
		if err != nil {
			return DeploymentRecord{}, err
		}
		return DeploymentRecord{}, fmt.Errorf("deployment %q is %s, not pending: %w", id, cur.Status, ErrInvalidTransition)
	}
	return s.GetDeployment(ctx, id)
}

// SetDeploymentOrigin records where a deployment came from when it didn't say
// at creation: a deployment of a built service knows its commit only once the
// build has cloned it (feature 050). A deployment that already has an origin
// keeps it (the CI's wins), and nothing happens; an unknown deployment is
// ErrNotFound.
func (s *Store) SetDeploymentOrigin(ctx context.Context, id string, origin app.Origin) error {
	doc, err := json.Marshal(origin)
	if err != nil {
		return fmt.Errorf("set origin of deployment %q: %w", id, err)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE deployments SET origin = ? WHERE id = ? AND origin IS NULL`, string(doc), id)
	if err != nil {
		return fmt.Errorf("set origin of deployment %q: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if ok, err := exists(ctx, s.db, "SELECT 1 FROM deployments WHERE id = ?", id); err != nil {
			return fmt.Errorf("set origin of deployment %q: %w", id, err)
		} else if !ok {
			return fmt.Errorf("deployment %q: %w", id, ErrNotFound)
		}
	}
	return nil
}

// ListDeployments returns an app's newest deployments, newest first: at most
// limit of them, or all of them when limit is 0 or less. An unknown app is
// ErrNotFound; an app without deployments gives an empty list.
func (s *Store) ListDeployments(ctx context.Context, appID string, limit int) ([]DeploymentRecord, error) {
	if ok, err := exists(ctx, s.db, "SELECT 1 FROM apps WHERE id = ?", appID); err != nil {
		return nil, fmt.Errorf("list deployments of %q: %w", appID, err)
	} else if !ok {
		return nil, fmt.Errorf("list deployments: app %q: %w", appID, ErrNotFound)
	}
	if limit <= 0 {
		limit = -1 // SQLite: no limit
	}
	// rowid breaks ties between deployments created in the same instant.
	out, err := s.queryDeployments(ctx,
		"SELECT "+deploymentColumns+" FROM "+deploymentSource+" WHERE app_id = ? ORDER BY created_at DESC, seq DESC LIMIT ?",
		appID, limit)
	if err != nil {
		return nil, fmt.Errorf("list deployments of %q: %w", appID, err)
	}
	return out, nil
}

// ListDeploymentsBefore returns an app's deployments created before the given
// time, newest first, at most limit of them: the next page after one that
// ended at before. A limit below 1 returns none (the caller validates it, and
// "everything" would be a surprise). An unknown app is ErrNotFound.
func (s *Store) ListDeploymentsBefore(ctx context.Context, appID string, before time.Time, limit int) ([]DeploymentRecord, error) {
	if ok, err := exists(ctx, s.db, "SELECT 1 FROM apps WHERE id = ?", appID); err != nil {
		return nil, fmt.Errorf("list deployments of %q before %s: %w", appID, formatTime(before), err)
	} else if !ok {
		return nil, fmt.Errorf("list deployments: app %q: %w", appID, ErrNotFound)
	}
	if limit < 1 {
		return []DeploymentRecord{}, nil
	}
	out, err := s.queryDeployments(ctx,
		"SELECT "+deploymentColumns+" FROM "+deploymentSource+" WHERE app_id = ? AND created_at < ? ORDER BY created_at DESC, seq DESC LIMIT ?",
		appID, formatTime(before), limit)
	if err != nil {
		return nil, fmt.Errorf("list deployments of %q before %s: %w", appID, formatTime(before), err)
	}
	if out == nil {
		out = []DeploymentRecord{}
	}
	return out, nil
}

// LatestDeployments returns each app's newest deployment, keyed by app ID.
// Apps without deployments have no entry. Deployments created in the same
// instant are ordered by ID, so the answer never depends on row order. It is
// one query, so the Apps page costs one read however many apps there are.
func (s *Store) LatestDeployments(ctx context.Context) (map[string]DeploymentRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+deploymentColumns+` FROM (
			SELECT `+deploymentColumns+`,
				ROW_NUMBER() OVER (PARTITION BY app_id ORDER BY created_at DESC, id) AS n
			FROM `+deploymentSource+`
		) WHERE n = 1`)
	if err != nil {
		return nil, fmt.Errorf("latest deployments: %w", err)
	}
	defer rows.Close()

	out := map[string]DeploymentRecord{}
	for rows.Next() {
		rec, err := scanDeployment(rows)
		if err != nil {
			return nil, fmt.Errorf("latest deployments: %w", err)
		}
		out[rec.AppID] = rec
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("latest deployments: %w", err)
	}
	return out, nil
}

// ListRecentDeployments returns the newest deployments across all apps,
// newest first, at most limit of them. A limit below 1 returns none: callers
// validate it, and "no limit" across every app would be a surprise. The
// deployments_by_time index serves the ordering.
func (s *Store) ListRecentDeployments(ctx context.Context, limit int) ([]DeploymentRecord, error) {
	if limit < 1 {
		return []DeploymentRecord{}, nil
	}
	out, err := s.queryDeployments(ctx,
		"SELECT "+deploymentColumns+" FROM "+deploymentSource+" ORDER BY created_at DESC, id LIMIT ?", limit)
	if err != nil {
		return nil, fmt.Errorf("list recent deployments: %w", err)
	}
	if out == nil {
		out = []DeploymentRecord{}
	}
	return out, nil
}

// ListRecentDeploymentsIn is ListRecentDeployments for the apps of one project
// and environment (feature 027.5): the newest deployments of the place, newest
// first, at most limit of them. It filters in SQL, so an environment whose
// deployments are old still lists them, which cutting down the global list
// would not. A limit below 1 returns none.
func (s *Store) ListRecentDeploymentsIn(ctx context.Context, project, environment string, limit int) ([]DeploymentRecord, error) {
	if limit < 1 {
		return []DeploymentRecord{}, nil
	}
	out, err := s.queryDeployments(ctx,
		"SELECT "+deploymentColumns+" FROM "+deploymentSource+" WHERE project = ? AND environment = ? ORDER BY created_at DESC, id LIMIT ?",
		project, environment, limit)
	if err != nil {
		return nil, fmt.Errorf("list recent deployments of %s/%s: %w", project, environment, err)
	}
	if out == nil {
		out = []DeploymentRecord{}
	}
	return out, nil
}

// terminalStatuses lists the final statuses, derived from allowedNext: a
// status some other status may change to and that itself has no way out. The
// list is sorted, so the SQL built from it never changes between calls.
func terminalStatuses() []Status {
	var out []Status
	for _, nexts := range allowedNext {
		for _, n := range nexts {
			if _, hasWayOut := allowedNext[n]; !hasWayOut && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	slices.Sort(out)
	return out
}

// ListDeploymentsIn returns every deployment of the apps in project and
// environment that overlaps [from, to] (both ends inclusive): it was created
// in the range, or it ended in it. A deployment ended when it reached a final
// status, and for those UpdatedAt is the end (there is no finishedAt column),
// so a deployment still running is listed only by its start. Oldest first by
// creation, then by ID. An empty result is nil.
func (s *Store) ListDeploymentsIn(ctx context.Context, project, environment string, from, to time.Time) ([]DeploymentRecord, error) {
	final := terminalStatuses()
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(final)), ", ")
	f, t := formatTime(from), formatTime(to)
	args := []any{project, environment, f, t, f, t}
	for _, st := range final {
		args = append(args, string(st))
	}
	out, err := s.queryDeployments(ctx,
		"SELECT "+deploymentColumns+" FROM "+deploymentSource+` WHERE project = ? AND environment = ?
		AND ((created_at >= ? AND created_at <= ?) OR (updated_at >= ? AND updated_at <= ? AND status IN (`+marks+`)))
		ORDER BY created_at, seq`, args...)
	if err != nil {
		return nil, fmt.Errorf("list deployments of %s/%s in %s..%s: %w", project, environment, f, t, err)
	}
	return out, nil
}

// ListUnfinishedDeployments returns every deployment still pending or
// running, oldest first. On startup the deploy flow picks them up again.
func (s *Store) ListUnfinishedDeployments(ctx context.Context) ([]DeploymentRecord, error) {
	out, err := s.queryDeployments(ctx,
		"SELECT "+deploymentColumns+" FROM "+deploymentSource+" WHERE status IN (?, ?) ORDER BY created_at, seq",
		string(StatusPending), string(StatusRunning))
	if err != nil {
		return nil, fmt.Errorf("list unfinished deployments: %w", err)
	}
	return out, nil
}

// LatestHealthyDeployment returns appID's newest healthy deployment: what
// Nomad is running for it. ErrNotFound when it has none.
func (s *Store) LatestHealthyDeployment(ctx context.Context, appID string) (DeploymentRecord, error) {
	recs, err := s.queryDeployments(ctx,
		"SELECT "+deploymentColumns+" FROM "+deploymentSource+" WHERE app_id = ? AND status = ? ORDER BY created_at DESC, seq DESC LIMIT 1",
		appID, string(StatusHealthy))
	if err != nil {
		return DeploymentRecord{}, fmt.Errorf("latest healthy deployment of %q: %w", appID, err)
	}
	if len(recs) == 0 {
		return DeploymentRecord{}, fmt.Errorf("latest healthy deployment of %q: %w", appID, ErrNotFound)
	}
	return recs[0], nil
}

// queryDeployments runs a query returning deploymentColumns rows.
func (s *Store) queryDeployments(ctx context.Context, query string, args ...any) ([]DeploymentRecord, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DeploymentRecord
	for rows.Next() {
		rec, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

const deploymentColumns = "id, app_id, trigger, digests, status, job_version, warnings, error, definition, compose, source_deployment, created_at, updated_at, source_app, source_environment, project, environment, app_name, origin, token_name, actor, registered_at, refresh, build, markers, image_update, hardened"

// deploymentSource is what every read of deployments selects from: the table
// plus
//   - source_app, the app of the deployment this one redeployed or was promoted
//     from (empty when it has no source or the source is the same app), and
//     source_environment, that app's environment;
//   - project, environment and app_name, the place of the deployment's app;
//   - build, the deployment's build as one JSON object without its log
//     (buildSummaryJSON; NULL when it didn't build), so a list of deployments
//     carries the Build stage in the same query;
//   - seq, the table's rowid, which breaks ties between rows created in the same
//     instant (a derived table has no rowid of its own).
//
// Each lookup is by a primary key, so one index probe per row returned. An app
// the apps table doesn't have (it can't happen: deleting an app deletes its
// deployments) reads as Default's production under its ID.
const deploymentSource = `(SELECT d.*, d.rowid AS seq,
	COALESCE((SELECT s.app_id FROM deployments s WHERE s.id = d.source_deployment AND s.app_id != d.app_id), '') AS source_app,
	COALESCE((SELECT sa.environment FROM deployments s JOIN apps sa ON sa.id = s.app_id
		WHERE s.id = d.source_deployment AND s.app_id != d.app_id), '') AS source_environment,
	COALESCE((SELECT a.project FROM apps a WHERE a.id = d.app_id), 'default') AS project,
	COALESCE((SELECT a.environment FROM apps a WHERE a.id = d.app_id), 'production') AS environment,
	COALESCE((SELECT a.app_name FROM apps a WHERE a.id = d.app_id), d.app_id) AS app_name,
	(SELECT ` + buildSummaryJSON + ` FROM builds b WHERE b.deployment_id = d.id) AS build
	FROM deployments d)`

// querier is what *sql.DB and *sql.Tx have in common, so the same read works
// inside and outside a transaction.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func getDeployment(ctx context.Context, q querier, id string) (DeploymentRecord, error) {
	row := q.QueryRowContext(ctx, "SELECT "+deploymentColumns+" FROM "+deploymentSource+" WHERE id = ?", id)
	rec, err := scanDeployment(row)
	if errors.Is(err, sql.ErrNoRows) {
		return DeploymentRecord{}, fmt.Errorf("deployment %q: %w", id, ErrNotFound)
	}
	if err != nil {
		return DeploymentRecord{}, fmt.Errorf("get deployment %q: %w", id, err)
	}
	return rec, nil
}

// scanDeployment reads one row of deploymentColumns. *sql.Row and *sql.Rows
// both have Scan.
func scanDeployment(row interface{ Scan(...any) error }) (DeploymentRecord, error) {
	var (
		rec                                DeploymentRecord
		trigger, digests, status, warnings string
		created, updated                   string
		jobVersion                         sql.NullInt64
		definition, kept, source, origin   sql.NullString
		tokenName, registered, build       sql.NullString
		actor, markers, imageUpdate        sql.NullString
		refresh, hardened                  int
	)
	if err := row.Scan(&rec.Deployment.ID, &rec.AppID, &trigger, &digests, &status, &jobVersion,
		&warnings, &rec.Error, &definition, &kept, &source, &created, &updated, &rec.SourceApp, &rec.SourceEnvironment,
		&rec.Place.Project, &rec.Place.Environment, &rec.Place.Name, &origin, &tokenName, &actor, &registered, &refresh, &build, &markers, &imageUpdate, &hardened); err != nil {
		return DeploymentRecord{}, err
	}
	rec.Deployment.Trigger = app.Trigger(trigger)
	rec.Status = Status(status)
	if jobVersion.Valid {
		rec.JobVersion = new(uint64(jobVersion.Int64))
	}
	if err := json.Unmarshal([]byte(digests), &rec.Deployment.Digests); err != nil {
		return DeploymentRecord{}, fmt.Errorf("decode digests: %w", err)
	}
	if err := json.Unmarshal([]byte(warnings), &rec.Warnings); err != nil {
		return DeploymentRecord{}, fmt.Errorf("decode warnings: %w", err)
	}
	if definition.Valid {
		rec.Definition = new(app.App)
		if err := json.Unmarshal([]byte(definition.String), rec.Definition); err != nil {
			return DeploymentRecord{}, fmt.Errorf("decode definition: %w", err)
		}
	}
	if kept.Valid {
		rec.Compose = new(compose.Request)
		if err := json.Unmarshal([]byte(kept.String), rec.Compose); err != nil {
			return DeploymentRecord{}, fmt.Errorf("decode compose file: %w", err)
		}
	}
	if origin.Valid {
		rec.Deployment.Origin = new(app.Origin)
		if err := json.Unmarshal([]byte(origin.String), rec.Deployment.Origin); err != nil {
			return DeploymentRecord{}, fmt.Errorf("decode origin: %w", err)
		}
	}
	rec.Deployment.TokenName = tokenName.String
	rec.Deployment.Actor = actor.String
	rec.Deployment.Refresh = refresh == 1
	rec.Deployment.Hardened = hardened == 1
	if registered.Valid {
		t, err := parseTime(registered.String)
		if err != nil {
			return DeploymentRecord{}, err
		}
		rec.RegisteredAt = &t
	}
	rec.Source = source.String
	var err error
	if markers.Valid {
		if err := json.Unmarshal([]byte(markers.String), &rec.Markers); err != nil {
			return DeploymentRecord{}, fmt.Errorf("decode markers: %w", err)
		}
	}
	if imageUpdate.Valid {
		rec.ImageUpdate = new(app.ImageUpdate)
		if err := json.Unmarshal([]byte(imageUpdate.String), rec.ImageUpdate); err != nil {
			return DeploymentRecord{}, fmt.Errorf("decode image update: %w", err)
		}
	}
	if build.Valid {
		if rec.Build, err = decodeBuildSummary(build.String); err != nil {
			return DeploymentRecord{}, err
		}
	}
	if rec.CreatedAt, err = parseTime(created); err != nil {
		return DeploymentRecord{}, err
	}
	if rec.UpdatedAt, err = parseTime(updated); err != nil {
		return DeploymentRecord{}, err
	}
	return rec, nil
}

// exists reports whether query returns a row.
func exists(ctx context.Context, q querier, query string, args ...any) (bool, error) {
	var one int
	err := q.QueryRowContext(ctx, query, args...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
