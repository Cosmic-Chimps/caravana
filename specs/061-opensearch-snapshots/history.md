# 061 OpenSearch snapshots (branch `alta/polar-zanzibar-p5fm`)

Feature 061 (`specs/061-opensearch-snapshots`, CodeAlta task `pcqt`, worktree branch `alta/polar-zanzibar-p5fm`, stacked on 060, phases A to
C): `backup: {engine: opensearch, repository: <folder>}` backs up an OpenSearch (or fork, or Elasticsearch 7/8) cluster while it runs.
`plan.md` D1–D11 are the decisions, R1–R6 the lab facts (no `repository-s3` in the official images, so the cluster writes a shared-filesystem
snapshot and Caravana archives the folder); operator doc: the "OpenSearch and Elasticsearch snapshots" section of `docs/database-backups.md`.
Migration 0048, API 0.67.0, no new module, no policy change, constitution unchanged (the sidecar is 029's `caravana-upload`).
- Model: `app.BackupOpenSearch`, `Backup.Repository` (`omitempty`), not a dump engine (`DumpEngine` stays false): it runs in the copy on
  Caravana's own schedule like `volume` and `sqlite`. `repository` is an absolute path as the service sees it, equal to or inside one of
  its writable volumes (`Service.OpenSearchRepository()` gives the volume and the path in it; refused naming
  `services[i].backup.repository`); the service needs a port. `FindDumpLogin` has the opensearch case: `OPENSEARCH_INITIAL_ADMIN_PASSWORD`
  (user `admin`), else `INDEXER_PASSWORD` with `INDEXER_USERNAME`, else `ELASTIC_PASSWORD` (user `elastic`); none means a cluster with the
  security plugin off and is no refusal. A deploy warns on `services[i].backup.repository` when the service has no env named `path.repo`
  and no file whose content contains it (`OpenSearchRepositoryWarnings`).
- Scripts (`nomadjob/opensearch.go`, pure, run under a real `sh` with fake `curl` and `rclone` in the tests) and where each runs. The API
  calls (`snapshot`, `restore`, and `prepare`, the first step) run with alloc exec in the **service's own task** against `127.0.0.1:<first container port>`, https then
  http, `curl -k`; the folder work (`clean`, `upload`, `download`) runs in the `caravana-upload` sidecar, which for this engine mounts the
  repository's volume writable at `/caravana-volumes/<volume>` (no `caravana-sqlite` task). Each backup uses a fresh folder
  `<repository>/caravana-<request>` and the object is `<BACKUP_PATH>/<ts>.opensearch.tar.gz`, a full snapshot: nothing is incremental, so
  retention, pins, copies and restore from any place need nothing new. A run's first step removes the `caravana-*` folders an earlier run
  left (only those). A backup is `*,-.*` without global state (dot indices, templates, settings and data streams are not in it: restoring
  `.opendistro_security` as admin is refused); a restore closes each index of the snapshot that exists, restores over it (`wait_for_completion`),
  and on a failure after the close tries to open them again; indices made since stay. Every script prints markers and writes them to a
  result file under `/alloc/data/caravana/opensearch/` (029's exec-output race).
- The login goes on the exec's standard input only (`OPENSEARCH_USER=` and `OPENSEARCH_PASSWORD=` lines, read into shell variables and fed to
  each curl as a config on its stdin with `printf`, a builtin), never an argument, file, variable or job; the destination's keys go the same
  way (`destinationLines`). `deploy/opensearchrun.go` and `service/opensearchbackup.go` sit beside the sqlite ones and share 016/029's claim,
  request IDs, scheduler, limits, `backupBusy`, pins and records; at start a running run is failed with "Caravana restarted during the run"
  (a restore adds that the closed indices may still be closed), asking Nomad nothing. Record job ID `<app>_<service>_opensearch/<ts>`.
- Migration 0048 widens the engine CHECK of `backups` and `restores` and runs with **foreign keys off** (`-- caravana: foreign_keys off` as its
  first line; the runner turns the pragma off around that migration's transaction, on one connection): `backup_copies` (052) references
  `backups` with `ON DELETE CASCADE`, so 0036's rebuild would delete every copy's row now that foreign keys are enforced (054), and a
  `backups` row whose app is gone could not even be copied. `TestUpgradeTo0048` checks the copy rows, an orphan of each table and the cascade.
  The sqlite engine's shared pieces lost "sqlite" from their names (`sidecarRun`, `prepareSidecarRun`, `settleSidecarBackup`).
- API 0.67.0: `opensearch` in every engine enum (policy, backup, restore, overlay) and `BackupPolicy.repository`; no route or code.
- Console (phase B; no designer pass, existing parts): the Compose form's engine select ("OpenSearch or Elasticsearch snapshot (the service keeps
  running)") with the **Snapshot folder** input (`backupRepository`, beside Database file; a folder with another engine is refused at it, the
  model's field errors `backup.repository` come back on it, and a kept draft carries it through `cloneBackup`); the Backups tab's rows say
  "OpenSearch · <folder>" and "The service keeps running." (`backupSvcRow.OpenSearch`, `KeepsRunning`), its restore confirmation describes closing
  and replacing the indices with the button "Restore the indices" and never says the service stops; "Change the policy…" offers the engine to a
  service with a port and a writable volume, with the Snapshot folder input, which `Service.ChangeBackupPolicy` (now takes `repository`) writes
  only for this engine, as `file` is for sqlite; built-in schedules read "opensearch snapshot → <bucket>"; Configure's Overview line says
  "OpenSearch snapshot of <folder>, …" and the Services panel's `engineText` names the engine and folder. A sentinel test
  (`TestOpenSearchBackupsShowNoPassword`) searches every page and the log for a secret `OPENSEARCH_INITIAL_ADMIN_PASSWORD` and, apart from
  Configure, a plain one.
- Tests: scripts under `sh`, goldens `opensearch-backup`, `service` (`opensearchbackup_test.go`: runs, restore, schedules, resume, pins, sentinel),
  `store` (0048), `ui` (`opensearchbackups_test.go`). The gate step `opensearch-snapshot` (`gate_opensearch_snapshot_test.go`: the
  repository refusals, OpenSearch 2.19.1 with its security plugin on, Back up now and a restore with the same copy, no restart, the same job
  version and no run folder left, the document back and an index made since kept, a pinned backup outliving `keep: 1`, the admin password in
  no answer, log, job, export or data file) passed in the lab on 2026-11-26 (127 s, `-run 'TestLab/^(api-needs-token|opensearch-snapshot)$'`),
  and `sqlite-backup-restore` passed again after the shared code's refactor (279 s). Nothing is world-writable (review, plan "Deviations (review)"): a first
  step, `prepare`, runs in the service's own task, makes the repository folder as the cluster's user (`mkdir -p`) and prints
  `caravana-opensearch-owner uid=<n> gid=<n>` (`SQLiteOutput.Owner`, `Deployer.OpenSearchPrepare`; the script lingers a second after its marker
  and is asked up to three times, since an exec that ends at once can come back without its output); the root sidecar's clean (work directory, mode 0770) and download (`chown -R` of the run folder) take that
  `uid:gid` as an argument and give what they make to it. The volume root's owner wasn't usable: the mkdir plugin makes it root, 0777. The Wazuh template's indexer
  (`92b4c09` on `wazuh-template` of `../caravana-templates`, not pushed) has an `indexer-snapshots` volume, `path.repo` in its
  `opensearch.yml`, `OPENSEARCH_INITIAL_ADMIN_PASSWORD` (not `INDEXER_PASSWORD`, which Wazuh's entrypoint writes into a keystore) and a
  daily opensearch backup; it passes `caravana template check`, and a run against Wazuh's images is still the maintainer's.
- Not in 061: an S3 repository, incremental snapshots, the cluster's global state or dot indices, data streams, a multi-node cluster's per-node
  folders (every node needs the same shared `path.repo`), an Elasticsearch image check by script beyond the hand check on 8.17.

## An exec Nomad answered before it ran (task `hnjr`, 2026-12-05)

- Found by the release lab runs for 0.27.0, after 067: `opensearch-snapshot` failed with "upload: there is no snapshot folder at …" in a
  full gate, and with "prepare: the service's user could not be read" alone. It was not 067: the step passed alone hardened (130 s), and
  the race below happened with and without hardening. (A first run "with hardening off" redeployed the app after its document was written;
  OpenSearch's data is not on a volume, so that cluster was empty and its restore proved nothing.)
- Cause: Nomad's Docker driver (`ExecTaskStreaming`) inspects an exec right after attaching to it. Before the process has started, Docker
  says it isn't running, with exit code 0, so Nomad answers "exit 0" with no output and closes the streams. The command is not killed: it
  runs on in the background and its output is lost. Caravana took a snapshot or restore without its marker for a success
  (`indicesResult`), and went on to the upload while the snapshot was still being taken; prepare gave up after three empty answers.
- A first fix ran such a step again (1, 2, 4, 8 s apart). On the lab (2026-12-05, 692900a4) that broke: an early-answered snapshot had
  run, and the second try failed with "snapshot with the same name already exists" (1 run of 3).
- Fix: snapshot, restore, upload and download write `caravana-started` to their result file as they start and `caravana-failed <reason>`
  when they fail. An early-answered one is followed there (`Deployer.followStep`) until it succeeds, fails with its own reason or runs
  out of time; only a step that never marked its start within about 15 s (`Timing.UnansweredWaits`) is run again. Prepare and clean have
  no result file, are quick and idempotent, and are run again (clean got the marker `caravana-opensearch-clean`). A step that never answers
  fails with "<step>: no answer from the container after 5 tries (Nomad reported the command ended before it gave any output or result)".
  No capability changed: hardened OpenSearch apps and the Wazuh template need nothing new.
- The same race can start the command without its standard input (lab, 2026-12-06: an early-answered download ran without the
  destination's credentials and failed with "didn't find section in config file"). An empty input is no error by itself (a cluster with
  no login sends none), so the input of snapshot, restore, upload and download now ends with the line `CARAVANA_INPUT_END`
  (`nomadjob.StepInput`). A script that reads its input without finding that line adds `caravana-no-input` to its result file and
  exits 1 with "<step>: the command's input did not arrive" before it changes anything (upload sets its folder cleanup only after the
  check), and Caravana runs the step again, upload and download included, like one that never started.
- Lab, 2026-12-06, one step at a time from this branch (`-run 'TestLab/^(api-needs-token|<step>)$'`, debug lines through a `go test
  -overlay` that wasn't committed):
  - db2c6e24: an early-answered snapshot was followed in its result file and passed; an early-answered download ran without its
    input and failed (the case the end line fixes). 4 of 5 runs passed.
  - 143a4d19: `opensearch-snapshot` passed three times hardened (232, 115, 124 s) and once with hardening off (208 s; that run
    redeploys before writing its document), and `opensearch` passed (43 s). Prepare and clean were answered early 5 times and ran
    again without harm. No snapshot, restore, upload or download was answered early in these runs, so the no-input path is proven
    by the unit and script tests and by the db2c6e24 failure it answers, not yet by a lab run that hit it.
- Review (2026-12-06): a no-input line left by an earlier try was read as the current try's answer, so a third try could start beside
  a second one that was answered early. Each try now gets its number as the scripts' last argument (`nomadjob.StepTryArg`), the
  scripts write `caravana-started <try>` and `caravana-no-input <try>`, and `followStep` counts only the current try's lines
  (`SQLiteOutput.StartedTry`, `NoInputTry`). Prepare and clean, like snapshot and restore, fail when their answer lacks their own marker.
  Known limit, a decision for the maintainer: a script that marks no start within about 15 s is run again, so a command Nomad starts
  later than that runs beside the retry (seen nowhere on the lab, where a late start took well under a second).
- Lab, 2026-12-06, f66f2089: `opensearch-snapshot` passed three times hardened (139, 99, 97 s) and once with hardening off (126 s), and
  `opensearch` passed (32 s). Prepare and clean were answered early 3 times and ran again without harm.
- Review (2026-12-06, task z8pd): the OpenSearch upload had the gap kxgd closed for SQLite: a followed upload returned at its
  `caravana-backup` line, before retention, so `caravana-expired` and `caravana-warning` were lost. The upload script now ends with
  `caravana-upload-done` (the same marker, `uploadDoneMarker`, and `SQLiteOutput.Uploaded` as SQLite's), `OpenSearchUpload` needs it
  (`hasUploaded`), and an answer with the object but no done line is "upload: the command gave no sign that it ended". Lab, 2026-12-06, on the code of 979fa279: `opensearch-snapshot` passed (158 s with `api-needs-token`).
- Task 3gbb (2026-12-06): on main at 131d4fc6 `opensearch-snapshot` failed once with "prepare: no answer from the container after 5
  tries": every try of a step that had no result file was answered early. Prepare and clean now keep one, as the other four steps
  do, and are followed in it (`followStep`), never run again blindly; the second-long linger of their scripts went. The files are
  directly in `/alloc/data`, as `caravana-opensearch-<request>.{prepare,clean-fresh,clean-keep}.result`
  (`nomadjob.OpenSearchStepResultPath`): prepare runs as the cluster's user before the work directory exists, and
  `/alloc/data/caravana` is root's (the `caravana-volumes` task makes it), while Nomad makes `/alloc/data` mode 0777 (lab). The fresh
  clean removes the files of earlier runs there, and nothing else. A longer window for the two steps was the other option; it only
  makes the false alarm rarer, where a result file reads the first try that ran. Every `runStepAgain` caller now has a result file.
  Lab, 2026-12-06, on the code of 293292d8: `opensearch-snapshot` passed three times (130, 95, 85 s), no step answered early; a fourth
  run (103 s) read the files back through Nomad's file API (debug lines through `go test -overlay`, not committed): the hardened
  service's prepare, as uid 1000, wrote `caravana-started 1` and its owner line, and each clean its own file.
