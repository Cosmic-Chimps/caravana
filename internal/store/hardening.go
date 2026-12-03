package store

import (
	"context"
	"fmt"
	"time"
)

// AppHardened says whether the app runs its services with the documented
// minimum (feature 067, plan D5). An app is hardened unless it is listed in
// app_docker_defaults, so an app that doesn't exist reads as hardened too: the
// first deploy of a new app asks before the app is stored. The setting is kept
// beside the app, never in its document, so saving it moves no revision.
func (s *Store) AppHardened(ctx context.Context, id string) (bool, error) {
	var listed int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM app_docker_defaults WHERE app_id = ?`, id).Scan(&listed); err != nil {
		return false, fmt.Errorf("read the hardening of %q: %w", id, err)
	}
	return listed == 0, nil
}

// SetAppHardened turns hardening on or off for an app that exists (ErrNotFound
// otherwise) and says whether that changed anything.
func (s *Store) SetAppHardened(ctx context.Context, id string, on bool) (changed bool, err error) {
	if on {
		res, err := s.db.ExecContext(ctx, `DELETE FROM app_docker_defaults WHERE app_id = ?`, id)
		if err != nil {
			return false, fmt.Errorf("turn hardening on for %q: %w", id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return false, fmt.Errorf("turn hardening on for %q: %w", id, err)
		}
		if n == 0 {
			if _, err := s.GetApp(ctx, id); err != nil {
				return false, err
			}
		}
		return n > 0, nil
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO app_docker_defaults (app_id, since) VALUES (?, ?) ON CONFLICT (app_id) DO NOTHING`,
		id, time.Now().UTC().Format(time.RFC3339Nano))
	if isForeignKey(err) {
		return false, fmt.Errorf("turn hardening off for %q: %w", id, ErrNotFound)
	}
	if err != nil {
		return false, fmt.Errorf("turn hardening off for %q: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("turn hardening off for %q: %w", id, err)
	}
	return n > 0, nil
}
