# 068 Deploy tokens for a whole project

CodeAlta task `r98m` (work item 46). Spec: [spec.md](spec.md). API 0.85.0 → 0.86.0 (0.87.0 with D9), migration `0057`.

A deploy token's scope grows from `{project, app}` to `{project, environment?, app?}`. The route table (`scopeRules`) stays the
same list of routes plus the two listings; each rule now asks "does the scope cover this place" instead of "is this the token's
app". The person's role is checked as before, so a token never does more than its person.

## Constitution Check

- I Small by default: no dependency, one nullable column.
- II One model: no change to `app.App`.
- III Safe deploys: unchanged; a project token deploys through the same paths.
- V API-first: `api/openapi.yaml` changes in the same commit (`TokenScope`, `POST /v1/tokens`, `GET /v1/me`, `listApps` and
  `listEnvironmentApps` say what a deploy token gets), version 0.86.0. The console and the API call the same
  `CreateScopedAPIToken`.
- VII Secure by default: the default deny stays; no route is added to what a token can call except two read-only listings,
  filtered to the scope. Tokens are stored as hashes, as before.
- VIII Plain Go: table tests; no new interface.

No violation; Complexity Tracking is empty.

## Decisions

### D1 The scope type

`internal/service/apitokens.go`:

```go
// TokenScope is what a deploy token is limited to: the apps of project Project, only those in
// Environment when it is set, and only the app named App when it is set. The app need not exist yet.
type TokenScope struct {
	Project     string
	Environment string // "": every environment of the project, previews included
	App         string // "": every app of the project, existing or new
}

// Covers reports whether a request about the app at place is inside the scope.
func (sc TokenScope) Covers(place app.Place) bool
```

`Phrase` builds ("app web" | "apps") + " of project shop" + (" in staging" | ""); `Describe` (FR-009) is "this token can only deploy " + `Phrase()`, and the console takes `Phrase()` (R6).
The words with an app and no environment are exactly today's.

`scopeOf` makes a scope when `ScopeProject` is set (an app no longer has to be). The store record gets `ScopeEnvironment`; its
comment says: ScopeProject set makes a deploy token; ScopeApp and ScopeEnvironment narrow it.

### D2 Route rules

`internal/api/scope.go`: `scopeFinder` returns an `app.Place` (project, environment, name) instead of project and name: every
finder already has the environment (`PlaceOf` of an ID, or the `{environment}` of the path). `ownApp` becomes
`inScope(find)`: `ok && sc.Covers(place)`.

| Route | Rule |
| --- | --- |
| the eleven `{id}` routes of today, `POST /v1/apps`, the two place calls | `inScope(finder)` |
| `POST /v1/apps/{id}/promote`, `POST /v1/apps/{id}/promote/preview` | source's project and name in scope (environment not asked), and `Place{project, body.to, name}` covered (D3) |
| `POST /v1/projects/{project}/environments` (open a preview) | `sc.Environment == ""`, project is the scope's, body name is a preview name |
| `DELETE /v1/projects/{project}/environments/{environment}` | `sc.Environment == ""`, project is the scope's, environment is a preview |
| `DELETE /v1/apps/{id}` | place covered, and its environment is a preview |
| **new** `GET /v1/apps` | query `project` is the scope's; query `environment`, when the scope has one, is empty or the scope's |
| **new** `GET /v1/projects/{project}/environments/{environment}/apps` | `sc.Covers(Place{project, environment, ""})` with the app part ignored: project is the scope's, environment is the scope's when it has one |

The two `promote` routes read the body's `to` with `peekBody`. A promotion body that isn't JSON is out of scope (403), as for every
other body rule.

### D3 Promotion

Recommended default, approved: refuse a promotion whose target the scope doesn't cover. A staging token can't promote into
production; a production token may promote staging's `web` into production (it reads the source's definition, which a
production token for the project may read: the source is in its project). `copyApp` stays refused (not in the table).

### D4 Listing

`Service.ListAppsIn` drops the apps the principal's scope doesn't cover (`PrincipalFrom(ctx).Scope`), after the role filter it
already applies. The rule (D2) makes the request explicit about its project, so a token never gets an empty list for a project it
can't see: it gets 403 `token_scope`.

### D5 Making one

`checkScope`: project valid and existing; app, when set, a valid name; environment, when set, a valid name, existing in the
project (`app.NewFieldError("scope.environment", "project %q has no environment %q", ...)`), and not a preview
(`"a preview environment can't be a token's scope"`).

`checkMayDeploy`: with an environment, the person's level at that environment must be deploy or more; without one, deploy on some
environment of the project (today's rule). An owner or admin always may.

The audit entry's `scope` value: `shop/web` (today's), `shop/*`, `shop/staging/web`, `shop/staging/*`. The `token_created` event
adds `scopeEnvironment`.

`consoleaddress.go` counts a token as a deploy token when `ScopeProject != ""` (it tested `ScopeApp`).

### D6 Store and migration

`internal/store/migrations/0057_token_environment.sql`: `ALTER TABLE api_tokens ADD COLUMN scope_environment TEXT;` (no rebuild,
no foreign key work). `apiTokenColumns`, the insert and the scan carry it (`nullString`). Migration test: a token stored before
reads back with an empty environment.

### D7 Console (rulings: see "Console rulings" below)

Settings › API tokens › New token: a choice between a full token and a deploy-only one, the project and environment, the optional
app. The token table's "Can do" uses the FR-009 words. `internal/ui/settings.go` `createToken` builds the scope from the form;
field errors for `scope.environment` show under the environment control. No new console route.

The app page's "Deploy from CI" panel (an app token for that app) and the GitHub App flow (`githubapp.go`) stay app tokens.

### D8 API contract

`TokenScope`: `required: [project]`, `environment` and `app` optional (`Name`), description of each. `TokenInfo.scope`,
`CreateTokenRequest.scope` and `Me.token.scope` reference it. `listApps` and `listEnvironmentApps` say: with a deploy token,
`project` is required and must be the token's, and the list holds only apps in its scope. `createToken`'s description adds the
environment rules and refusals. `info.version` 0.86.0 (0.87.0 once D9 documents its refusal). `tokenScopeJSON` gets `Environment string json:"environment,omitempty"`
and `App` becomes `omitempty`.

## Tests

- `internal/service`: `TokenScope.Covers` and `Describe` table tests; `CreateScopedAPIToken` with an environment (unknown,
  preview, person without deploy there → refusals; owner ok); `ListAppsIn` with a scoped principal.
- `internal/api/scope_test.go`: the walk (`TestScopedTokenWalksEveryRoute`) runs for three scopes: `{shop, app web}` (today's
  expectations), `{shop}` (every app of shop in scope, other projects not), `{shop, staging}` (production refused). Promotion
  shapes: staging token into production refused, production token from staging allowed. Preview routes refused for an
  environment token. Listing: missing project, other project, other environment refused; answer filtered.
- `internal/store`: migration test for the column.
- `internal/ui`: the form makes each kind of token; errors for a bad environment; "Can do" words.
- `api/parity_test.go` / contract checks still pass.

## Console rulings

From the caravana-designer session of 2026-12-04. Build to these; they replace the drafts above where they differ.

- **R1 Full or deploy.** A first row titled "Can do" holds a `cv-radios` fieldset, the same markup as Theme
  (`settings.html` ~241): "Everything you can do" (value `all`, checked by default) and "Deploy only" (value `deploy`). Row
  hint: "A token acts as you." The deploy rows below carry a class like the `cv-nf-*` ones (ruling pntg); the stylesheet hides
  them with `#new:has(input[value=all]:checked)`. A browser without `:has()` shows them all; the server reads them only when
  `deploy` is picked.
- **R2 Project and environment** (changed after the third review, 2026-12-04: the option labels name their project). One
  grouped select, row titled "Deploy to". Each project is an `<optgroup label="{{DisplayName}}">`; its first option is
  "{{DisplayName}} · Every environment" (value `shop`), then each non-preview environment as "{{DisplayName}} · staging"
  (value `shop/staging`), in the project's order, because a closed select shows only the option's label and a label
  without its project says nothing. Default: the first project's "Every environment". The server checks the pair again;
  a bad one is "The environment staging isn't in project shop."
- **R3 App name.** Label "App name (optional)". Hint: "One app's name, like `web`. Leave it empty for every app of the
  project, also ones made later." (`web` in `cv-inline-mono`; the hint keeps today's class.)
- **R4 Row hint and lede.** "Deploy to" hint: "For CI. It can create apps there, deploy them, read their deployments and
  promote them, and nothing else. A token for one environment promotes only into it." The page lede (`settings.html` ~1080)
  becomes "For CI, scripts and `caravana mcp`. A token can do everything you can, or only deploy."
- **R5 "Can do" column.** "Everything" for a full token; a deploy token reads "Deploy · " + the R6 phrase.
- **R6 One phrase.** `TokenScope.Phrase()` in the service gives "app web of project shop", "app web of project shop in staging",
  "apps of project shop", "apps of project shop in staging". `Describe` is "this token can only deploy " + the phrase; the UI
  takes the phrase from the service, never builds its own.
- **R7 New-token panel.** Keep the lead line. An app token's curl example is `/v1/apps/{ID}` with the token's environment, or
  (changed after the third review) the first environment of the project that isn't a preview, or `<environment>` when the
  project has none: never an environment the project may not have. A project token's is `{{Origin}}/v1/apps?project=shop`, plus `&environment=staging`
  when it has one.
- **R8 At 390 px.** The radios wrap under the "Can do" label; the select and App name stack as today's `cv-fld` fields; nothing
  pushes the page past 390.
- **R9 Tests.** Word for word: the four phrases in Describe, the four "Deploy · …" texts, both curl examples, the R4 lede, the
  R2 refusal. "Everything you can do" with the deploy fields filled makes a full token. The select lists no preview
  environment.

The designer's two open questions are D3 (promotion needs only the target in scope) and FR-005 (no previews for a token with an
environment): both are the task's recommended defaults, which the maintainer approved.

## Decisions after the third review (2026-12-04)

- **D9 Secret references of an environment token.** A token with `scope.environment` (not a preview) may define or change
  an app only if every secret reference in it (each `from`, each template ref: provider and path) is one the apps of that
  project and environment already have (`allowEnvironmentReferences`, same shape as 054's `allowPreviewReferences`). It binds
  the token whoever made it; a token for every environment of the project, a person signed in and Caravana itself keep
  today's rules; a preview keeps its own. Without it a staging token could define an app in staging that names a production
  provider path and read it. The refusal is a `NotAllowedError` with `Field` naming the reference and its own `Reason`.
  It is asked by `allowReferences` (with the preview rule) from `allowSave` (the maintain-level branch), `CreateApp`,
  `CreateAppOnly`, a promotion's result and a copy; a deploy-level body that changes only images has the stored references.
