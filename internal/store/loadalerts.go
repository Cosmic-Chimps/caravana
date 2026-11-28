package store

import (
	"context"
	"fmt"
)

// LoadAlertSettings is the owner's one row of server load thresholds, in percent (50 to 99): a server
// whose CPU or memory stays at or above one for 10 minutes is a needs-you item.
type LoadAlertSettings struct {
	CPUPercent    int
	MemoryPercent int
}

// LoadAlertSettings reads the thresholds. A store the migration made has the row, with 90 and 90.
func (s *Store) LoadAlertSettings(ctx context.Context) (LoadAlertSettings, error) {
	var c LoadAlertSettings
	err := s.db.QueryRowContext(ctx, `SELECT cpu_percent, memory_percent FROM server_load_settings WHERE id = 1`).
		Scan(&c.CPUPercent, &c.MemoryPercent)
	if err != nil {
		return LoadAlertSettings{}, fmt.Errorf("read server load settings: %w", err)
	}
	return c, nil
}

// SaveLoadAlertSettings stores the thresholds. A number outside 50 to 99 is refused by the table.
func (s *Store) SaveLoadAlertSettings(ctx context.Context, c LoadAlertSettings) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE server_load_settings SET cpu_percent = ?, memory_percent = ? WHERE id = 1`,
		c.CPUPercent, c.MemoryPercent); err != nil {
		return fmt.Errorf("save server load settings: %w", err)
	}
	return nil
}
