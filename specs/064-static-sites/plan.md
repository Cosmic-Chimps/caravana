# 064 Static sites: upload an HTML file or an archive, kept in a bucket, served by Caddy

CodeAlta task `hb43` (the maintainer, 2026-11-29: "push a static html or zip and caravana will deploy it in a caddy or nginx or
something really simple... without having to pass an image"). The first case is a one-file landing page mockup
(`hotel592-landing.html`, 176 KB, images inlined as `data:` URLs). Today a static page needs an image and a registry: 060's
`files` stop at 64 KiB a file and 256 KiB an app, and Build from Git (050) pushes to a registry.

Decided with the maintainer before this plan: the files go to an S3-compatible bucket, one of the installation's backup
destinations (052); Caravana never serves them to Nomad (a joined server can't reach Caravana's loopback, and a moved copy must
start while Caravana is down); no image is built.

## What exists that this builds on

- `internal/s3` (063): `Put`, `Get`, `GetRange`, `Delete`, `List` over path-style S3 with Signature V4, errors without URLs or keys.
- Backup destinations (052): `deploy.BackupDestination`, the secret key in a Nomad Variable, the resolution policy → project → default
  (`backupPlaces`), `DeleteBackupDestination` refused while a destination is used (`*DestinationInUseError`, `UsedBy`).
  `service.ErrNoBackupDestination` is the 409 `no_backup_destination`.
- 016's `caravana-volumes` prestart task: the backup image (rclone, BusyBox), a template that renders the task's own variable
  `nomad/jobs/<app>/<service>/caravana-volumes` into `secrets/`, single-quoted for the shell, `change_mode = "noop"`. Nomad's implicit
  policy lets that task, and no other, read its own task path. `deploy.remoteKeys` gives rclone's `RCLONE_CONFIG_<NAME>_*` items.
- 060's `Service.Files`: a content file is a template plus a read-only bind mount.
- 050's built service: a service whose artifact is not a pulled image, deployed through the normal flow (`made`, `deployRecorded`).
- 045's keep rule (`keepFrom`: the newest N healthy deployments with a recorded definition, every pending or running one, the stored
  app; N is `cleanup_settings.keep_deployments`).
- 011's recorded definition per deployment: a rollback deploys the definition a past deployment recorded.
- sg56: a deploy replaces only the groups whose spec hash changed; the same payload twice makes no version.

## Decisions

- **D1 A site is an ordinary app (constitution II).** The upload normalizes into `app.App{Source: {Kind: "site"}, Services: [web]}`:
  - `Image` the Caddy image pinned by digest (`CARAVANA_STATIC_IMAGE`, default `nomadjob.DefaultStaticImage` =
    `caddy:2.11-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0`, Caddy 2.11.9, an index for amd64
    and arm64), port `http` 80, `Resources{CPUMHz: 100, MemoryMB: 64, MemoryMaxMB: 256}`, the domain the owner gave.
  - `Health`: HTTP GET `/` when the site has `index.html` at its root, else `/.well-known/caravana-health`, which the Caddyfile
    answers itself. A site without `index.html` is a warning (task: "a warning"), and a health check on `/` would then never pass.
  - `Files`: one content file, `/etc/caddy/Caddyfile` (written by the pure `site.Caddyfile(singlePage bool)`), mode 0644.
  - `Site *app.Site{Archive, Size, Files, Destination, SinglePage}` (`site`, `omitzero`, so no existing revision moves):
    `Archive` the 64 hex digits of the normalized archive's SHA-256, `Size` its bytes, `Files` how many files it holds,
    `Destination` the backup destination it was stored in, `SinglePage` whether every unknown path serves `/index.html`.
  - Validation (`app.Validate`): `Site` only on a service whose app source is `site`, one site service per app, `Archive` 64 lowercase
    hex, `Size` 1..50 MB, `Destination` a destination name. A site app is that one service: a second service is refused on `services`.
- **D2 Where the archive lives.** `<bucket>/<prefix>/_sites/<app ID>/<sha256>.tar.gz` of the destination. The task said `sites/`;
  `_sites` is used because an app may be called `sites`, and its backups live under `<prefix>/sites/<service>/`: listing or deleting
  `sites/<app>/` could then reach another app's backups. No app ID starts with `_` (063's `_caravana/` relies on the same rule), and
  prune and delete still touch only names matching `^[0-9a-f]{64}\.tar\.gz$`. The destination is the one the request names
  (`?destination=`), else the one the stored site already uses, else the project's, else the default (052's order without a policy).
  No destination is `ErrNoBackupDestination` (409 `no_backup_destination`, message "Add a backup destination in Settings › Backup
  storage: a static site is kept there."). Caravana keeps no copy once the upload succeeds.
- **D3 The pin (constitution III).** `site.Normalize` turns the upload into a tar.gz whose bytes depend only on the files: entries in
  byte order of their path, directories implied (none stored), every file `0644`, uid/gid 0, no user names, mtime the Unix epoch,
  PAX headers off (USTAR, or GNU long names), gzip header with no name, no mtime and OS 255, level `gzip.BestCompression`. The same
  files give the same bytes for one Go version (a later Go's deflate may differ; then the same files give a new archive once). The
  SHA-256 lives in the app's definition (`Site.Archive`), so the deployment's recorded definition pins it, as a digest does an image.
- **D4 Input checks are pure, in `internal/site`.** Inputs: a single HTML file (`text/html`, or bytes that start like HTML: it becomes
  `index.html`), a zip (`application/zip`, magic `PK\x03\x04`), a tar.gz (`application/gzip`, magic `\x1f\x8b`). The content type
  is a hint; the magic bytes decide. A single top-level folder is unwrapped. Refusals are `*site.Error{Entry, Reason}` (one sentence
  naming the entry):
  - more than 50 MB uploaded (`MaxUpload`), more than 200 MB unpacked (`MaxUnpacked`), more than 10 000 entries (`MaxEntries`);
  - an absolute path, a `..` part, a backslash, a NUL, a name that isn't UTF-8, an empty name part;
  - a symlink, hardlink, device, FIFO or anything but a regular file or a directory;
  - an entry whose unpacked size is over 100 times its compressed size once it is over 1 MB (`MaxRatio`), counted while reading, so
    a lying header can't pass; two entries with the same path (after unwrapping).
  Warnings: no `index.html` at the root. Nothing here touches the disk or the network.
- **D5 Serving: one prestart helper, `caravana-site` (constitution II patch, 1.3.1).** `nomadjob` gives a group whose service has
  `Site` a prestart task (non-sidecar) with the backup image (`Settings.BackupImage`): its env has `SITE_ARCHIVE` (the SHA-256), its
  template renders its own variable `nomad/jobs/<app>/<service>/caravana-site` (`nomadjob.SiteVariablePath`) into
  `secrets/site.env` (same single-quoting as 016, `noop`), and its script (`nomadjob.SiteScript`, POSIX sh, `$VAR` only):
  `rclone copyto site:<SITE_PATH>/<archive>.tar.gz` into `/alloc/data/caravana-site.tar.gz`, `sha256sum` check against
  `SITE_ARCHIVE`, unpack into a fresh `/alloc/data/site` (`tar -xzf`, BusyBox), delete the archive. Any failure exits non-zero with
  one line naming the step (never the key), so the copy fails loudly and the deploy's health check reverts it. Resources 50 MHz,
  32 MB, ceiling 256 MB. Never Nomad's `artifact` block: an S3 artifact carries the key in its URL, in the job.
  - The variable holds `RCLONE_CONFIG_SITE_*` (`remoteKeys("SITE", dest)`) and `SITE_PATH` (`<bucket>/<prefix>/_sites/<app>`).
    Written by `Deployer.WriteSiteVariable` from the service layer just before `Register` (like the secret sets), also when nothing
    changed, so a rotated key reaches the next start. The Caddy task can't read it (other task path), so the key never reaches the
    app's environment. 063's self-backup already leaves `…/<svc>/<task>` variables out, and each deploy writes it again.
  - Caddy serves `/alloc/data/site` (the alloc dir is mounted at `/alloc` in every docker task). The Caddyfile: global
    `admin off`, `auto_https off`, `persist_config off`; `:80 { root * /alloc/data/site; encode zstd gzip;
    respond /.well-known/caravana-health 200; file_server; handle_errors 404 { rewrite * /404.html; file_server } }`, and for a
    single-page app `try_files {path} {path}/ /index.html` before `file_server`. To be confirmed in the lab (R1).
  - The HCL export writes the task; its header names the variable `nomad/jobs/<app>/<service>/caravana-site` and says it holds the
    destination's key and is written by Caravana before each register.
- **D6 Deploy flow.** `Service.DeploySite(ctx, appID, upload io.Reader, SiteOptions{SinglePage *bool, Destination string},
  cond Condition, trigger)`:
  1. `site.Normalize` (refusals first, nothing touched).
  2. Resolve the destination (D2) and read its key.
  3. Build the app: a new app from `site.NewApp`; an existing site app keeps everything (domains, env, Team only, placement,
     resources, replicas) and takes the new `Site` (and Caddyfile when `SinglePage` changed). An existing app that is defined and is
     not a site app is `ErrNotASite` (409 `not_a_site`); an undefined app (019.5) becomes the site.
  4. `saveAndDeploy` with a `made.upload` hook that runs after every check passes and before the app is saved: it puts the archive
     (skipped when `List`/`GetRange` shows the key already there), so a refused deploy uploads nothing and a failed upload saves
     nothing (502 `site_store_unavailable`, a `*SiteStoreError`, message without URL or key).
  5. `deployRecorded` writes the site variable (D5) before `Register` for every service with `Site`, from its `Destination`.
  The answer is `deployApp`'s. Same files again: no upload, no job version (sg56).
- **D7 Rights.** A new archive on a stored site app is a deploy-level change: `app.ImagesOnlyChange` treats `site.archive`,
  `site.size` and `site.files` like `image`. A new app, a changed `singlePage` or `destination` is maintain (allowSave's normal
  rule); a preview's configure level is deploy (054). A deploy token may upload for its own app (scope rule by path `{id}`; the
  middleware never peeks a site body, which is binary).
- **D8 Rollback, promotion, copy.** `RedeployVersion` of a site deployment first checks the recorded archive is still in its
  destination (`GetRange` of 1 byte): a missing one is `ErrSiteArchiveMissing` (409 `site_archive_missing`, "This version's site was
  removed from <destination>: only the newest N versions are kept."). `Promote` and `CopyApp` take the source's `Site` and copy the
  object into the target's own key and destination (`copySiteArchive`: Get then Put, at most 50 MB through Caravana), so each app's
  `_sites/<app>/` holds every archive it uses and retention and delete stay per app. The promotion keeps the target's domains etc. as
  for images (`promoted`), and takes `site` and the Caddyfile.
- **D9 Retention and delete.** After a site deployment ends (healthy, failed or superseded), `pruneSiteArchives(appID)` lists
  `_sites/<app>/` in each destination the app's recorded definitions name and deletes every `<sha>.tar.gz` that isn't kept: the
  archives of the newest N healthy deployments with a recorded definition, of every pending or running deployment and of the stored
  app (045's rule, `keep_deployments`). `DeleteApp` deletes every archive under `_sites/<app>/` in those destinations. A failure to
  delete is logged and never fails a deploy or a delete (as 048's DNS records). A destination used by a stored site app counts in
  `UsedBy`, so it can't be removed under the site.
- **D10 API 0.75.0.** `PUT /v1/apps/{id}/site` (`deploySite`): body `text/html`, `application/zip`, `application/gzip` (or
  `application/octet-stream`), at most 50 MB (`http.MaxBytesReader`, 413 `site_too_large`); query `singlePage` (bool) and
  `destination`; `If-Match` (412 `app_changed`), `If-None-Match: *` (409 `app_exists`); the `Caravana-Origin-*` headers. Answers as
  `deployApp` (202 and the deployment). Codes `site_refused` (422, field `site`, the entry in the message), `site_too_large`,
  `site_store_unavailable` (502), `site_archive_missing` (409), `not_a_site` (409); `no_backup_destination` reused. Schemas:
  `Service.site` (`Site`), `Deployment.site` (from the recorded definition: `archive`, `size`, `files`). Scope rule (deploy tokens),
  access rule (deploy at the place; the service decides maintain per D7), audit (`deployed`/`created` through `noteDeploy`).
- **D11 CLI.** `caravana deploy <app> --site <file|folder> [--single-page] [--wait]`; a folder is packed by the CLI into a tar.gz
  (`archive/tar`, regular files and directories only, symlinks refused naming the entry). `apiclient` gains a raw-body call.
  caravana-action gains `site:` (a file or folder, packed with `tar -czf`) on a branch of `../caravana-action`, not pushed.
- **D12 Console.** New app gets a sixth tab **Static site** (`/apps/new?from=site`, `POST /apps/new/site`, `multipart/form-data`,
  50 MB): name, place, the file, a domain, "Single-page app". With no destination the tab says so first and has no form. The
  Deployments tab of a site app has **Upload a new version** (`POST /apps/{id}/site`, the page's revision) in place of the image
  Deploy form; each history entry of a site deploy says "Site `a1b2c3d4` · 176 KB · 12 files". Configure › Source of a site app shows
  the site (archive, size, files, where it is kept, single-page) read-only, and Services shows Caddy as "Served by Caddy". Forms work
  without JavaScript. A designer pass on the tab and the upload form.
- **D13 No migration.** Archives are derived from the stored app and the recorded definitions; nothing new is stored.
- **D14 Not in it:** a build step (CI builds `dist/` and uploads it), `_redirects`/`_headers`, an MCP upload tool, serving without a
  bucket, a site inside a Compose app, several site services in one app, editing the Caddyfile.

## Deviations (phase A)

- **The image is pinned by digest alone** (`caddy@sha256:003a…`): with the tag beside it, the registry resolver warns on every deploy
  that the tag is ignored.
- **The health check is always `/.well-known/caravana-health`,** answered by Caddy itself. With D1's "`/` when there is an
  `index.html`", an upload that adds or removes the root `index.html` changed `health.path` too, so a deploy-level person couldn't
  upload it (D7). The files are checked against their SHA-256 by `caravana-site` before Caddy starts.
- **Validation doesn't read `Source`** (constitution II): a service with a `Site` must be the app's only service, whatever the
  source kind; `site.Apply` (the input side) is what checks a stored app is a site.
- **The Caddyfile has two `handle` blocks:** the health path in its own, the files in the other, because with `try_files` before
  `file_server` a single-page site's health path was rewritten to `/index.html`. Run with the pinned image and `caddy validate`
  (R1, docker on the Mac): `/` and a subfolder's index, `404.html` with 404, the single-page fallback, the health path (also with no
  `index.html`), a bare 404 with no `404.html`, gzip.
- **`__MACOSX/`** (Finder's zip metadata) is left out with a warning, or a Finder zip of `dist/` would never unwrap.
- **Memory:** `Normalize` holds the unpacked files (up to 200 MB) in memory; the service runs one normalization at a time.

## Deviations (phase B)

- **Bucket operations are in `service`** (`sitearchives.go`) over `internal/s3` through 063's injectable client factory; `deploy` only
  writes the task's variable.
- **A grace of 10 minutes:** the clean-up never deletes an archive younger than that, because an upload is in the bucket a moment
  before the app naming it is saved, and a concurrent deployment's clean-up could otherwise remove it. The clean-up runs in the
  background, never under the deploy lock or in the watcher's path.
- **The exists check is a `List` of the exact key with its size**, so a truncated object isn't trusted.
- **The clean-up reads the stored app and the 500 newest deployments** to find the destinations an app used; an archive left in a
  destination only older deployments named is reached by the app's delete.
- **A promotion between a site service and a non-site service is refused** (`not_a_site` on `services.<name>`); a target with no
  services yet becomes a site app.
- **`SiteOptions.Domain`** gives a new site its domain (the console's tab asks for one).

## Deviations (B3, B4)

- **The upload route reads its own limits:** `deploySite` sets a 10 minute read deadline (the server's 30 s `ReadTimeout` would cut a
  50 MB upload on a slow link), refuses a `Content-Length` over 50 MB before reading, and wraps the body in `http.MaxBytesReader`
  (413 `site_too_large`); a body that fails to read for another reason is 400 `bad_request`.
- **`DeploySite` checks `If-Match` and `If-None-Match` before it unpacks or uploads** (the atomic check at save stays): a stale
  revision had put the archive in the bucket before the 412.
- **`NoSiteDestinationError` is exported** so the API can give `no_backup_destination` the site's own words instead of the backup
  tab's "set one with PUT /v1/backups/destination".
- **The API has no `domain` query:** `SiteOptions.Domain` is the console's (Phase C). A site made through the API has no domain until
  `deployApp` gives one, with the stored app's `site` carried back as `getApp` gave it.
- **`Source.kind` of the contract gained `site`** (it listed `image` and `compose`).
- **The CLI's `Env` gained `Stat` and `DirFS`** (nil means every `--site` is a file), so a folder can be told from a file and read in tests.

## Deviations (review)

- **A saved destination reaches the sites at once:** `repointBackups` (a destination saved, the default or a project's default
  changed, and once at start) also rewrites every site's `caravana-site` variable, written only when it differs. Before, a rotated
  and revoked key broke every site copy that restarted or moved until its next deploy, and a store restored by 063 (which leaves
  task variables out) served no site.
- **A definition deploy checks the archive it names:** when a deploy that is neither an upload nor a rollback or promotion names a
  site archive or destination the stored app doesn't serve, the archive must be in the bucket, else 409 `site_archive_missing` on
  `services[i].site.archive`. A typo or a pruned archive no longer registers and fails the copies' download.
- **The task reserves 64 MB** (was 32), enough for rclone's download on a Nomad without memory oversubscription, which ignores the
  256 MB ceiling.
- **Control characters (C0 and DEL) in an entry's name are refused**, beside NUL.

## Research to confirm in the lab

- R1 The Caddyfile above: `/` serves `index.html`, a subfolder's `index.html`, `404.html` with status 404 when present (a bare 404 when
  not), `try_files` for a single-page app, `encode` with `Accept-Encoding`, the health path, and Caddy reading `/alloc/data/site`.
- R2 The rclone image has `sha256sum` and `tar -xzf` (BusyBox), and the prestart task's non-zero exit fails the copy so the rollout
  reverts.
- R3 A copy restarted (`alloc restart`) while Caravana is stopped runs the prestart task again and serves.
- R4 The lab's reach: the gate's bucket (`gate-s3`, bridge, static port 9000) is at the node's address, which the copies reach and the
  Mac, where the in-process Caravana runs, does not (Lima forwards only sockets the guest listens on, and Nomad's port mapping is a
  DNAT rule). The lab gives the in-process Caravana an S3 transport whose dialer sends the node's `:9000` to a port Lima forwards
  (a small host-network forwarder job, or the bucket job on host networking), keeping the signed Host header as it is. Test only.

## Research, lab observed (2026-11-29)

Through the gate step `static-site` and the console step `console-static-site`, in the lab (Nomad 2.x, Caddy 2.11.9 from the pinned
digest, the rclone image of the backup jobs, Lima VM `caravana-lab`).

- **R1 Caddy serves the archive as the Caddyfile says.** `/alloc/data/site` is what the `web` task serves: `/` the home page (with
  `Content-Type: text/html`), a subfolder's `index.html` at `/sub/`, `/assets/app.css` as `text/css`, `/missing/page` the site's `404.html`
  with status 404, a bare 404 when the site has none (not the home page), `Content-Encoding: gzip` for a 1 KB page asked with
  `Accept-Encoding: gzip`, and the health path `/.well-known/caravana-health` 200 with and without `index.html`. With `?singlePage=true`
  the same files (the same archive, so nothing is uploaded again) give a new Caddyfile: an unknown path serves `/index.html`, real files
  and subfolders still serve themselves, and the health path is still 200. A zip of `dist/…` is unwrapped (four files, not a folder).
  A rollback to an earlier deployment restores the earlier Caddyfile with its archive.
  One timing fact: right after a rollout reports healthy, Traefik may still send a request to a copy of the old version for a moment
  (blue/green promotion), so a check of a path that differs between versions must wait for the answer, not read it once.
- **R2 The prestart task works, and its failure is loud.** The rclone image has `sha256sum` and `tar -xzf` (every deploy above passed the
  script's checksum and unpack). With the archive in the bucket replaced by other bytes and the copy restarted, the task exits non-zero
  with `caravana-site: the downloaded site does not match its checksum`; with the object deleted, `caravana-site: the download of the site
  failed (exit status 4)`. Nomad retried the task by its restart policy between the two (the second line appeared in the same job),
  and neither line, nor the log, holds the key or the endpoint. The rollout's own revert on a failing prestart task was not run in the lab
  (the forced failure was on a restart of a live copy, not on a deploy).
- **R3 A copy restarted while Caravana is stopped serves.** With Caravana stopped (the lab's `WhileCaravanaStopped`), `Allocations().RestartAllTasks`
  on the live copy ran `caravana-site` again (a new `Started` event), then `web`, and the page answered through Traefik with Caravana
  still down; Caravana started again afterwards on the same data.
- **R4 The lab's reach.** From the Mac, the node's address (`192.168.5.15:9000`) and `127.0.0.1:9000` are both closed while the gate's
  bucket runs: Lima forwards a socket the guest listens on, and Nomad's bridge port mapping is a DNAT rule. A forwarder job in the VM
  (`alpine/socat`, group network mode `host` **and** the docker config's `network_mode = "host"`: the group's mode alone leaves the
  container on Docker's bridge, as 044's R5 found) listens on `0.0.0.0:19000` and forwards to `<nodeIP>:9000`; Lima forwards 19000 to the
  Mac's `127.0.0.1:19000` within seconds. The lab's Caravana reaches it through `Service.SetS3HTTPClientForTests`, an `http.Client`
  whose dialer sends `<nodeIP>:9000` to `127.0.0.1:19000` (`gateTarget.RouteS3`), the request and its signed `Host` header untouched.
  Test only: a real host's Caravana runs beside the bucket and the step sets no route there.

## Constitution check

- I: no new runtime dependency or Go module (archive/zip, archive/tar, compress/gzip are the standard library).
- II: the input normalizes into `app.App`; the helper task is named in II (patch 1.3.1); `Translate` stays pure (the archive and the
  destination path come from the app and the settings; the key is only in the variable).
- III: no floating artifact: the archive is pinned by SHA-256 in the definition, checked by the helper before serving; the image is
  pinned by digest; same payload twice changes nothing.
- IV: every refused entry names itself; a site without `index.html` warns.
- V: the console's tab and form call `Service.DeploySite`, the API's route is in `openapi.yaml` 0.75.0 in the same change.
- VI: running copies need nothing from Caravana; a moved copy fetches from the bucket. The export writes the helper and names its
  variable.
- VII: the destination's key lives in Nomad Variables only (the destination's own and the task's copy), never in the job, the
  export, an answer, a log or SQLite (sentinel tests).
- VIII: table tests for `internal/site`, goldens for the job and the export, the script under a real `sh` with a fake `rclone`.

## Phases

- **A** Model and pure parts: `internal/site`, `app.Site` + validation + `ImagesOnlyChange`, `nomadjob` (helper task, script,
  `StaticImage`/`DefaultStaticImage`, `HelperImages`, goldens `site*`, HCL export), constitution 1.3.1.
- **B** Flow: `deploy` (site variable), `service` (bucket operations over `internal/s3`, `DeploySite`, upload hook, rollback check, promotion and copy,
  prune and delete, destination usage), API route and openapi 0.75.0 with the scope, access and audit tables, CLI.
- **C** Console: New app tab, upload form, history line, Configure; designer pass.
- **D** Lab: gate step `static-site`, console step `console-static-site`; caravana-action `site:`; changelog note; CLAUDE.md; docs via
  `caravana_docs`.
