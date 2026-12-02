# 064 Static sites (branch `alta/robust-perseus-jfcb`)

Feature 064 (`specs/064-static-sites`, CodeAlta task `hb43`, worktree branch `alta/robust-perseus-jfcb`): a static site from an
uploaded HTML file, `.zip` or `.tar.gz`, kept in a backup destination's bucket and served by a pinned Caddy, no image and no
registry. `plan.md` D1–D14 are the decisions and its Deviations sections (phases A, B, B3–B4) the changes; R1–R4 the lab facts; the
console contract is `contracts/console.md`. API 0.75.0, constitution 1.3.1 (II names the `caravana-site` prestart task), no migration,
no new module, no policy change.
- `internal/site` (pure): `Normalize` checks the upload (50 MB uploaded, 200 MB unpacked, 10 000 entries, no absolute path, `..`,
  backslash, NUL or another control character, non-UTF-8 name, link, device; a ratio guard against zip bombs; Finder's `__MACOSX/` left out with a warning; a single
  top-level folder unwrapped) into `*site.Error{Entry, Reason}`, and packs a tar.gz whose bytes depend only on the files (sorted, USTAR
  or GNU names, mode 0644, epoch times, a gzip header with no name or time). `NewApp`/`Apply` make the ordinary app: one service `web`,
  `caddy@sha256:…` (Caddy 2.11.9, `CARAVANA_STATIC_IMAGE`), port 80, a Caddyfile as a 060 content file, the health check always
  `/.well-known/caravana-health` (Caddy answers it, so an upload that adds or removes `index.html` changes nothing but the archive),
  and `app.Site{Archive (SHA-256), Size, Files, Destination, SinglePage}`, which pins the site in the definition the way a digest pins
  an image. A service with a `Site` is its app's only service (validation doesn't read `Source`).
- Bucket: `<prefix>/_sites/<app>/<sha256>.tar.gz` (`_sites` because an app may be called `sites`), in the destination asked for, else the
  stored site's, the project's, the default; none is `no_backup_destination`. `Service.DeploySite` (`service/sites.go`) normalizes one
  upload at a time (a semaphore: up to 200 MB in memory), checks `If-Match`/`If-None-Match` first, and puts the archive through the
  `made.upload` hook of `saveAndDeploy`, after every check and before the app is saved; the same files put nothing and make no job
  version. `service/sitearchives.go` goes through `internal/s3` with 063's client factory; the clean-up after a deployment ends runs in
  the background, keeps 045's set (stored app, pending and running deployments, the newest `keep_deployments` healthy ones) and never
  deletes an archive younger than 10 minutes; `DeleteApp` deletes the app's archives; a destination a site uses can't be removed;
  `repointBackups` (destination saved, defaults changed, start) rewrites every site's task variable, so a rotated key reaches the
  copies without a deploy; a definition deploy naming an archive the app doesn't serve now must find it in the bucket (409
  `site_archive_missing` on `services[i].site.archive`).
  `RedeployVersion` refuses a pruned archive (409 `site_archive_missing`); `Promote` and `CopyApp` copy the archive into the target's
  folder (a site and a non-site service are `not_a_site`).
- Nomad: the `caravana-site` prestart task (`nomadjob/site.go`, goldens `site*`) runs the backup image, renders its own variable
  `nomad/jobs/<app>/web/caravana-site` (`remoteKeys("SITE", dest)` + `SITE_PATH`, written by `Deployer.WriteSiteVariable` before every
  register) into `secrets/site.env`, downloads with rclone, checks the SHA-256, unpacks into `/alloc/data/site` and fails the copy
  with one line naming the step (never rclone's output). The Caddy task can't read that variable. No `artifact` block (its key would
  sit in the job's URL). The HCL export writes the task and names the variable.
- API: `PUT /v1/apps/{id}/site` (`deploySite`; `text/html`, `application/zip`, `application/gzip`, octet-stream; 413
  `site_too_large`; `?singlePage`, `?destination`, `?domain` (task 2d27, API 0.78.0: a new site's domain, or one added
  to a stored site that lacks it; checked with `app.ValidHost`, and `onSiteDomain` names every refusal about it `domain`:
  400, 409 `domain_taken`, 403 `not_allowed` below maintain); CLI `--domain`), codes `site_refused` (422, field `site`),
  `site_store_unavailable` (502), `site_archive_missing`, `not_a_site`; `Service.site`, `Deployment.site`, source kind `site`. A deploy
  token may upload for its own app (path-only scope rule; the body is never peeked); a new archive is deploy level
  (`ImagesOnlyChange` treats `site.archive|size|files` like `image`), a new app, `singlePage` or `destination` maintain. CLI
  `caravana deploy <app> --site <file|folder>` (a folder is packed by the CLI); caravana-action inputs `site:` and `single-page:` on
  its branch `site-input` (`03fb6f6`, not pushed).
- Console (`internal/ui/siteform.go`): New app › **Static site** (fifth of six tabs, the row wraps: `cv-tabs-wrap`), domain required
  there, "Kept in" with two or more destinations, no form without one; a site app's Deployments tab has Upload a new version in place
  of the image form; history entries and Configure name the site; Services draws the health path as Caddy's. The access rule reads the
  place from at most the first 64 KiB of the multipart body (`peekMultipart`). New CSS `.cv-file`, `.cv-check-hint`. The designer
  approved the pages on 2026-11-29.
- Lab: gate step `static-site` (`gate_static_site_test.go`, 335 s) and console step `console-static-site` (45 s) passed on 2026-11-29.
  The in-process Caravana reaches the gate's bucket through `gateTarget.RouteS3` (a dialer sending the node's `:9000` to a host-network
  forwarder job on 19000 that Lima forwards; `Service.SetS3HTTPClientForTests`), research R4.
