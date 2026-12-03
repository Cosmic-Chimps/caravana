# Tasks: 067 Hardened container defaults

Plan: [plan.md](plan.md). Decisions are referred to as D1–D9.

## Phase A: model and Compose (US1, US2)

- [x] T001 `internal/app/security.go`: `DefaultCapabilities`, `DockerCapabilities`, `DefaultPidsLimit`, `MaxPidsLimit`,
  `Security` with `Effective` and `Exceptions` (D1, D2); `Service.Security` field (omitzero) in `app.go`
- [x] T002 `internal/app/validate.go`: validation of `services[i].security` (D2), table tests in `security_test.go`, JSON round
  trip and "an app without security marshals as before"
- [x] T003 `app.Deployment.Hardened` (omitempty) with its comment (D3)
- [x] T004 `internal/compose`: allow and map `cap_add`, `cap_drop`, `read_only`, `security_opt`, `pids_limit` (D4); remove the
  `cap_add` hint; `Overlay.Security` in `Empty()`; file + overlay refused; table tests

## Phase B: the job (US1, US2, US4)

- [x] T005 `internal/nomadjob`: `withSecurity` used by `task()` (D3); goldens for a hardened app, a hardened app with
  exceptions, hardening off with security set; existing goldens of apps without security unchanged for the app's own task
- [x] T006 `ScheduleRunJob(..., hardened bool)` and its caller `deploy.ScheduleRunJob`; schedule test
- [x] T007 `helperSecurity` on every helper task of D6's table; build unchanged; regenerate the goldens and read the diff
- [x] T008 HCL export test with the new keys; `internal/templates/check.go` translates with `Hardened: true`

## Phase C: rollout, service, API (US2, US3)

- [ ] T009 Migration `0056_app_hardening.sql` (D5) and store `AppHardened` / `SetAppHardened`; migration test (existing apps
  listed, new apps hardened, cascade)
- [ ] T010 `service/deploy.go`: `dep.Hardened` from the store; the per-service exceptions warning (D7)
- [ ] T011 Copy, promotion and previews to a new target carry the source's setting (D5)
- [ ] T012 Schedule runs pass the app's setting (T006)
- [ ] T013 `Service.Hardening` / `SetHardening` (LevelMaintain, audit `app.hardening`, no-change, never deploys)
- [ ] T014 API: `GET`/`PUT /v1/apps/{id}/hardening`, `ServiceSecurity` and `Deployment.hardened` in `api/openapi.yaml` 0.85.0,
  `accessRules`, no `scopeRules` entry; handler tests; audit walk

## Phase D: console (US2, US3)

- [ ] T015 Configure: the app's hardening state with the turn on/off form (POST `/apps/{id}/hardening`, `consoleAccess`,
  parity with the PUT) and each service's security rows (D7); `tools/ui-css.sh build` if styles change
- [ ] T016 The Compose form keeps an overlay's security on save (D4)
- [ ] T017 UI tests: both states, a service with exceptions, the role walk

## Phase E: lab, docs, constitution

- [ ] T018 Lab step `hardening` (`cmd/caravana/gate_hardening_test.go`, plan Testing) and its run; the steps that run helpers
- [ ] T019 `changelog.d/067-hardened-defaults.md` (Security, Upgrade)
- [ ] T020 Constitution VII sentence through `/speckit-constitution` (D9), its own commit
- [ ] T021 `specs/067-hardened-defaults/history.md` and the CLAUDE.md index line
- [ ] T022 CI checks: build, vet, staticcheck, gofmt, `go test -race ./...`, cross-compile, `go mod tidy -diff`,
  `tools/ui-css.sh check`, `tools/ui-vendor.sh check`
