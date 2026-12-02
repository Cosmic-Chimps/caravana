# 063 Self-backup (branch `alta/scenic-loom-xv2q`)

Feature 063 (`specs/063-self-backup`, CodeAlta task `qck4`, worktree branches `alta/scenic-loom-xv2q` (phases A and B) and
`alta/coral-plateau-bj2z` (phase C)): Caravana backs itself up, and the backup can be restored. `plan.md` D1–D16 are the decisions and its
Deviations sections (phases A to C) the changes; operator doc: `docs/self-backup.md` (page `host/self-backup`). Migration 0049, API 0.70.0
(0.81.0 adds the restore panel's two routes), no new module, no policy change, constitution unchanged.
- What is backed up (`selfbackup.Keep`, pure): the SQLite file (`VACUUM INTO` copy, `quick_check`) and the Nomad Variables Caravana owns:
  `caravana/*` except `caravana/cluster/*` (the cluster's CA and gossip key belong to the cluster the installer makes), and
  `nomad/jobs/<app>/<service>` (the apps' secret sets and secret files, the only copy of a kept value). Registry copies, volume requests, helper
  jobs' and Traefik's variables are written again by each deploy and are not in it. The destination's own secret key is, on purpose.
- The file (`internal/selfbackup`, standard library only): a plain header (`CARAVANA-BACKUP 1`, JSON with time, version, schema, key fingerprint,
  ephemeral key) and `gzip(tar(caravana.db, variables.json, manifest.json))` sealed in 64 KiB AES-256-GCM chunks (age's STREAM nonces: a cut,
  moved or changed file fails), the key from X25519 + HKDF bound to the header. Caravana keeps only the public key; the **recovery key**
  (`cvrk_…`, base32 with a checksum, made once by an owner, shown once, never stored) opens backups. Object `<prefix>/_caravana/<ts>/caravana-<ts>.cvbackup`.
- Making one (`service/selfbackup.go`): in-process, through `internal/s3` (our path-style Signature V4 client over `net/http`, `s3test` for tests;
  no error holds a URL, key or body), daily at an hour (default 03:00 UTC), keep 14, one at a time, a run left `running` is failed at start;
  `deploy.ExportVariables`/`ImportVariables`. Needs-you `self_backup_no_key`, `self_backup_failed`, `self_backup_old`. The lab reaches the gate's
  bucket through `Service.SetS3HTTPClientForTests`. Console: Operator › Caravana backup (`/ops/self-backup`, the key page shows the key once).
- The restore (phase C), always from the host, before Caravana starts: `caravana admin restore --list|--latest|--object [--replace]` (the secrets only
  from `CARAVANA_RESTORE_SECRET_KEY` / `CARAVANA_RECOVERY_KEY` or `/dev/tty`, never flags) and `install.sh --restore latest|<object>` with
  `--restore-endpoint/-region/-bucket/-prefix/-access-key-id`. `service.RestoreFromBackup` reads the whole file before it writes anything
  (nothing to Nomad, nothing into the data folder until `selfbackup.Read` returned nil), then `store.PrepareRestore` (one transaction: drop the
  `running` `self_backups` row the copy was made during, fail unfinished deployments, record the restore `pending`), variables to Nomad, database
  moved into place owned like the data folder. A data folder in use (listen address, or its lock) or with apps or people is refused; `--replace`
  keeps the old database as `caravana.db.replaced-<time>`. Exit 3 is a state it refuses.
- After the restore, at start (`service/selfrestore.go`): the pending restore becomes running and a goroutine redeploys, one app at a time, every app
  that isn't stopped and has a healthy deployment with a recorded definition, with `RedeployVersion` and trigger `restore`, each a
  `self_restore_items` row. `StartApp` redeploys the live version pinned when Nomad has no job for the app (a purged job, a restore). The data step
  (`POST /v1/self-restores/{id}/data`, admin) restores each service's newest backup that isn't gone, one at a time, once its app's redeploy item is
  done; volumes and databases are never restored automatically. `GET /v1/self-restores/latest`. The restore panel is on Operator › Caravana backup.
- Tests: `selfbackup` (cipher, key, header), `s3`, `store`, `service` (`selfrestorecmd_test.go`, `selfrestore_test.go`, sentinels for the key, a
  variable's item and the destination's key), `cmd/caravana` (`restore_test.go`), the access walks, and the gate step `self-backup`
  (`gate_self_backup_test.go`). `deploy/dev/install-test.sh`'s `check_restore_host` runs the installer's `--restore` on a throwaway VM.
- Not in 063: a raft snapshot, servers other than the first coming back (they show as down: remove and add again), DNS records made by 048 following
  the new address, automatic data restores, a second destination for Caravana's own backups, encryption of the apps' backups.
