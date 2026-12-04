# 068 Deploy tokens for a whole project (branch `alta/hushed-canon-nkcb`)

Feature 068 (`specs/068-project-deploy-tokens`, CodeAlta task `r98m`, work item 46): a deploy token's scope grows from
`{project, app}` to `{project, environment?, app?}`, so one bounded credential deploys every app of a project (the Aspire
publisher's mode where each resource is its own app) and a pull request's workflow can be kept out of production.
`plan.md` D1–D8 are the decisions and R1–R9 the console rulings. Migration 0057, API 0.86.0, no new module, no
constitution change.

- `service.TokenScope{Project, Environment, App}` with `Covers(place)` (the one test of "in scope"), `Phrase()` and
  `Describe()`. `scopeOf` keys on the project, so a stored token with only a project is a token for every app of it;
  `store.APITokenRecord.ScopeEnvironment` and the nullable `scope_environment` column carry the rest. Tokens made before
  0057 read back with no environment.
- `internal/api/scope.go`: the finders return an `app.Place` and `inScope(find)` asks `Covers`. Promotion reads the body's
  `to` and asks `Covers(Place{source project, to, source name})`: a staging token can't promote into production, a production
  token may promote staging's app into it, and a body that isn't JSON is out of scope. Previews (open, close, delete an app
  in one) need a scope with no environment. Two read-only listings join the table, `GET /v1/apps` (the query names the
  token's project, and its environment when it has one) and `GET /v1/projects/{p}/environments/{e}/apps`; both answers
  are filtered to the scope by `ListAppsIn`, after the person's role filter.
- Making a token (`checkScope`, `checkMayDeploy`): the environment, when named, must exist in the project and not be a
  preview (`scope.environment`); the person needs deploy on that environment, or on some environment of the project when
  none is named. The audit `scope` value is `shop/web`, `shop/*`, `shop/staging/web` or `shop/staging/*`; the
  `token_created` event adds `scopeEnvironment`. `consoleaddress.go` counts every token with a project as a deploy token.
- Console (Settings › API tokens, rulings R1–R9): a "Can do" choice (`tokenKind` `all` | `deploy`), a grouped "Deploy to"
  select (`scopeTo`: `shop` or `shop/staging`, no preview environments) and "App name (optional)". The deploy rows are
  hidden by `#new:has(input[value=all]:checked)` and read by the server only when `deploy` is picked. The table's "Can do"
  is "Deploy · " + `Phrase()`; the new-token curl example reads the app, or the project's apps with the environment.
  The app page's "Deploy from CI" panel and the GitHub App flow still make app tokens.
- Deviation: the walk's `GET /v1/apps` route is in `allowedForDeployTokens` and skipped by the generic walk
  (`listingRoutes`), like the preview routes; `TestScopedTokenListing` has its shapes. The promotion walk bodies in
  `access_test.go` now say `to`, because a promotion preview without a body is out of scope.

## Results

`go build`, `go vet`, `staticcheck`, `gofmt -l`, the linux/arm64 CGO-free cross-compile, `go test` for `internal/store`,
`internal/service`, `internal/api` and `internal/ui`, `go test -race` for the API's `Scope|Token` tests,
`tools/ui-css.sh check`, `tools/ui-vendor.sh check` and `go mod tidy -diff` pass. No lab run (the change is the token's
scope; no Nomad behaviour moved).

## Review

Three runs of `review-task` (2026-12-04). Fixed: DESIGN.md's entry for the new-token form (designer must); the curl example
quotes its address, so a shell neither globs `?` nor backgrounds at `&` (designer must); `listApps` and
`listEnvironmentApps` list the 403 `TokenScope` response; a person who may deploy nowhere in the project gets
`not_allowed` before an environment is judged, so environment names can't be probed; a posted environment that is no
option reopens the select on its project; an invalid environment name is said as such. Third run: an environment
the person can't see is refused as one that doesn't exist (054's "absent"), the preview sentence is chosen by its
fixed words, the never-expires note says "only deploys", and the select's error keeps its gap.

Left to the maintainer then, decided on 2026-12-04 (the maintainer's "Decisions after the third review"):

- Fixed: secret references of an environment token (D9 in `plan.md`). `allowEnvironmentReferences` in
  `internal/service/allow.go` holds a token with `scope.environment` (not a preview), whoever made it, to the references the
  apps of that environment already have, as `allowPreviewReferences` does for a preview. It runs in `allowReferences`, which
  every path that defines or changes an app's services asks (`allowSave`, `CreateApp`, `CreateAppOnly`, a promotion's
  result, a copy). The refusal is a 403 `not_allowed` whose `field` names the reference and whose words say a token for one
  environment may only use the references its environment's apps already have. API 0.87.0 documents it.
- Fixed: the "Deploy to" select's option labels name their project ("Shop · staging", "Shop · Every environment"), which
  replaces R2's plain labels. The new-token curl example of an app token names the token's environment, else the first
  environment of the project that isn't a preview, else `<environment>`; it no longer assumes `production`.
- Accepted as it is: a staging token may promote production's app into staging, since D3 asks only that the target is in
  scope, the target keeps its own env and secrets, and a service only the source has arrives with references
  that D9 (allowReferences on the promotion's result) refuses unless the environment already has them. A token whose environment is
  deleted later stays active and inert: nothing in it can exist, so it reaches nothing (a new environment of the same name would be in its scope again); revoke it like any other.
