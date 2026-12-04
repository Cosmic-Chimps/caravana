# Tasks: 068 Deploy tokens for a whole project

Plan: [plan.md](plan.md). Decisions are referred to as D1–D8.

## Phase A: model, store, service (US1, US2, US4)

- [ ] T001 `internal/store/migrations/0057_token_environment.sql` and `ScopeEnvironment` in `store.APITokenRecord` (columns,
  insert, scan, comment); migration test: an older token reads back with no environment (D6)
- [ ] T002 `service.TokenScope.Environment`, `Covers`, `Describe` (FR-009 words), `scopeOf` keyed on the project; table tests (D1)
- [ ] T003 `checkScope` and `checkMayDeploy` for an optional app and environment; audit `scope` value and event (D5); tests
- [ ] T004 `consoleaddress.go` counts scoped tokens by project (D5); its test
- [ ] T005 `Service.ListAppsIn` filters by the principal's scope (D4); test

## Phase B: API (US1, US2, US3)

- [ ] T006 `internal/api/scope.go`: finders return `app.Place`, `inScope`, promotion rule, preview rules need no environment,
  the two listing rules (D2, D3)
- [ ] T007 `tokenScopeJSON` with `environment`, `app` optional; `createToken`, `listTokens`, `getMe` (D8)
- [ ] T008 `api/openapi.yaml` 0.86.0: `TokenScope`, `createToken`, `listApps`, `listEnvironmentApps`, deploy-token notes (D8)
- [ ] T009 `scope_test.go`: the walk for `{shop, web}`, `{shop}`, `{shop, staging}`; promotion; previews; listing; the
  contract table gains the two listings

## Phase C: console (US3)

- [ ] T010 Settings › API tokens: the new-token form per the console rulings, `createToken` builds the scope, field errors,
  "Can do" words (D7); `tools/ui-css.sh build` if styles change
- [ ] T011 `internal/ui` tests: each kind of token from the form, a bad environment, the table's words

## Phase D: finish

- [ ] T012 `changelog.d/068-project-deploy-tokens.md` (Added), `specs/068-project-deploy-tokens/history.md`, CLAUDE.md feature line
- [ ] T013 `go build`, `go vet`, staticcheck, `gofmt -l`, `go test ./...` (race on the touched packages), cross-compile,
  `tools/ui-css.sh check`, `tools/ui-vendor.sh check`, `go mod tidy -diff`
