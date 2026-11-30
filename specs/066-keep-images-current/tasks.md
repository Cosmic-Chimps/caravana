# 066 Tasks

## Phase A1: pure pieces and the store
- [ ] T001 `internal/imagetags`: `ParseVersion`, `Newest` (plan D2) with table tests (prefix, parts, suffixes, pre-releases, dates,
      `latest`, majors never crossed); a test forbids network imports.
- [ ] T002 `imagetags.Judge` (plan D7) over a small finding type (advisory, package, severity, fixable, kev); table tests.
- [ ] T003 `registry.Client.Tags` (plan D3) with pagination and the auth flow; tests against `registrytest` (bearer, basic,
      credentials, a foreign `Link` host ignored, 20 pages cap, errors never quote a body). `Deployer.ListTags`.
- [ ] T004 Migration 0053 (plan D4, D5, scan_runs trigger `candidate`, `deployments.image_update`) and store methods with tests
      (settings get/save, candidates upsert/list/delete/fail, `DeploymentRecord.ImageUpdate`), `scanKeep` includes candidates.

## Phase A2: service
- [ ] T005 `app.TriggerAutoUpdate`, validation, who-words base.
- [ ] T006 Check (D6): `CheckImageUpdates`, in the daily pass; tests with fake registry and scanner.
- [ ] T007 Readers (D12): `ServiceScan.Update`, `Rebuild`, `AppScanView.Settings`; settings get/save with field errors and audit.
- [ ] T008 Update (D8): `UpdateImages` with `made.prepinned`, kept Compose rewrite, `image_update` record, failed_image on failure.
- [ ] T009 Auto (D10) with hour window, failed image, no principal; notify trigger.
- [ ] T010 Needs-you (D11): items only with Better update or KEV; item update fields; tests.
- [ ] T011 Build pull (D9): `image-resolve-mode=pull` in `BuildScript`, script test, goldens.

## Phase B: API
- [ ] T012 Routes (D13), access and scope rules, audit, openapi 0.77.0, contract tests, walks.

## Phase C: console
- [ ] T013 Security tab, settings form, Check now, Update, Build again, needs-you group, Operator › Security, history entry
      (contract `console.md`); UI tests; app.css rebuilt.
- [ ] T014 Designer cycle (review, critique, last look) and its fixes.

## Phase D: docs
- [ ] T015 `docs/image-scanning.md` (updates), the CI rebuild recipe, changelog.d, CLAUDE.md summary.

## Phase E: lab and review
- [ ] T016 Gate step `image-updates` (registry tag moves from alpine:3.14.0 to 3.14.10; candidate scanned, Update deploys, finding
      resolves; auto mode does it alone within the window) and console step `console-image-updates`.
- [ ] T017 Code review by `caravana`; fixes.
