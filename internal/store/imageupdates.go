package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// What an app's automatic image updates may do (feature 066, plan D4).
const (
	ImageAutoOff   = "off"   // never on its own
	ImageAutoTag   = "tag"   // when the tag moved
	ImageAutoPatch = "patch" // when the tag moved or a newer patch version exists
)

// The kinds of a candidate: the stored tag moved, or a newer version tag of the
// same line exists.
const (
	ImageKindTag   = "tag"
	ImageKindPatch = "patch"
	ImageKindMinor = "minor"
)

// ScanTriggerCandidate is the trigger of a scan queued for a candidate image.
const ScanTriggerCandidate = "candidate"

// ImageUpdateSettings is what the owner chose for updating one app's images.
// It is kept beside the app, never in its document, so saving it moves no
// revision.
type ImageUpdateSettings struct {
	AppID string
	// Auto is ImageAutoOff, ImageAutoTag or ImageAutoPatch.
	Auto string
	// Hour is the UTC hour (0 to 23) automatic updates run in; nil means any hour.
	Hour *int
	// Versions says per service how far to look for a newer version tag:
	// ImageKindPatch or ImageKindMinor. A service not listed gets no version
	// candidates.
	Versions map[string]string
}

// defaultImageUpdateSettings is what an app that never saved any reads as.
func defaultImageUpdateSettings(appID string) ImageUpdateSettings {
	return ImageUpdateSettings{AppID: appID, Auto: ImageAutoOff, Versions: map[string]string{}}
}

// GetImageUpdateSettings returns the app's settings, or the defaults (off, any
// hour, no versions) when it has none. It doesn't check that the app exists.
func (s *Store) GetImageUpdateSettings(ctx context.Context, appID string) (ImageUpdateSettings, error) {
	var (
		auto, versions string
		hour           sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx, `SELECT auto, hour, versions FROM app_image_updates WHERE app_id = ?`, appID).
		Scan(&auto, &hour, &versions)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultImageUpdateSettings(appID), nil
	}
	if err != nil {
		return ImageUpdateSettings{}, fmt.Errorf("get image update settings of %q: %w", appID, err)
	}
	out := ImageUpdateSettings{AppID: appID, Auto: auto, Versions: map[string]string{}}
	if hour.Valid {
		out.Hour = new(int(hour.Int64))
	}
	if err := json.Unmarshal([]byte(versions), &out.Versions); err != nil {
		return ImageUpdateSettings{}, fmt.Errorf("decode image update settings of %q: %w", appID, err)
	}
	if out.Versions == nil {
		out.Versions = map[string]string{}
	}
	return out, nil
}

// SaveImageUpdateSettings stores the settings of an app that exists
// (ErrNotFound otherwise), replacing earlier ones. An invalid value is an
// error; the service checks and words them before it gets here.
func (s *Store) SaveImageUpdateSettings(ctx context.Context, in ImageUpdateSettings) error {
	switch in.Auto {
	case ImageAutoOff, ImageAutoTag, ImageAutoPatch:
	default:
		return fmt.Errorf("save image update settings of %q: auto %q is not off, tag or patch", in.AppID, in.Auto)
	}
	if in.Hour != nil && (*in.Hour < 0 || *in.Hour > 23) {
		return fmt.Errorf("save image update settings of %q: hour %d is not 0 to 23", in.AppID, *in.Hour)
	}
	for service, kind := range in.Versions {
		if kind != ImageKindPatch && kind != ImageKindMinor {
			return fmt.Errorf("save image update settings of %q: service %q: %q is not patch or minor", in.AppID, service, kind)
		}
	}
	versions := in.Versions
	if versions == nil {
		versions = map[string]string{}
	}
	doc, err := json.Marshal(versions)
	if err != nil {
		return fmt.Errorf("save image update settings of %q: %w", in.AppID, err)
	}
	var hour sql.NullInt64
	if in.Hour != nil {
		hour = sql.NullInt64{Int64: int64(*in.Hour), Valid: true}
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO app_image_updates (app_id, auto, hour, versions) VALUES (?, ?, ?, ?)
		ON CONFLICT (app_id) DO UPDATE SET auto = excluded.auto, hour = excluded.hour, versions = excluded.versions`,
		in.AppID, in.Auto, hour, string(doc))
	if isForeignKey(err) {
		return fmt.Errorf("save image update settings of %q: %w", in.AppID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("save image update settings of %q: %w", in.AppID, err)
	}
	return nil
}

// ImageCandidate is a newer image for one service of an app's live deployment.
type ImageCandidate struct {
	AppID, Service string
	// Kind is ImageKindTag, ImageKindPatch or ImageKindMinor.
	Kind string
	// Current is the live pinned image (repo@sha256:…).
	Current string
	// Ref is the image to write in the app: the stored one (a moved tag) or the
	// image with the newer tag.
	Ref string
	// Image is the candidate pinned by digest: what was scanned, and what an
	// update deploys.
	Image string
	// FoundAt is when Image was first seen as the candidate. A zero value on
	// upsert is the store's clock.
	FoundAt time.Time
	// FailedImage is the newest candidate whose update failed ("" when none), and
	// FailedAt when. An update of an image equal to FailedImage is never made on
	// its own.
	FailedImage string
	FailedAt    time.Time
}

const imageCandidateColumns = `app_id, service, kind, current, ref, image, found_at, failed_image, failed_at`

func scanImageCandidate(r interface{ Scan(...any) error }) (ImageCandidate, error) {
	var c ImageCandidate
	var found, failed string
	if err := r.Scan(&c.AppID, &c.Service, &c.Kind, &c.Current, &c.Ref, &c.Image, &found, &c.FailedImage, &failed); err != nil {
		return ImageCandidate{}, err
	}
	var err error
	if c.FoundAt, err = parseTime(found); err != nil {
		return ImageCandidate{}, fmt.Errorf("candidate %s/%s: %w", c.AppID, c.Service, err)
	}
	if c.FailedAt, err = parseTimeOrZero(failed); err != nil {
		return ImageCandidate{}, fmt.Errorf("candidate %s/%s: %w", c.AppID, c.Service, err)
	}
	return c, nil
}

// ListImageCandidates returns the candidates of one app, or of every app when
// appID is "", ordered by app and service.
func (s *Store) ListImageCandidates(ctx context.Context, appID string) ([]ImageCandidate, error) {
	q := `SELECT ` + imageCandidateColumns + ` FROM image_candidates`
	var args []any
	if appID != "" {
		q += ` WHERE app_id = ?`
		args = append(args, appID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY app_id, service`, args...)
	if err != nil {
		return nil, fmt.Errorf("list image candidates: %w", err)
	}
	defer rows.Close()
	var out []ImageCandidate
	for rows.Next() {
		c, err := scanImageCandidate(rows)
		if err != nil {
			return nil, fmt.Errorf("list image candidates: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertImageCandidate stores the candidate of a service of an app that exists
// (ErrNotFound otherwise). FoundAt moves only when Image differs from the stored
// one (a zero FoundAt is the store's clock); a failed image and its time are
// kept whatever the new Image is, since a failure stands until the tag points
// elsewhere, and the caller's FailedImage and FailedAt are ignored.
func (s *Store) UpsertImageCandidate(ctx context.Context, c ImageCandidate) error {
	switch c.Kind {
	case ImageKindTag, ImageKindPatch, ImageKindMinor:
	default:
		return fmt.Errorf("upsert image candidate %s/%s: kind %q is not tag, patch or minor", c.AppID, c.Service, c.Kind)
	}
	if c.FoundAt.IsZero() {
		c.FoundAt = s.now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO image_candidates (app_id, service, kind, current, ref, image, found_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (app_id, service) DO UPDATE SET
			kind = excluded.kind, current = excluded.current, ref = excluded.ref,
			found_at = CASE WHEN image_candidates.image = excluded.image THEN image_candidates.found_at ELSE excluded.found_at END,
			image = excluded.image`,
		c.AppID, c.Service, c.Kind, c.Current, c.Ref, c.Image, formatTime(c.FoundAt))
	if isForeignKey(err) {
		return fmt.Errorf("upsert image candidate %s/%s: %w", c.AppID, c.Service, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("upsert image candidate %s/%s: %w", c.AppID, c.Service, err)
	}
	return nil
}

// ImageHint is the newer version tags found for a service whose version line is
// off: a hint to the owner, never scanned and never a candidate.
type ImageHint struct {
	AppID, Service string
	// Ref is the image reference the service named when the hint was found
	// (louislam/uptime-kuma:2.5.12): a hint is for that image and that tag only.
	Ref string
	// Patch is the newest tag of the same minor, Minor the newest tag of a higher
	// minor in the same major; each "" when there is none.
	Patch, Minor string
	// CheckedAt is when the registry was last read for it. A zero value on upsert
	// is the store's clock.
	CheckedAt time.Time
}

// ListImageHints returns the hints of one app, or of every app when appID is "",
// ordered by app and service.
func (s *Store) ListImageHints(ctx context.Context, appID string) ([]ImageHint, error) {
	q := `SELECT app_id, service, ref, patch, minor, checked_at FROM image_hints`
	var args []any
	if appID != "" {
		q += ` WHERE app_id = ?`
		args = append(args, appID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY app_id, service`, args...)
	if err != nil {
		return nil, fmt.Errorf("list image hints: %w", err)
	}
	defer rows.Close()
	var out []ImageHint
	for rows.Next() {
		var h ImageHint
		var checked string
		if err := rows.Scan(&h.AppID, &h.Service, &h.Ref, &h.Patch, &h.Minor, &checked); err != nil {
			return nil, fmt.Errorf("list image hints: %w", err)
		}
		if h.CheckedAt, err = parseTime(checked); err != nil {
			return nil, fmt.Errorf("image hint %s/%s: %w", h.AppID, h.Service, err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// UpsertImageHint stores the hint of a service of an app that exists
// (ErrNotFound otherwise), replacing the earlier one.
func (s *Store) UpsertImageHint(ctx context.Context, h ImageHint) error {
	if h.CheckedAt.IsZero() {
		h.CheckedAt = s.now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO image_hints (app_id, service, ref, patch, minor, checked_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (app_id, service) DO UPDATE SET
			ref = excluded.ref, patch = excluded.patch, minor = excluded.minor, checked_at = excluded.checked_at`,
		h.AppID, h.Service, h.Ref, h.Patch, h.Minor, formatTime(h.CheckedAt))
	if isForeignKey(err) {
		return fmt.Errorf("upsert image hint %s/%s: %w", h.AppID, h.Service, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("upsert image hint %s/%s: %w", h.AppID, h.Service, err)
	}
	return nil
}

// DeleteImageHint removes the hint of a service. Deleting one that isn't there
// is not an error.
func (s *Store) DeleteImageHint(ctx context.Context, appID, service string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM image_hints WHERE app_id = ? AND service = ?`, appID, service); err != nil {
		return fmt.Errorf("delete image hint %s/%s: %w", appID, service, err)
	}
	return nil
}

// DeleteImageCandidate removes the candidate of a service. Deleting one that
// isn't there is not an error.
func (s *Store) DeleteImageCandidate(ctx context.Context, appID, service string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM image_candidates WHERE app_id = ? AND service = ?`, appID, service); err != nil {
		return fmt.Errorf("delete image candidate %s/%s: %w", appID, service, err)
	}
	return nil
}

// MarkImageCandidateFailed records that updating a service to image failed, at
// the given time: from then on that image is not applied on its own. It does
// nothing when the service's candidate is now another image (a newer one is
// found), and is ErrNotFound when the service has no candidate.
func (s *Store) MarkImageCandidateFailed(ctx context.Context, appID, service, image string, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE image_candidates SET failed_image = ?, failed_at = ?
		WHERE app_id = ? AND service = ? AND image = ?`, image, formatTime(at), appID, service, image)
	if err != nil {
		return fmt.Errorf("mark image candidate %s/%s failed: %w", appID, service, err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	ok, err := exists(ctx, s.db, `SELECT 1 FROM image_candidates WHERE app_id = ? AND service = ?`, appID, service)
	if err != nil {
		return fmt.Errorf("mark image candidate %s/%s failed: %w", appID, service, err)
	}
	if !ok {
		return fmt.Errorf("image candidate %s/%s: %w", appID, service, ErrNotFound)
	}
	return nil
}

// SetDeploymentImageUpdate records on a deployment the update it made (nil
// clears it). ErrNotFound when there is no such deployment.
func (s *Store) SetDeploymentImageUpdate(ctx context.Context, deploymentID string, u *app.ImageUpdate) error {
	var doc sql.NullString
	if u != nil {
		b, err := json.Marshal(u)
		if err != nil {
			return fmt.Errorf("record image update of deployment %q: %w", deploymentID, err)
		}
		doc = sql.NullString{String: string(b), Valid: true}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE deployments SET image_update = ? WHERE id = ?`, doc, deploymentID)
	if err != nil {
		return fmt.Errorf("record image update of deployment %q: %w", deploymentID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("deployment %q: %w", deploymentID, ErrNotFound)
	}
	return nil
}

// SevereFindings returns, by image, every stored finding of the given images that
// is critical or high, fixable or not: what judging an update needs of each of
// the two images (feature 066). Images with none are absent, so a caller can't
// tell "no findings" from "never scanned" here: it asks ListImageScans.
func (s *Store) SevereFindings(ctx context.Context, images []string) (map[string][]StoredFinding, error) {
	out := map[string][]StoredFinding{}
	if len(images) == 0 {
		return out, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(images)), ", ")
	args := make([]any, len(images))
	for i, img := range images {
		args[i] = img
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+findingColumns+` FROM image_findings
		WHERE severity IN ('critical', 'high') AND image IN (`+marks+`)
		ORDER BY image, `+severityOrder+`, kev DESC, package, advisory, version`, args...)
	if err != nil {
		return nil, fmt.Errorf("severe findings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		image, f, err := scanFinding(rows)
		if err != nil {
			return nil, fmt.Errorf("severe findings: %w", err)
		}
		out[image] = append(out[image], f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("severe findings: %w", err)
	}
	return out, nil
}
