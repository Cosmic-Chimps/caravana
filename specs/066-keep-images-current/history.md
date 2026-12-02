# 066 Keep images current (branch `alta/supple-hummingbird-xt35`)

Feature 066 (`specs/066-keep-images-current`, CodeAlta task `v5n2`, worktree branch `alta/supple-hummingbird-xt35`): Caravana finds
the newer image that fixes a live service's findings and updates to it. `plan.md` D1–D14 are the decisions; the console's words are
the designer's rulings R1–R6 and Review in `contracts/console.md`; guide page `docs/guide/operate/image-updates.md`. Migration 0053, API
0.77.0, no new module, no policy change, constitution unchanged (candidate scans are 044's `_scan-<id>` jobs).
- A candidate (`image_candidates`, one row per app and service) is the stored tag resolved to another digest (kind `tag`), or, when the
  owner opted in per service (`app_image_updates.versions`), the newest version tag in the same patch or minor line (`internal/imagetags`,
  pure: `ParseVersion`, `Newest`; same prefix, parts and suffix, no pre-releases, never a new major; `registry.Client.Tags` lists tags,
  same-host pagination, 20 pages). None for a digest-pinned image, a built service, a service CI built (the origin repository's name is
  the image's last segment), Caravana's own images, a stopped app, or while a deployment other than a failed update is after the live one
  (`inTheWay`). The check runs in the scanner's daily pass and on Check now (`RequestImageUpdateCheck`, in the background), and queues a
  scan of each candidate with trigger `candidate`; `scanKeep` keeps candidates' scans.
- The verdict is derived on every read (`imagetags.Judge` over both images' stored findings, matched on advisory and package): Better
  when it fixes fixable critical or high findings and adds no critical.
- `UpdateImages` deploys the scanned digest through `made.prepinned` (never a new lookup) and keeps every other service on its live
  digest; a version candidate rewrites the image (and a kept Compose file). `deployments.image_update` records it. A rollout Nomad ran
  that failed marks the candidate's `failed_image`; a healthy one deletes the row. Deploy level; a deploy token for its own app.
- Automatic updates per app (`auto` off/tag/patch, optional UTC `hour`): trigger `autoupdate` ("by image updates"), no principal, at
  most once an hour per app, never a minor, never a failed image, never while the deploy gate would refuse an image of the deployment.
- Needs-you: `image_vulnerable` items only for a service with a Better candidate or a known exploited finding; the rest stays counted on
  the Security tab and Operator › Security. Every Git build passes `--opt image-resolve-mode=pull`.
- Console: the Security tab's line per service (Update, Build again, the CI recipe link), the Image updates section below the panels
  (not on a static site), the needs-you group ("has an update that fixes …", See the update), Operator › Security's Newer image column.
- Lab: gate step `image-updates` (a tag in the gate's registry moves from alpine 3.14.0 to 3.14.10; Update and the automatic update) and
  console step `console-image-updates`; `image-scan` and `console-security` turn patch candidates on. All passed on 2026-12-01.
  `console-security` once timed out waiting for the scanner's removal, with a dead `_scan-` job left; three reruns passed.
