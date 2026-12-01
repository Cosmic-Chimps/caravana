# 066 Keep images current: the newer image that fixes the findings, and the update to it

CodeAlta task `v5n2`. The maintainer, 2026-11-30: "it's not just about demo-hotel, it's about all the containers and images … it's a
race that we are losing". Needs-you on his host reads "7 apps have fixable vulnerabilities: 24 critical packages, 3 known exploited"
(hollo 6 critical, 2 known exploited; codemagic-patch 6, 1; uptime-kuma 8; banana, demo-hotel, frunchy, ntfy 1 each).

Since 044 (scanning) and 2npj (the findings tag) the console says what is wrong in every image, every day, and nothing helps fix it.
For an upstream image the fix is almost always "run the newer image the project already published". Caravana has every piece: it
resolves tags to digests (`internal/registry`), a redeploy resolves the tag again, deploys are health-checked with auto-revert, and
the scanner scans any image by digest. This feature puts them together so that winning the race is the default. Companion: 065
(`npwk`) for the images Caravana itself pins.

## What exists that this builds on

- `Service.liveUses`: every service of every app's newest healthy deployment with its pinned image (`repo@sha256:…`). The stored
  app's `Service.Image` is what the owner wrote (`louislam/uptime-kuma:1`, `ghcr.io/fedify-dev/hollo:0.6.5`); the deployment's
  `Digests[service]` is what it ran.
- The scanner (044): `queueScan(ctx, image, trigger)` queues a registry scan of a pinned image, one at a time, with the room check
  and the 20-minute limit; `SaveScanResult` stores the findings per digest in `image_scans`/`image_findings`; `pruneScans` deletes
  the scans of images nothing keeps (`scanKeep`); the daily pass runs at `scan_settings.daily_hour`.
- `image_vulnerable` (044, 2npj): one item per app, service and package with a fixable finding at or above the notify level; the
  needs-you list folds them into one Security group with the headline "7 apps have fixable vulnerabilities: …".
- `deployRecorded` resolves each service's tag with `Deployer.ResolveWith(ctx, a, prepinned)`; a prepinned service is used as given
  (050's build uses it).
- 065: `app.TriggerUpdate` ("by Caravana") and the site-image pass, a deploy Caravana makes for the owner with no principal.
- 030: Caravana's own automatic updates at a UTC hour (`release_check.auto_update_hour`).
- `compose.ReplaceImages` rewrites `image:` values in a kept Compose file (015).
- The registry client has no tag listing yet.

## Decisions

### D1 What a candidate is

A candidate is a newer image for one service of an app's live deployment. Per service of each app that isn't stopped, has a live
(newest healthy) deployment, and whose newest deployment is that live one (none pending, running or failed after it):

1. **The tag moved.** The service's stored image has a tag (`uptime-kuma:1`, `postgres:17-alpine`, `caddy:2-alpine`, also
   `latest`) and no digest. Resolving it now gives a digest other than the live one. Candidate kind `tag`, ref = the stored image.
2. **A newer version** (opt-in per service, D4). The stored tag is a version (`0.6.5`, `v26.9.4`, `8.3.2-trixie`; D2). The
   registry's tags hold a newer version in the same line. Candidate kind `patch` or `minor` (the line it came from), ref = the image
   with the newer tag. When both 1 and 2 hold, 2 wins (the newer version usually also carries the newer base).

Never a candidate:
- a service whose stored image is pinned by digest (the owner pinned it);
- a built service (050) or a service of an app deployed from CI with an origin repository (D9: its action is a rebuild);
- a static site's `web` on Caravana's own image (065 moves it);
- an image Caravana owns (`ownImageName`).

A service with no candidate has its row removed.

### D2 Versions, pure (`internal/imagetags`)

New pure package (a test forbids `net/http`):
```go
type Version struct{ Prefix string; Major, Minor, Patch int; Parts int; Suffix string }
func ParseVersion(tag string) (Version, bool)
func Newest(current Version, tags []string, line Line) (string, bool) // Line: LinePatch or LineMinor
```
- A version tag is `[v]MAJOR[.MINOR[.PATCH]][-suffix]`, digits only in the numbers, at most three numbers. `latest`, `stable`,
  `main`, a date (`20261130`, more than 4 digits in the major), and anything else are not versions.
- A candidate tag must keep the current tag's shape: the same prefix (`v` or none), the same number of parts, and the same suffix
  (`-alpine`, `-trixie`, `-bookworm`). A suffix that itself holds a version (`-alpine3.20`) is compared as text, so it must be equal.
  Pre-releases (`-rc1`, `-beta.2`, `-alpha`, `-pre`, `-dev`, `-snapshot`, case-insensitive, anywhere in the suffix) are never
  candidates and never current-able lines.
- Patch line: same major and minor, a higher patch (a 3-part tag only). Minor line: same major, higher (minor, patch). A 2-part tag
  (`17.2`) has only a minor line (higher minor); a 1-part tag (`17`) has neither (it moves: kind `tag`). Never across majors.
- `Newest` returns the highest by (major, minor, patch).

### D3 Tag listing (`registry.Client.Tags`)

`Tags(ctx, ref) ([]string, error)`: `GET /v2/<repo>/tags/list?n=1000`, following `Link: <…>; rel="next"` (same host only, at most
20 pages, so 20,000 tags), with the same auth flow as `Resolve` (Bearer scope `repository:<repo>:pull`, Basic, stored credentials
through `Credentials`). Docker Hub, GHCR and registry:2 answer it. Errors are the client's (`ErrNotFound`, `ErrUnauthorized`,
`ErrUnavailable`) and never quote a body. The deploy package gets `Deployer.ListTags(ctx, image)` with the image timeout.

### D4 Settings, per app (beside the app document, never in it)

Migration `0053_image_updates.sql`:
```sql
CREATE TABLE app_image_updates (
  app_id   TEXT PRIMARY KEY REFERENCES apps (id) ON DELETE CASCADE,
  auto     TEXT NOT NULL DEFAULT 'off' CHECK (auto IN ('off', 'tag', 'patch')),
  hour     INTEGER CHECK (hour BETWEEN 0 AND 23),    -- NULL: any hour
  versions TEXT NOT NULL DEFAULT '{}'                 -- JSON {service: "patch"|"minor"}; absent: no version candidates
) STRICT;
```
- `auto`: `off` (the default), `tag` ("when the tag moves"), `patch` ("when the tag moves or a newer patch version exists").
- `hour`: the optional UTC hour automatic updates run in, as 030's; NULL means as soon as a better candidate is judged.
- `versions`: per service, `patch` (the default once on) or `minor`. A service not listed gets no version candidates. `auto=patch`
  deploys only `patch` candidates; a `minor` candidate is offered, never applied automatically.
- Not in the app's revision (no CI 412s), copied by neither Copy to nor a promotion (each environment chooses), deleted with the app.
  A service that leaves the app leaves the map at the next save of the settings and is ignored before that.
- An unsaved app reads as `{auto: off, hour: null, versions: {}}`.

### D5 Candidates (store)

Same migration:
```sql
CREATE TABLE image_candidates (
  app_id         TEXT NOT NULL REFERENCES apps (id) ON DELETE CASCADE,
  service        TEXT NOT NULL,
  kind           TEXT NOT NULL CHECK (kind IN ('tag', 'patch', 'minor')),
  current        TEXT NOT NULL,     -- the live pinned image (repo@sha256:…)
  ref            TEXT NOT NULL,     -- the image to write in the app: the stored one (tag) or with the newer tag
  image          TEXT NOT NULL,     -- the candidate pinned (repo@sha256:…), what was scanned and is deployed
  found_at       TEXT NOT NULL,
  failed_image   TEXT NOT NULL DEFAULT '',  -- the newest candidate whose update failed; never applied again on its own
  failed_at      TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (app_id, service)
) STRICT;
ALTER TABLE deployments ADD COLUMN image_update TEXT;     -- JSON, see D8; NULL for any other deploy
```
plus `scan_runs` rebuilt (foreign keys off, as 0048) to widen the trigger CHECK with `candidate`.
- A row is upserted when the check (D6) finds a candidate; `found_at` moves only when `image` changes. `failed_image` survives a
  new `image` (that's the point: a failure is kept until the tag points elsewhere).
- `scanKeep` (044 D10) keeps every candidate's `image`, so its scan isn't pruned.

### D6 The check

`Service.CheckImageUpdates(ctx, appID string)` (`appID` "" = every app), and a pass:
- **When**: in the scanner's daily pass, after it queued the rescans; and on Check now (API, console). The scanner must be installed:
  without it there is nothing to judge, so the check refuses `ErrScannerNotInstalled` and the daily pass doesn't run.
- For each service of D1: resolve the stored tag (kind `tag`) with the registry timeout; with a `versions` setting, list the tags (D3)
  and take `imagetags.Newest`, then resolve that tag. A registry error for one service is logged (image only, never a body) and the
  service's row is left as it was; the check goes on.
- Store the row, then queue a registry scan of the candidate's `image` with trigger `candidate` unless the image already has a stored
  result younger than a day or an open run (`queueScan` already returns the open run). The same image used by several services or
  apps is scanned once.
- Rows of services that no longer have a candidate are deleted.
- At most one check at a time (a mutex; a second Check now while one runs returns the running one's answer: 202 either way).
- Audit: an owner's Check now is noted (`requested`, settings resource `image-updates` or the app), the daily one isn't (057 D14).

### D7 Judging, pure (`internal/imagetags` or `service`, derived on every read)

`Judge(current, candidate []StoredFinding) Verdict`:
```go
type Verdict struct {
	Scanned  bool // both images have a stored result
	Fixes    Counts // fixable critical/high findings of current whose (advisory, package) the candidate doesn't have
	Remains  Counts // fixable critical/high of current that the candidate still has
	Adds     Counts // critical/high findings of the candidate whose (advisory, package) current doesn't have (fixable or not)
	Better   bool  // Scanned && Fixes.Critical+Fixes.High > 0 && Adds.Critical == 0
	KEVFixed int    // how many of the fixed are known exploited
}
```
- Findings are matched on `(advisory, package)` (IDs hash the digest, so they differ between images).
- Derived on every read from the two stored results (no stored verdict), so a rescan of either moves it, as `image_vulnerable` is.
- A candidate whose scan failed or is pending is `Scanned: false`: shown as "checking" or with the scan's reason, never Better.

### D8 Update (manual)

`Service.UpdateImages(ctx, appID string, services []string, cond Condition, trigger app.Trigger) (DeployResult, error)`:
- `services` empty = every service whose candidate is Better. Each named service must have a candidate that is Better, else 409
  `no_image_update` (field `services[i]`). An app whose newest deployment isn't its live one is 409 `no_image_update` too (no field).
  A failed or reverted update isn't in the way (`inTheWay`): the live deployment still runs and the owner may retry by hand, and the
  check (D6) goes on looking for a newer image after it. Any other deployment after the live one is.
- Needs deploy level on the app (an images-only change: `ImagesOnlyChange` lets a deployer do it).
- Builds the app from the stored one: for a `patch`/`minor` candidate the service's `Image` becomes `ref` (a kept Compose file is
  rewritten with `compose.ReplaceImages`, else dropped by the normal rule); a `tag` candidate leaves `Image` as it is.
- Deploys through `saveAndDeploy` with `cond` (the console sends the page's revision; the API takes `If-Match`), and `made.prepinned`
  set to: each updated service → the candidate's `image` (the scanned digest, not a new lookup: the tag may have moved again), and
  every other service whose stored image equals the live deployment's definition → its live digest, so nothing else moves. A built
  service in prepinned is not built (`deployWarned` builds only a built service missing from prepinned).
- The deployment records `image_update` JSON `{"services":[{"service","from","to","ref","kind","fixes":{"critical","high"}}]}`
  (`Deployment.imageUpdate`), the history says "Updated the image: fixes N findings" (designer's wording), the audit entry is the
  deploy's own (`deployed`) with the image change in its diff.
- The rollout is the normal one: sg56 replaces only the updated services' copies; a failure auto-reverts. When the deployment ends
  failed or reverted, each updated service's `failed_image` = the candidate's image.
- An app with no candidate rows or a stopped app: 409 `no_image_update` / `app_stopped` as usual.

### D9 The owner's own images: a rebuild

A service has no D1 candidate when it is built (050) or its app's live deployment came from CI with an origin `repository`. Its
`ServiceScan.rebuild` says `git` or `ci`:
- `git`: the Security tab's action is **Build again** (the existing Redeploy: the newest commit of the branch). Every build now
  resolves `FROM` from the registry (`--opt image-resolve-mode=pull` in `BuildScript`), so a rebuild takes the newest base, as
  `docker build --pull` does. The layer cache stays (a changed base invalidates the layers after it).
- `ci`: the tab says to rebuild in CI and links the guide's recipe: a scheduled workflow (weekly, `docker build --pull`, then
  caravana-action). `repository_dispatch` from Caravana is **not** built: it needs a GitHub token with write access to the owner's
  repository, which Caravana doesn't hold and shouldn't; the scheduled rebuild covers the race.
- For needs-you (D11) such services count as having no update: only KEV findings open an item.

### D10 Automatic updates

- The auto pass runs from the scanner's goroutine, at most once a minute, and right after each candidate scan ends.
- For each app with `auto != off`, not stopped, inside its hour (or `hour` NULL), whose newest deployment is the live one and has no
  deployment pending or running: the services whose candidate is Better, of kind `tag` (and `patch` with `auto=patch`), and whose
  `image` isn't their `failed_image`. Nothing left: skip.
- One `UpdateImages` for those services, trigger `app.TriggerAutoUpdate` (`"autoupdate"`), no principal (Caravana itself: the audit
  actor is `caravana`), the app's revision as the condition (a 412 is skipped silently: the owner changed it meanwhile, next pass).
- One app at a time, at most one update per app per hour (a memory map, enough: a restart tries again, which is fine since the
  candidate is still Better).
- It notifies like any deploy: `deploy.succeeded` / `deploy.failed` with trigger `autoupdate` (the who-words "by image updates", ruling R5).
- A failed candidate isn't tried again until the check finds another `image` (D5's `failed_image`).
- A failed update marks its image only when Nomad registered it (the image ran); a failure before (Nomad down, a secret provider
  unreachable) marks nothing.
- With the deploy gate on (044), an app is left alone while any image the update would deploy (the candidates and the services it
  keeps) has a fixable critical: the gate checks every image of a deployment, so it would refuse every pass.

### D11 Needs-you keeps what can be acted on

`image_vulnerable` items (per app, service, package, as today) are listed only when, for that service:
- its candidate is Better (an update exists): the item carries `Update` (`ref`, `kind`, `fixes`), or
- the package group has a KEV finding (known exploited: listed whatever the update state).

Everything else stays on the Security tab and Operator › Security, counted, never hidden, and opens no item and no notification. The
Security group's headline names the action: "3 apps can be updated to fix 14 critical" (and a clause for KEV with no update); the
designer rules the words (contract `console.md`). A rebuild-only service (D9) is never "can be updated". The notifier needs no change:
items that leave the list resolve as today.

`AttentionItem` gains `UpdateRef`, `UpdateKind`, `UpdateFixesCritical`, `UpdateFixesHigh` (API `update` object on the item).

### D12 What the readers get

- `ServiceScan.Update *ImageUpdateView` (candidate kind, ref, image, found, scan state, verdict, failed), `ServiceScan.Rebuild`
  (`git`, `ci`, ""). `AppScanView` gains `Settings` (D4).
- Operator › Security's images table: per image the apps' updates ("2 updates"), linking to each app's Security tab.
- History: `Deployment.ImageUpdate`.

### D13 API 0.77.0

- `GET /v1/apps/{id}/image-updates` (`getImageUpdates`): settings and candidates (the same views as D12).
- `PUT /v1/apps/{id}/image-updates/settings` (`putImageUpdateSettings`): `{auto, hour, versions}`; maintain level; field errors on
  `auto`, `hour`, `versions.<service>`.
- `POST /v1/apps/{id}/image-updates/check` (`checkImageUpdates`, 202) and `POST /v1/image-updates/check` (admin, every app).
- `POST /v1/apps/{id}/image-updates` (`updateImages`): body `{services?: []}`, `If-Match` optional, answers as `deployApp` (202 with
  the deployment). Deploy tokens: allowed for their own app (it is an images-only deploy), like `deployApp`.
- `ServiceScan.update`, `ServiceScan.rebuild`, `AttentionItem.update`, `Deployment.imageUpdate`, trigger `autoupdate`, codes
  `no_image_update`, scan trigger `candidate`.
- MCP: `get_app_scan` already returns the scan answer (now with `update`); no new tool.

### D14 Templates

Templates pin images by version tag (`louislam/uptime-kuma:2.5.11`, `postgres:17-alpine`) and `requires` is a Caravana version, not
an image rule: nothing in the catalog forbids a newer patch. So a template app is treated like any app: its moving tags (`postgres:17`)
get `tag` candidates, and the owner may turn version candidates on. Never across majors (D2).

## Not in it

An ignore list or VEX; reachability; changing the scanner; updates across major versions; repository_dispatch to CI (D9); version
candidates for digest-pinned images; Caravana's own images (065).

## Constitution check

- I: no runtime dependency, no Go module.
- II: no new helper task or job (candidate scans are 044's `_scan-<id>` jobs).
- III: an update deploys a digest (the scanned one), health-checked, reverting; only the updated services' copies are replaced (sg56).
- IV: an update that can't be made fails naming the service; registry errors in the check are logged and shown per service.
- V: the console and the API call the same service methods; `openapi.yaml` 0.77.0 in the same commits.
- VI: nothing Nomad-specific moves.
- VII: no secret in any new place; registry credentials are read as for a deploy.
- VIII: pure packages with table tests; service tests with the fakes; a lab gate step.

## Phases

- A1: `internal/imagetags` (D2, D7), `registry.Client.Tags` (D3), store migration and methods (D4, D5).
- A2: service: check (D6), update (D8), auto (D10), settings, needs-you (D11), readers (D12), build pull (D9), trigger.
- B: API (D13), openapi 0.77.0, MCP answer check.
- C: console (contract `console.md`), designer cycle.
- D: docs (image scanning, CI rebuild recipe), changelog, CLAUDE.md.
- E: lab: gate step `image-updates`, console step `console-image-updates`; review by `caravana`.
