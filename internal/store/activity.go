package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// The activity feed (feature 027): what happened on the host and to the apps on
// it, read from the records Caravana already keeps. The store gives plain rows;
// the words are the service's job. No row holds command output, a command's
// arguments, an env value or a secret: an app action carries its program (the
// command's first word) and its exit code, and nothing else.

// The tables an activity row can come from.
const (
	ActivityDeployment = "deployments"      // two rows per deployment: Phase "started", then "ended" once it is over
	ActivityAction     = "app_actions"      // Label is the action: stop, start, restart, run, terminal or scale; a scale's Detail is JSON {from, to, reason}
	ActivityBackup     = "backups"          // Label is the engine; At is its end, or its start while it runs
	ActivityRestore    = "restores"         // likewise
	ActivitySchedule   = "schedule_runs"    // only runs that failed or were stopped at their limit; Label is the schedule's name
	ActivityProblem    = "problem_events"   // Label is the attention kind, Program the item's key (kind|app|service|subject), Status the change, Detail the sentence as JSON parts
	ActivityHost       = "host_events"      // Label is the kind (boot, version, os_packages), Detail its JSON
	ActivityCleanup    = "image_cleanups"   // a finished clean-up of a server's unused images (feature 045): Service the server's name, Status done/failed/lost, Trigger owner/schedule, ExitCode the images removed, Version the bytes freed, Detail the volumes removed as text
	ActivityDeletion   = "volume_deletions" // a finished deletion of an orphan volume: AppID the app it read as, Service the server's name, Label the volume, Status done/failed, Version its bytes, Detail the archive object
	ActivityUpdate     = "update_runs"      // a finished update of Caravana (feature 030): Status its state, Label the version, Program the version it left, Error the reason, Detail the token name
)

// ServerProblemKinds are the needs-you kinds about the server itself: the host
// (disk, OS updates) and its copies (out of memory, crash loops). ListActivity's
// serverOnly keeps their problem events and drops the rest.
var ServerProblemKinds = []string{
	"disk_nearly_full", "server_cpu_high", "server_memory_high", "os_reboot_required", "os_security_updates", // the host
	"out_of_memory", "restarting", // the copies on it
	"caravana_update_failed",                     // an update of Caravana that didn't go through (feature 030)
	"server_down", "server_certificate_expiring", // a server of the cluster (feature 031)
	"server_ssh_password_login", "server_port_open", // what a server exposes (feature 069)
}

// OpenedProblemKinds are the needs-you kinds whose "opened" (and "worsened") entry the feed
// lists: the ones with no record of their own in it. A failed deploy, a failed schedule run, a
// failed backup or restore are rows of their own (deploy, schedule, backup, restore), so a second
// "needs you" row for the same event would say it twice. A "resolved" entry is listed for every
// kind: nothing else says that the trouble is over.
var OpenedProblemKinds = []string{
	"disk_nearly_full", "server_cpu_high", "server_memory_high", "unhealthy", "restarting", "out_of_memory",
	"domain_dns_elsewhere", "domain_cert_expiring", "domain_cert_refused",
	"os_reboot_required", "os_security_updates", "no_backup_destination",
	"server_down", "server_certificate_expiring",
	"server_ssh_password_login", "server_port_open", // feature 069; no row of their own
	"scale_at_max",
	"image_vulnerable",
	"caravana_image_vulnerable",                                   // one of Caravana's own images (feature 065); no row of its own
	"backup_copy_failed",                                          // a copy of a backup isn't a row of the feed (feature 052)
	"self_backup_no_key", "self_backup_failed", "self_backup_old", // Caravana's own backup has no row of its own in it (feature 063)
}

// ImageFindingsKey is the key of the feed's events about an app's image findings: one when the
// app's first fixable finding appears, one when its last goes. The needs-you items and the
// notifications stay one per package (image_vulnerable|<app>|<service>|<package>); the feed lists
// only these. The feed's query tells them apart by the key's end ("||"), which holds because a per-package
// key never has an empty service or package: every image_vulnerable item names both.
func ImageFindingsKey(appID string) string {
	return ProblemImageVulnerable + "|" + appID + "||"
}

// ActivityRow is one row of the feed. Which fields are filled depends on
// Source; the others are empty.
type ActivityRow struct {
	Source string // one of the Activity constants: the table the row is from
	// RowID is the row's ID in that table (a backup's is "<app>/<id>", an event's
	// is its number). With Source and Phase it identifies the entry for good.
	RowID string
	// Phase tells a deployment's two entries apart: "started" or "ended".
	Phase string
	At    time.Time
	// AppID and Place name the app; both are empty for the host's own rows.
	AppID string
	Place app.Place

	Service string
	// Status is the row's status as stored: a deployment's, an action's, a
	// backup's, a schedule run's; for a problem event, its change (opened,
	// worsened, resolved).
	Status  string
	Trigger string
	Label   string // see the Activity constants
	// Program is a command's first word (an action's), or the shell a terminal
	// asked for. Never the arguments.
	Program  string
	ExitCode *int
	// Version is a deployment's Nomad job version, nil until it registered.
	Version *int64
	// Error is why a deployment, an action or a schedule run failed, in
	// Caravana's words.
	Error string
	// Detail is JSON or a sentence the row came with: a deployment's origin (the
	// CI details), a schedule run's stop reason, a problem event's sentence as
	// JSON parts ([{"text","mono"}]; never empty), a host event's JSON.
	Detail string
}

// activitySQL is the feed: one UNION ALL over the sources, each cut to
// ?1 (a stored time; empty means no cut) and, with ?2 = 1, to what concerns the
// server. ?3 is the limit. Problem events are listed when they resolve a problem
// of any kind, and when they open or worsen one of OpenedProblemKinds only; an
// image_vulnerable event only when it is about a whole app (ImageFindingsKey). Every branch has the same twelve columns.
const activitySQL = `
SELECT u.source, u.row_id, u.phase, u.at, u.app_id, COALESCE(a.project, ''), COALESCE(a.environment, ''), COALESCE(a.app_name, ''),
       u.service, u.status, u.trigger, u.label, u.program, u.exit_code, u.version, u.error, u.detail
FROM (
  SELECT 'deployments' AS source, id AS row_id, 'started' AS phase, created_at AS at, app_id,
         '' AS service, status, trigger, '' AS label, '' AS program, NULL AS exit_code, job_version AS version,
         error, COALESCE(origin, '') AS detail
  FROM deployments WHERE ?2 = 0 AND (?1 = '' OR created_at < ?1)
  UNION ALL
  SELECT 'deployments', id, 'ended', updated_at, app_id,
         '', status, trigger, '', '', NULL, job_version,
         error, COALESCE(origin, '')
  FROM deployments WHERE ?2 = 0 AND status IN ('healthy', 'failed', 'reverted', 'superseded') AND (?1 = '' OR updated_at < ?1)
  UNION ALL
  SELECT 'app_actions', id, '', started_at, app_id,
         service, status, trigger, action, program, exit_code, NULL,
         error, CASE WHEN action = 'scale' THEN json_object('from', from_count, 'to', to_count, 'reason', reason) ELSE '' END
  FROM app_actions WHERE (?2 = 0 OR action = 'restart') AND (?1 = '' OR started_at < ?1)
  UNION ALL
  SELECT 'backups', app_id || '/' || id, '', COALESCE(finished_at, started_at), app_id,
         service, status, '', engine, '', NULL, NULL,
         '', ''
  FROM backups WHERE ?2 = 0 AND (?1 = '' OR COALESCE(finished_at, started_at) < ?1)
  UNION ALL
  SELECT 'restores', id, '', COALESCE(finished_at, created_at), app_id,
         service, status, '', engine, '', NULL, NULL,
         '', ''
  FROM restores WHERE ?2 = 0 AND (?1 = '' OR COALESCE(finished_at, created_at) < ?1)
  UNION ALL
  SELECT 'schedule_runs', r.id, '', COALESCE(r.finished_at, r.started_at), r.app_id,
         r.service, r.status, r.trigger, s.name, '', r.exit_code, NULL,
         COALESCE(r.error, ''), COALESCE(r.stop_reason, '')
  FROM schedule_runs r JOIN schedules s ON s.id = r.schedule_id
  WHERE ?2 = 0 AND r.status IN ('failed', 'stopped_at_limit') AND (?1 = '' OR COALESCE(r.finished_at, r.started_at) < ?1)
  UNION ALL
  SELECT 'problem_events', CAST(id AS TEXT), '', at, app_id,
         '', change, '', kind, key, NULL, NULL,
         '', COALESCE(NULLIF(sentence, ''), json_array(json_object('text', summary, 'mono', json('false'))))
  FROM problem_events WHERE (?2 = 0 OR kind IN (%s)) AND (change = 'resolved' OR kind IN (%s)) AND (?1 = '' OR at < ?1)
    -- image findings are one line per app (key image_vulnerable|<app>||), never one per package (an older event's key ends in the package)
    AND NOT (kind = 'image_vulnerable' AND key NOT LIKE '%%||')
  UNION ALL
  SELECT 'host_events', CAST(id AS TEXT), '', at, '',
         '', '', '', kind, '', NULL, NULL,
         '', detail
  FROM host_events WHERE (?1 = '' OR at < ?1)
    AND NOT (kind = 'version' AND COALESCE(json_extract(detail, '$.from'), '') = '')
    -- the version change an update that went through explains is told by that run's own row
    AND NOT (kind = 'version' AND EXISTS (SELECT 1 FROM update_runs ur
        WHERE ur.state = 'updated' AND ur.version = json_extract(host_events.detail, '$.to')
          AND abs(julianday(ur.finished_at) - julianday(host_events.at)) <= 1.0 / 24))
  UNION ALL
  SELECT 'update_runs', id, '', COALESCE(finished_at, requested_at), '',
         '', state, trigger, version, from_version, NULL, NULL,
         reason, token_name
  FROM update_runs WHERE state NOT IN ('requested', 'running') AND (?1 = '' OR COALESCE(finished_at, requested_at) < ?1)
  UNION ALL
  -- about a server, so the server-only feed keeps them
  SELECT 'image_cleanups', id, '', COALESCE(finished_at, requested_at), '',
         server_name, status, trigger, '', '', images_removed, bytes_freed,
         error, CAST(volumes_removed AS TEXT)
  FROM image_cleanups WHERE status IN ('done', 'failed', 'lost') AND (?1 = '' OR COALESCE(finished_at, requested_at) < ?1)
  UNION ALL
  SELECT 'volume_deletions', id, '', COALESCE(finished_at, requested_at), app_id,
         server_name, status, trigger, volume, '', NULL, bytes,
         error, archive_object
  FROM volume_deletions WHERE status IN ('done', 'failed') AND (?1 = '' OR COALESCE(finished_at, requested_at) < ?1)
) u
LEFT JOIN apps a ON a.id = u.app_id
ORDER BY u.at DESC, u.source, u.row_id DESC, u.phase
LIMIT ?3`

// ListActivity returns up to limit rows of the feed, newest first. A zero
// before means from the newest; otherwise only rows older than it, which is how
// the next page is read. Rows at exactly the same instant as the last of a page
// are not repeated on the next one, nor guaranteed to be on it, since times
// have nine fraction digits and a clash is not expected.
//
// serverOnly keeps what concerns the server: host events, problem events of
// ServerProblemKinds and restarts of an app. Everything else is left out.
func (s *Store) ListActivity(ctx context.Context, limit int, before time.Time, serverOnly bool) ([]ActivityRow, error) {
	if limit < 1 {
		return nil, fmt.Errorf("list activity: limit %d, want at least 1", limit)
	}
	cut := ""
	if !before.IsZero() {
		cut = formatTime(before)
	}
	server := 0
	if serverOnly {
		server = 1
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(activitySQL, sqlList(ServerProblemKinds), sqlList(OpenedProblemKinds)), cut, server, limit)
	if err != nil {
		return nil, fmt.Errorf("list activity: %w", err)
	}
	defer rows.Close()
	var out []ActivityRow
	for rows.Next() {
		var r ActivityRow
		var at string
		var exit, version sql.NullInt64
		if err := rows.Scan(&r.Source, &r.RowID, &r.Phase, &at, &r.AppID, &r.Place.Project, &r.Place.Environment, &r.Place.Name,
			&r.Service, &r.Status, &r.Trigger, &r.Label, &r.Program, &exit, &version, &r.Error, &r.Detail); err != nil {
			return nil, fmt.Errorf("list activity: %w", err)
		}
		if r.At, err = parseTime(at); err != nil {
			return nil, fmt.Errorf("list activity: %w", err)
		}
		if exit.Valid {
			n := int(exit.Int64)
			r.ExitCode = &n
		}
		if version.Valid {
			r.Version = &version.Int64
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list activity: %w", err)
	}
	return out, nil
}

// sqlList writes words as the inside of an IN (...) list. The words are fixed
// ones of this package, never input.
func sqlList(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = "'" + w + "'"
	}
	return strings.Join(quoted, ", ")
}
