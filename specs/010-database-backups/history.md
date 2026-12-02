# 010 Databases and backups

Feature 010 is implemented on branch
`010-databases-backups` (stacked on 009): a service with `backup: {engine: postgres, schedule?,
keep?}` gets a Nomad periodic batch job `<app>_<service>_backup` (pg_dump with the service's
pinned image, then rclone uploads to the installation's S3-compatible destination and deletes
dumps beyond `keep`); `<app>_<service>_restore` is a one-off batch job running `pg_restore
--clean`. Job shapes are pure in `nomadjob/backup.go`; `deploy/backups.go` writes each job's own
Nomad Variable (credentials from the service's `POSTGRES_*` env or secrets, plus
`RCLONE_CONFIG_DEST_*`), registers the jobs and reads the runs' outcome from their output; a
watcher in `service/backups.go` records runs and restores in SQLite (`0005_backups.sql`). The
destination's secret key is in the Nomad Variable `caravana/backup-destination`. API: destination
GET/PUT, list, back up now, restore (`api/openapi.yaml` 0.8.0); console: Settings › Backup
destination and a Backups tab. The policy gained variables `caravana/*`, and the gate has a step
`backup-restore` (A, back up, B, restore, A) against an `rclone serve s3` bucket job. `TestLab`
gives the in-process Caravana a token made from `deploy/install/caravana-policy.hcl` (applied on every
run), not the lab's management token, so a missing capability fails in the lab.
