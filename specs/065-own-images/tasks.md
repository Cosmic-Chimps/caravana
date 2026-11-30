# 065 Caravana's own images: tasks

## Phase A: the list, sites follow it, the pass

- [x] A1 `internal/nomadjob/ownimages.go`: `OwnImage`, `OwnImages()`, `OwnImageOf(ref)` (D1), with tests. The test checks that every
  `Default*Image` constant is in the list, that no digest appears twice, and that `Image` isn't in `Past`.
- [x] A2 Sites follow Caravana's image (D4): one helper that replaces a site service's Caravana pin with `deployer.SiteImage()` and
  returns a warning. It runs on every path that deploys a site:
  - `DeploySite` (new app and Apply);
  - `saveAndDeploy` for a definition;
  - `Redeploy`, which saves the app when the image changed;
  - `RedeployVersion`, which also replaces the pinned digest;
  - `Promote` and `CopyApp`.

  `site.Options.Image`'s comment changes. Tests in `site` and `service`:
  - a stored site on a past pin takes the current one, with the warning;
  - an owner image stays;
  - a rollback takes the current server.
- [x] A3 `app.TriggerUpdate` (`"update"`) and the start pass `followSiteImages` (D5), one minute after start, set shorter by a test
  setter. It skips a stopped site, an undefined one, one with a pending or running deployment, one whose newest deployment isn't
  healthy, and one already on the current image. Tests use the fake Nomad.

## Phase B: whose image, in the service and the API

- [x] B1 Gate (`gateImages`): a Caravana image is never refused; a warning names it (D6).
- [x] B2 `image_vulnerable` leaves out Caravana's images. The new kind `caravana_image_vulnerable` is one item per image, admin only,
  level warning, key `caravana_image_vulnerable|||<image>`. It has `ProblemParts` words and is added to `AttentionKinds`, so
  `TestEveryKindSaysTheSameWordsEverywhere` covers it, and it goes through the notifier and `notify.Event` (`imageName`).
- [x] B3 `ServiceScan.Caravana`, `ImageScanSummary.Caravana`, and the findings' remediation for Caravana images (D6).
- [x] B4 API 0.76.0 (`api/openapi.yaml` and the JSON types):
  - the attention kind and its fields;
  - `caravanaImage` on the scan views;
  - the trigger `update`;
  - the webhook's `imageName`.

## Phase C: console (after the designer's rulings in contracts/console.md)

- [x] C1 The Security tab note, rows without "rebuild"; Operator › Security's mark.
- [x] C2 The needs-you item inside the Security group for admins; the app's tag not raised.
- [x] C3 The who-words for trigger `update`, and the warning in the history entry.

## Phase D: the image and the check

- [x] D1 `deploy/static/` (main.go, go.mod, Dockerfile, smoke.sh) and `tools/ownimages` (JSON list, `caddyfile`).
- [x] D2 `.github/workflows/static-image.yml` (build, smoke, scan, push multi-arch with SBOM and provenance, attest).
- [x] D3 `tools/own-images-check.sh` and `.github/workflows/own-images.yml` (weekly scan, one issue, rebuild trigger).
- [x] D4 `changelog.d/065-own-images.md` and the static sites page's sentence on its image. The guide and operator pages
  (`docs/image-scanning.md`, screenshots) are `caravana_docs`'s, sent after review.

## Phase E: review

- [ ] E1 The full Go checks (build, vet, staticcheck, gofmt, test, the cross-compile) and shellcheck.
- [ ] E2 Code review (`caravana`), the designer's last look, and `caravana_docs`'s pages.
- [ ] E3 Follow-up task: move `DefaultStaticImage` to the first published `caravana-static` digest, and run the lab steps
  `static-site` and `image-scan` with it.
