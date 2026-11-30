# 064 Static sites: tasks

The decisions are in `plan.md` (D1–D14, R1–R3). Each phase ends with `go build ./...`, `go vet ./...`, `go tool staticcheck ./...`,
`gofmt -l .` and the touched packages' tests.

## Phase A: model and pure parts

- [x] A1 `internal/site` (pure, no disk, no network): `Normalize(r io.Reader, contentType string) (Archive, error)` with `Archive{Bytes,
  SHA256, Size, Files, HasIndex, Warnings}`, the limits and refusals of D4 as `*site.Error{Entry, Reason}`, the single-folder unwrap,
  the deterministic tar.gz of D3, `Caddyfile(singlePage bool) string`, `NewApp(id string, a Archive, o Options) app.App` and
  `Apply(stored app.App, a Archive, o Options) (app.App, error)` (keeps everything but `Site`, the Caddyfile and the health path).
  Table tests: each refusal names its entry, zip slip, symlink and hardlink in zip and tar, a zip bomb by ratio, too many entries,
  duplicate after unwrap, a single HTML file, a top-level folder unwrapped, same files in another order give the same bytes and SHA,
  no `index.html` warns. A test forbids `net`, `os` file access and `internal/store|service|deploy` imports.
- [x] A2 `internal/app`: `SourceSite`, `Service.Site *Site` (`site`, `omitzero`), validation of D1 with field paths
  (`services[i].site.archive`, …), `ImagesOnlyChange` treats `site.archive`, `site.size`, `site.files` like `image` (D7), `WithoutSecretValues`
  and clones keep it.
- [x] A3 `internal/nomadjob`: `Settings.StaticImage`/`DefaultStaticImage`, `HelperImages` gains it; the `caravana-site` prestart task
  (D5) with `SiteVariablePath`, `SiteScript`, the template; reserved task name; goldens `site` and `site-singlepage`; the HCL export writes
  the task and its header names the variable; the script tested under a real `sh` with a fake `rclone` (good archive, wrong SHA, download
  failure: each exits non-zero with its step, never the key).
- [x] A4 Constitution 1.3.1: II names the `caravana-site` prestart task (064); Sync Impact Report updated.

## Phase B: flow, API, CLI

- [x] B1 `internal/deploy`: `WriteSiteVariable(ctx, appID, service, dest)` (`remoteKeys("SITE", dest)` + `SITE_PATH`), deleted with the
  app's other variables; `CARAVANA_STATIC_IMAGE` in `internal/config` and `cmd/caravana`. The bucket operations live in `service`
  (`sitearchives.go`) over `internal/s3` through the injectable client factory 063 uses (`s3ClientOf`), keyed
  `<prefix>/_sites/<app>/<sha>.tar.gz`, as 063's self-backup does: `deploy` is for Nomad.
- [x] B2 `internal/service`: `DeploySite` (D6) with the `made.upload` hook, destination resolution (D2), `ErrNotASite`, `*SiteStoreError`,
  the variable write before `Register` in `deployRecorded`, rollback check (D8), `Promote`/`CopyApp` copy the archive (D8), prune after a
  site deployment ends and delete with the app (D9), `UsedBy` counts site apps. Tests with the fake bucket (`s3test`) and the fake Nomad,
  and a sentinel test: the destination's key in no job, answer, record, log or SQLite file.
- [x] B3 `internal/api`: `PUT /v1/apps/{id}/site` (D10), openapi 0.75.0 (operation, `Site` schema, `Deployment.site`, codes), the scope
  rule and `allowedForDeployTokens`, the access rule, audit; the contract test passes. The deploy token path never reads the body.
- [x] B4 `internal/apiclient` raw-body call; `internal/cli` `deploy --site` (D11) with tests against `apitest.Fake`.

## Phase C: console

- [x] C1 New app › Static site tab and `POST /apps/new/site` (D12), the no-destination notice, refusals at the file input.
- [x] C2 Deployments tab: Upload a new version for a site app; history entry line; Configure › Source and Services for a site app.
- [x] C3 `consoleAccess` and parity tables; `tools/ui-css.sh build`; the roles walk.
- [x] C4 Designer pass (caravana_designer) on the tab and the upload form: approved after the last look (42e7531, 057b59e).

## Phase D: lab, action, docs

- [x] D1 Gate step `static-site` (`cmd/caravana/gate_static_site_test.go`): the single HTML served through Traefik; a zip with a subfolder;
  rollback to the first version; Team only; a copy restarted while Caravana is stopped still serves; refusals (no destination, zip slip,
  a symlink, the size limit); the destination's key in no job, export, answer, log or SQLite file. R1–R3 recorded in this plan.
- [x] D2 Console step `console-static-site` uploads through the form.
- [x] D3 `../caravana-action`: inputs `site:` and `single-page:` on its branch `site-input` (`03fb6f6`), not pushed.
- [x] D4 `changelog.d/hb43-static-sites.md` (e05bdfd) and the CLAUDE.md section (cec3d99). The guide page and its screenshots are
  `caravana_docs`'s, on its own docs branch, asked for on 2026-11-29 with the review's note on the bucket key.
