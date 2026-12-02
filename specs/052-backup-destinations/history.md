# 052 Backup destinations (branch `alta/robust-monsoon-cn34`)

Feature 052 (`specs/052-backup-destinations`, worktree branch `alta/robust-monsoon-cn34`): several named backup destinations and a
second copy of every backup. `plan.md` D1–D15 are the decisions and its Deviations sections (phases A to D) the changes; operator doc:
`docs/backup-destinations.md`. Migration 0042, API 0.58.0, constitution 1.2.3 (names the copy and check jobs), no new module, no policy change.
- Destinations: table `backup_destinations` (name, endpoint, region, bucket, prefix, access key ID, `secret_path`, `is_default` with a
  partial unique index, the last test); the secret key only in a Nomad Variable (`caravana/backup-destinations/<name>`, item
  `secretAccessKey`). The migration makes the old row `main`, the default, with its key left at `caravana/backup-destination`, and
  `backups.destination`/`restores.destination` say `main` on old rows. `service.ListBackupDestinations` (with `UsedBy`),
  `SaveBackupDestination` (the first is the default; `default: false` on the default is a field error), `SetDefaultBackupDestination`,
  `DeleteBackupDestination` (`ErrDestinationNotFound`, `ErrDestinationIsDefault`, `*DestinationInUseError`), `TestBackupDestination`.
  `GetBackupDestination`/`SetBackupDestination` still mean the default (the old route, 045's archive, 035's templates).
- Policy: `app.Backup.Destination`, `CopyTo` (at most 2, distinct, never the destination) and `CopyKeep` (`destination`, `copyTo`,
  `copyKeep`; omitempty/omitzero, so no revision moved). `backupPlaces` resolves policy, then `projects.backup_destination`, then the
  default; `checkBackups` refuses unknown names naming `services[i].backup.destination` or `.copyTo[k]`. `Service.BackupPlaces` exports
  the resolution for the console, `SetBackupPlaces` is a deploy with those three fields changed (like `SetRestoreSchedule`, kept Compose
  file through the overlay), `UpdateProject{BackupDestination}` sets a project's. `repointBackups` points the jobs of every affected
  service at a new destination from their next run (`Deployer.PointBackups`), without a deploy.
- Copies (`service/backupcopies.go`, `nomadjob/backupcopy.go`): a succeeded backup queues a `pending` row in `backup_copies` per `copyTo`
  name; `copyPass` (end of every `recordBackups`) settles `running` rows and starts `pending` ones, two at a time, as the batch job
  `<app>_<service>_copy-<id>` (rclone `copyto`/`copy`, a size check, then the target's retention with pins kept). The job's keys are in
  its own Nomad Variable. A restart keeps the queue. `store.BackupRecord.Gone()` (deleted from its own destination and every copy)
  replaces `Expired` for liveness. `_backup-check-<id>` (`nomadjob/backupcheck.go`, modes `test` and `locate`) tests a destination and
  finds which place still holds an object.
- Restore: `Service.Restore(ctx, appID, backupID, from)`; the places are the backup's destination and its live copies, `locate` picks
  the first that has it, `ErrBackupMissing` (409 `backup_missing`) when none, a `from` outside them is a field error on `from`. The
  restore record keeps its `destination`. Needs-you `backup_copy_failed` (a warning; key `…|<app>|<service>|<dest>`), and
  `backup_failed` and the notifications name the destination.
- API 0.58.0: `listBackupDestinations`, `putBackupDestination`, `deleteBackupDestination`, `testBackupDestination`,
  `BackupPolicy.destination/copyTo/copyKeep`, `Backup.destination/copies/expired`, `Restore.destination`, the restore's `{from}`,
  `Project.backupDestination`, codes `destination_not_found`, `destination_is_default`, `destination_in_use`, `backup_missing`; deploy
  tokens are denied by the default deny.
- Console: Settings › Backup storage is a list (`internal/ui/destinations.go`: `POST /settings/backups` for add and edit, `/test`,
  `/default`, `/remove`; the nav state follows the destinations), the project page has "Backups go to" (`POST
  /projects/{project}/backups`, shown with two destinations or when the project has one), the Backups tab has the policy line, "Where
  backups go…" (`POST /apps/{id}/backups/places`, shown with more than one destination or a policy that names one), a line per backup
  (`backupWhere`) and "Restore from" with more than one place, and the Compose form's backup part carries `backupDestination`,
  `backupCopyTo` and `backupCopyKeep`. Forms work without JavaScript; the key input never holds a value. Sentinel tests in `service`,
  `api` and `ui` (`TestDestinationKeyNeverShows`).
- Lab (2026-11-24, each run alone): the gate step `backup-copies` (`gate_backup_copies_test.go`: offsite added through the API, Test of main and
  offsite ok, a destination with a missing bucket fails Test with no key in its message and is removed, a Postgres service with
  `copyTo: ["offsite"]`, Back up now, the backup and its copy succeed with the object under `/data/offsite/`, the data changed, the object
  deleted from main **through the bucket's S3 API**, a restore with no `from` reads offsite and brings the data back, removing offsite while
  used is 409 `destination_in_use`, and the key in no answer, log line, job (the copy and check jobs are read while they live), export or
  SQLite file) passed in 60.6 s with `-run 'TestLab/^(api-needs-token|backup-copies)$'`; the console step `console-backup-destinations`
  (`console_backup_destinations_test.go`: offsite through the Settings form and Test, a busybox volume app whose "Where backups go…" sets
  Also copy to offsite, Back up now, the row says "in main · copied to offsite", the restore form offers both places, the app deleted and
  offsite removed) passed in 132.9 s with `-run 'TestConsoleLab/^console-(sign-in|backup-destinations)$'`; the existing `backup-restore`
  (48.7 s) and `volume-backup-restore` (335.3 s) passed unchanged with `-run 'TestLab/^(api-needs-token|backup-restore|volume-backup-restore)$'`.
  The gate's bucket job now makes `/data/offsite` beside `/data/backups`. Lab fact: `rclone serve s3` caches its listings, so a file removed
  under it with `rm` is still listed and sized (the check job finds it) while a download gets 404; delete through the S3 API instead, and
  write the endpoint in a connection string quoted (`endpoint='http://127.0.0.1:9000'`), or rclone can't parse it.
- Not in 052: other kinds of destination, encryption, moving backups between destinations, renaming a destination, a third copy,
  provider-side replication, per-copy pinning.
