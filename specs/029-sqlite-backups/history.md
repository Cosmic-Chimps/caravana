# 029 SQLite backups

Feature 029 (`specs/029-sqlite-backups`, from a CodeAlta task) is implemented on the worktree branch
`alta/cozy-kiln-6m49`: the backup engine `sqlite`, `backup: {engine: sqlite, file: /data/app.db}`.
- `file` is the database's path as the service sees it, inside one of its writable volumes
  (`app.Service.SQLiteFile()` gives the volume and the path in it; `validateSQLiteBackup`).
- A sqlite-backed service gets two idle poststart sidecars (`nomadjob/sqlite.go`; constitution 1.1.1
  names them): `caravana-sqlite` (`alpine/sqlite` pinned by digest, `CARAVANA_SQLITE_IMAGE`, the db's
  volume at `/caravana-volumes/<v>`) and `caravana-upload` (the rclone image). Caravana runs the
  scripts in them with alloc exec (`deploy/sqliterun.go`): a backup is `VACUUM INTO` plus
  `PRAGMA quick_check` into `/alloc/data/caravana/sqlite/<request>.db`, then gzip and `rclone rcat` to
  `<BACKUP_PATH>/<ts>.sqlite.gz` with retention, the service never stopped.
- The destination's credentials go on the exec's standard input only (`deploy.Exec` takes a reader):
  no variable, file or argument holds them.
- A restore downloads and stages the checked file on the db's volume
  (`.caravana-restore/<request>.db`) while the service runs, then writes a `restore-sqlite` request
  (`FILE=<volume>/<path>`) and restarts the copy: `VolumeScript` swaps the file (owner and mode kept,
  `-wal`/`-shm`/`-journal` moved aside, everything put back on failure).
- Runs share 016's claim, IDs, scheduler and records (`service/sqlitebackup.go`); at start a running
  sqlite backup is failed, a sqlite restore resumes only if its request was written (`VolumeRequestIs`).
- Docker facts (research D1–D5): root's SQLite gives created `-wal`/`-shm` to the db's owner, and
  `sqlite3` on a missing path creates an empty file (the copy script checks first).
- Migration 0022 (engine CHECK), API 0.32.0 (`BackupPolicy.file`, engine `sqlite`), console (Compose
  form engine and Database file, Backups tab "A SQLite file instead"), gate step
  `sqlite-backup-restore`.

## An exec Nomad answered before it ran (task kxgd, 2026-12-06)

The sqlite engine had the race the OpenSearch steps had (061 history, "An exec Nomad answered before it ran"): a copy,
upload or download answered early with exit 0 and no output was read once from its result file, so a script still
running gave a false "the size of the copy is unreadable" or "the object of the backup is unreadable", and an upload
could still land afterwards. Stage had no marker at all, so an early exit 0 was taken for a success.

- The four scripts (copy, upload, download, stage) now take their result file and the try number as their last two
  arguments, mark `caravana-started <try>` there, and leave `caravana-failed <message>` when they fail, as the
  OpenSearch scripts do (`stepResultFail` in `nomadjob/sqlite.go`). Upload and download also need the end line of their
  input (`nomadjob.StepInput`) and stop with `caravana-no-input <try>` before they change anything. Stage prints
  `caravana-sqlite-stage` as its last act.
- `deploy.runStepAgain` and `followStep` moved to `internal/deploy/steprun.go` and serve both engines. The shared
  names lost their OpenSearch prefix (`StepInputEnd`, `StepInput`, `StepTryArg`, `StepNoInputReason`).
- The upload sets its cleanup trap (it removes the copy) only after its input arrived, and the copy and download mark
  their start after they emptied the work directory, which held the earlier try's result file.
- Lab, 2026-12-06, 670f8675, one step at a time (`-run 'TestLab/^(api-needs-token|<step>)$'`): `sqlite-backup-restore`
  passed three times (271, 301, 292 s; the step backs up and restores) and `opensearch-snapshot` once (186 s), so the shared
  code keeps the OpenSearch steps working. These runs had no debug lines, so they don't show whether a sqlite step was answered
  early; the early-answer, failed, never-started and no-input paths are proven by the unit and script tests.
- Known limit, the 061 one, now also for copy, upload, download and stage (a decision for the maintainer): a script that marks
  no start within about 15 s is run again, so a command Nomad starts later than that runs beside the retry. Here the two can
  undo each other's work: copy and download empty the shared work directory, and stage's trap removes the download, so such a
  step can fail. Seen nowhere on the lab, where a late start takes well under a second.
- Review (2026-12-06): a followed upload returned at its `caravana-backup` line, which comes before retention, so the
  `caravana-expired` and `caravana-warning` lines were lost and deleted backups stayed listed. The upload script now prints
  `caravana-upload-done` as its last act (`SQLiteOutput.Uploaded`), and `SQLiteUpload` needs it (`hasUploaded`); an answer
  without it is "upload: the command gave no sign that it ended". The OpenSearch upload has the same gap; it is task `z8pd`,
  because kxgd keeps the OpenSearch steps as they are.
- Lab, 2026-12-06, cba98ff2: `sqlite-backup-restore` passed again (271 s) with the done line, so BusyBox sh in the real
  caravana-upload image prints it.
