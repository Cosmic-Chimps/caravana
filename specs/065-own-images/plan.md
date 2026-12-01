# 065 Caravana's own images: free of fixable vulnerabilities, and named as Caravana's

CodeAlta task `npwk`. The maintainer, 2026-11-30, after deploying the demo-hotel static site on 0.24.0: "since we added the
security by images/containers is like living in panic". demo-hotel's Security tab shows `web caddy@sha256:003a97808e78` with 1
critical, 21 high and 17 medium findings, 11 of them fixable:
- zlib 1.3.2-r1 → 1.4-r0;
- libcrypto3/libssl3 3.5.9-r0 → -r1;
- golang.org/x/net v0.60.0 → 0.62.0;
- klauspost/compress v1.20.1 → 1.20.2.

Each finding says "Upgrade … and rebuild the image". The owner can't do that: the image is `nomadjob.DefaultStaticImage`, pinned by
Caravana (064). On 2026-11-30 the pin is still exactly what `caddy:2-alpine` points to, because upstream hasn't released a fix. So
the findings are noise to the owner and a needs-you item nobody can act on.

## What exists that this builds on

- The pins, all digests in `internal/nomadjob`:
  - `DefaultNamesImage` (busybox);
  - `DefaultBackupImage` (rclone, also the image of `caravana-site` and the volume/sqlite upload tasks);
  - `DefaultSQLiteImage` (alpine/sqlite);
  - `DefaultScannerImage` (Grype);
  - `DefaultBuilderImage` (BuildKit);
  - `DefaultGitImage` (alpine/git);
  - `DefaultStaticImage` (Caddy).

  Each can be replaced with a `CARAVANA_*_IMAGE` setting (`nomadjob.Settings`).
- Scanning (044): only the images in a deployment's `Digests` are scanned (the services' own images). Helper tasks never show on an
  app's Security tab. Of Caravana's pins, only the static image is ever a service's image (064's `web`).
- `image_vulnerable` (044, 2npj): one needs-you item per app, service and package. It is grouped in the needs-you list's Security
  `<details>` and drives the app's tag under its status. The gate (`gateImages`) refuses a deploy whose new image has a fixable
  critical while `refuseFixableCritical` is on.
- Sites (064):
  - `site.NewApp` stores `Image: deployer.SiteImage()` in the service.
  - `site.Apply` keeps the stored image ("a stored site keeps its image").
  - A site's image is a digest, so `Deployment.Digests["web"]` is the stored image.
- sg56: a deploy that changes only the `web` group's image replaces that group alone, blue/green with its health check. A redeploy of
  a site needs only its archive, which 064's clean-up never deletes while the stored app names it.

## Decisions

### D1 One list of Caravana's own images

`internal/nomadjob/ownimages.go` (pure):

```go
type OwnImage struct {
	Role    string   // "static", "backup", "names", "sqlite", "scanner", "builder", "git"
	Name    string   // what it is, in the console's words: "Caddy for static sites"
	Image   string   // the default Caravana pins now (the Default*Image constant)
	Follows string   // the upstream tag the pin was taken from, for the weekly check: "caddy:2-alpine"
	Past    []string // the defaults earlier releases pinned, newest first
}
func OwnImages() []OwnImage
func OwnImageOf(ref string) (OwnImage, bool)
```

- `OwnImageOf` matches by the `sha256:` digest alone, against `Image` and every `Past` entry, so `caddy@sha256:X` and
  `docker.io/library/caddy@sha256:X` are the same image. It says what an image is, not where Caravana put it: the service layer
  counts an image as Caravana's only under a static site's service (D6).
- An image the owner set with a `CARAVANA_*_IMAGE` setting is never "own", unless it happens to be a digest Caravana pinned.
- `Past` starts empty for every role, except the static image's after the pin moves (D3).
- A test checks three things:
  - every `Default*Image` constant is in the list;
  - no digest appears twice;
  - `Image` isn't also in `Past`.
- The names are the designer's to rule (contract §1).

### D2 A weekly check of the pins (`.github/workflows/own-images.yml`)

- Runs every Monday at 06:00 UTC, and on demand (`workflow_dispatch`).
- `go run ./tools/ownimages` prints `OwnImages()` as JSON, so the workflow's list is the code's list.
- `tools/own-images-check.sh` (shellchecked, runnable on a Mac with Docker) scans each image with the pinned Grype (its own
  `DefaultScannerImage`), `registry:<image>`, `--only-fixed`, high and critical only.
- For an image with findings, it resolves the `Follows` tag's current digest (`docker buildx imagetools inspect`). When that digest
  differs from the pin, it scans it too, and the report says whether it fixes them: "upstream `caddy:2-alpine` is now
  `sha256:…` and fixes 9 of 11" means a one-line bump for the next release.
- The workflow keeps one open issue labelled `own-images`:
  - with findings, it creates the issue, or edits the body of the open one: one section per image, its findings, the upstream
    answer;
  - with none, it closes the open issue with a comment.
- When the static image (D3) is among the findings, it starts `static-image.yml` (`gh workflow run`): a rebuild picks up whatever
  Alpine and Go's modules have fixed since.
- Permissions: `issues: write`, `actions: write`, `contents: read`.

### D3 Caravana's own static image, `ghcr.io/cosmic-chimps/caravana-static`

**Why own it rather than wait.** Upstream Caddy images are rebuilt when Caddy releases, not when Alpine or a Go module ships a fix.
On 2026-11-30 the pinned `caddy:2-alpine` lagged Alpine (zlib, OpenSSL) and its own Go dependencies (x/net, compress), and nothing
upstream fixed it. The server of a static site is Caravana's choice, not the owner's, so Caravana answers for it. The cost: Caravana
now builds a Caddy. The build changes no Caddy code, only moves its dependencies forward within their compatibility promise, and
each build is checked before it is published.

**The build** (`deploy/static/`):
- `main.go` and `go.mod` are its own module, what xcaddy writes for a build with no plugins. A committed `main.go` replaces xcaddy:
  same result, one tool less, readable.
- The Dockerfile:
  - `go get github.com/caddyserver/caddy/v2@<release tag>`;
  - then `go get -u=patch ./...` (every dependency of the build at its newest patch, the Caddy tag put back);
  - then `CGO_ENABLED=0 go build -trimpath`.
- Research R1 (below): `go get -u=patch all` conflicts, and minor updates (`go get -u ./...`) break the build (go-jose, quic-go APIs).
  So patch updates only.
- The final stage: see R2.

**The workflow** (`.github/workflows/static-image.yml`):
- Runs weekly (Monday 05:00 UTC, before the check), on demand, when D2 asks, and on a push to `main` that touches `deploy/static/**`.
- Steps:
  1. Build linux/amd64 into the runner's Docker.
  2. Smoke-test it (`deploy/static/smoke.sh`, below).
  3. Scan it with the pinned Grype and fail on a fixable critical: nothing worse than what upstream ships is ever published.
  4. Build and push linux/amd64 and linux/arm64 with BuildKit's SBOM and provenance attestations.
  5. Attest the pushed digest with `actions/attest-build-provenance`.
- Verify a published image with `gh attestation verify oci://ghcr.io/cosmic-chimps/caravana-static@sha256:… -R cosmic-chimps/caravana`.
- Tags: `latest` and `<caddy version>-<yyyymmdd>`. Caravana pins only the digest.
- Actions are pinned by commit SHA, as `pages.yml` does. No build service outside GitHub Actions.
- The base images are named by tag (`golang:1.27-alpine`, `alpine:3.24`), so a weekly build takes their newest patch. The
  provenance records the digests each build used.
- **Smoke test** (`deploy/static/smoke.sh <image>`): runs the image with the Caddyfile Caravana writes (`go run ./tools/ownimages
  caddyfile [--single-page]`, from `site.Caddyfile`) and a small site mounted at `nomadjob.SiteDir`. It checks:
  - `/`, a nested file and the health path;
  - a 404, and the single-page fallback;
  - the content types of `.html`, `.css`, `.js`, `.svg`, `.woff2` and `.wasm`;
  - that the container runs as the same user as upstream's.
- **Moving the pin.** A release that adopts a new build:
  - sets `DefaultStaticImage` to its digest;
  - moves the old one into `Past`;
  - runs the lab steps `static-site` and `image-scan` with it.

  The first move happens after this feature merges and the workflow has published once. It is follow-up work, because nothing is
  published from a branch.

### D4 A site follows Caravana's image

- A site's `web` service whose image is one of Caravana's static pins (`OwnImageOf(img).Role == "static"`, current or past) is
  "Caravana's". Every deploy of the site gives it `deployer.SiteImage()`:
  - an upload;
  - a Configure edit;
  - a definition deploy;
  - `Redeploy` (and so the webhook);
  - `RedeployVersion` (a rollback takes the owner's old files, not the old server);
  - a promotion and a copy.
- When the image changed, the deploy warns on `services[0].image`: "This site's server is now Caravana's newer image for static
  sites (`<short new>`); it was `<short old>`."
- No stored list is needed: the past pins are in the code (D1), and a site the owner pointed at another image (`CARAVANA_STATIC_IMAGE`
  when the site was made, or a definition naming one) is left alone.
- A rollback's pinned digest for `web` is replaced along with the image.
- `site.Options.Image`'s comment changes: "a stored site keeps its image" becomes "a stored site on Caravana's image follows it".

### D5 After an update, Caravana redeploys its sites itself

The maintainer's likely preference, per the task. Taken without asking, and to be confirmed at review. Nothing of the owner's
changes: the files, domains and settings stay; only the server under them moves.

- `followSiteImages` runs once, one minute after `Service.Start`, and in no other loop: the default changes only with a new binary.
- It visits each site app that:
  - is defined and not stopped;
  - has a newest deployment that is healthy (a site whose last deploy failed is the owner's to look at);
  - has no deployment pending or running;
  - has a stored image that is a Caravana pin other than `SiteImage()`.
- For each, one after the other, it calls `Redeploy` with the new trigger `app.TriggerUpdate` (`"update"`) and no principal
  (Caravana itself, so the audit log's actor is `caravana`).
- A failure is logged and left. The deploy reverts on its own and is a `deploy_failed` item like any other. The next start tries
  again.
- The history says it in the who-words: "by Caravana, moving to its newer server for static sites" (contract §3).
- The stored app's revision moves (its image changed), so a CI holding the old revision gets one 412 and reads again.

### D6 Whose image a finding is in

- **Where Caravana put it.** An image is Caravana's only where Caravana put it:
  - the static role applies only to a service that has a `Site`;
  - the helper roles (backup, names, sqlite, scanner, builder, git) never apply to an app's service, since they run in helper tasks
    and jobs;
  - so an owner's app that runs plain `caddy:2-alpine` (or a past rclone digest) as its own service is the owner's: its findings
    are raised as `image_vulnerable`, the gate refuses them, and their remedy is the scanner's;
  - `service.ownServiceImage(svc, image)` is the one judgement; a live use reads it through the app's recorded definition;
  - the per-image views (`ImageScans`, `ScansOf`) call an image Caravana's only when every live use of it is Caravana's placement,
    so one owner's use keeps an owner's findings visible.

- **Security tab and API.**
  - `ServiceScan.Caravana` and `ImageScanSummary.Caravana` carry the `OwnImage.Name` when the image is Caravana's (API
    `caravanaImage`, a string, absent otherwise).
  - For those images each `ScanFinding.Remediation` is "A Caravana update brings the fix." instead of vulns' "Upgrade … and rebuild
    the image."
  - The panel draws one note under the image: "This is Caravana's own image (Caddy for static sites): a Caravana update brings the
    fix." The fixable count stays as it is.
  - Operator › Security's images table marks the row the same way.
- **The gate.** `gateImages` never refuses a Caravana image. It warns instead: "Caravana's own image … has a fixable critical
  vulnerability; a Caravana update brings the fix." The owner can't change it, and refusing would block every upload of a site.
- **Needs-you.**
  - `image_vulnerable` items leave out uses whose image is Caravana's, so an app's tag under its status and its Security group line
    aren't raised by them (contract §2, the designer's ruling).
  - A new kind, `caravana_image_vulnerable`, is one item per Caravana image that at least one running app's live deployment uses, at
    or above the notify level:
    - key `caravana_image_vulnerable|||<image>`, no app, so it is the installation's and only admins see it;
    - level `warning` always;
    - fields: `Image`, `ImageName`, `Fixable` (packages), `UsedBy` (apps), and the worst package's `Package`, `PackageVersion`,
      `Advisory`, `Severity`, `FixedIn`.
  - One wording, `ProblemParts`: "Caravana's own image `caddy@sha256:003a97808e78` (Caddy for static sites), used by 2 apps, has 11
    fixable packages, the worst `zlib` `1.3.2-r1` (`CVE-…`, critical). A Caravana update brings the fix."
  - The notification (`problem.opened` / `resolved`) is the same item. One per image replaces eleven per app.
  - Where the item is drawn (inside the Security group for admins, and on Operator › Security) is contract §2.
- API 0.76.0:
  - the attention kind;
  - `caravanaImage` on `ServiceScan` and `ImageScanSummary`;
  - the trigger `update`;
  - the webhook's `imageName`.

  No new route or code.

## Research

**R1 Patch-only dependency updates build; minor ones don't** (2026-11-30, `golang:1.27-alpine`, Go 1.27.4, Caddy v2.11.9):
- `go get -u=patch all` fails: the `all` pattern takes test-only modules whose patch updates require newer minors of others.
- `go get -u=patch ./...` builds. It moved x/net v0.60.0 → v0.63.0 and klauspost/compress v1.20.1 → v1.20.5, past both fixes the
  scan named.
- `go get -u ./...` (minor) fails to compile: smallstep/certificates against a newer go-jose, and Caddy's `listeners.go` against a
  newer quic-go `qlog`.

**R2 Alpine or scratch: scratch** (2026-11-30, the pinned Grype v0.117.0 with that day's database, linux/arm64 builds).

| Image | Fixable high/critical | Findings left (any severity) | Size |
| --- | --- | --- | --- |
| upstream `caddy@sha256:003a97808e78` (the pin) | 11 (zlib, libcrypto3/libssl3, x/net, compress, stdlib…) | many | — |
| ours on `alpine:3.24` + `apk upgrade` | 0 | 21: OpenSSL advisories with no fix yet, busybox, go-jose, otel | 68 MB |
| ours on `scratch` | 0 | 4: go-jose v3 (not fixed upstream), otel `sdk/log` (medium) | 53 MB |

- Alpine reaches zero fixable, but leaves high findings the owner would still see on the Security tab, and `apk upgrade` can only
  give what Alpine has shipped.
- `scratch` holds only the Caddy binary and `/etc/mime.types`, copied as a data file from Alpine's `mailcap` (Go's built-in table
  lacks font and media types). With no OS packages there are no OS findings. Caddy needs no libc
  (`CGO_ENABLED=0`), no CA bundle (`auto_https off`, nothing is fetched) and no shell.
- The cost: a site's copy has no shell, so Terminal and Run a command answer "no shell found in this image" (020.6's message).
  Neither is something a static site needs. Files in a copy still works (Nomad's file system API, not exec).
- The task asked for Alpine and allowed scratch if research showed it was better. It does, so the image is `FROM scratch`.
- `deploy/static/smoke.sh` passed against both our scratch image and the upstream pin with the same Caddyfiles. The checks: `/`,
  a nested page, the health path, a 404, the single-page fallback, and the content types of css, js, svg, woff2 and wasm.

## Constitution check

- I (small): no runtime dependency, no Go module in Caravana's own `go.mod` (the static build is a separate module under
  `deploy/static`).
- II: a site is still one service; the helper list is unchanged.
- III: a site's server image is still pinned by digest, and it moves only through a deploy, which the health check guards.
- IV: the automatic redeploy and the image change are warnings on the deployment, never silent.
- V: the console and API read the same `service` fields, and `openapi.yaml` changes with them.
- VI: nothing Nomad-specific moves.
- VII: no secret in any new place. The image's provenance and SBOM are public.
- VIII: tests for each pure piece, a sentinel-free change.

## Phases

- A: D1, D4, D5 (model, follow, the pass), with tests.
- B: D6 service and API (gate, needs-you kind, scan views, openapi 0.76.0, notify).
- C: console (contract), with the designer's pass.
- D: D2 and D3 (the static image's files and both workflows), the docs and the changelog.
- E: review by `caravana` and the designer. The pin move is a follow-up (D3).
