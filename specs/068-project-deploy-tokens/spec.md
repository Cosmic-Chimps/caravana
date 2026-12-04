# Feature Specification: Deploy tokens for a whole project

**Feature Branch**: `alta/hushed-canon-nkcb` (CodeAlta task `r98m`, work item 46)

**Created**: 2026-12-04

**Status**: Draft
<!-- A release updates the Status line of every feature it contains: "Implemented, vX.Y.Z" (or "Implemented, unreleased" before the release). -->

**Input**: work item 46: a deploy token for every app of one project, optionally one environment. The maintainer approved
the item and its defaults on 2026-12-04.

## Today

A deploy token (feature 020) carries the scope `{project, app}`: it may deploy, read and promote the app of that name in any
environment of the project, open and close previews of the project, and nothing else (`scopeRules` in
`internal/api/scope.go`). A CI job that deploys several apps of one project holds one token per app, or a full token. The
Aspire publisher's new mode (each Aspire resource its own Caravana app in one project) uses a full token of a CI person with
`maintain` on the project, which also lets it delete and stop apps, open a terminal, run commands, change the project's
settings and environments, and manage webhooks and tokens.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - One token deploys every app of a project (Priority: P1)

A developer makes a deploy token for project `shop` with no app. Their CI deploys `web`, `postgres` and `redis` with it, creates
`worker` (a new app) with it, reads their deployments and lists the project's apps. Anything a deploy token couldn't do before
(stop, delete, terminal, run a command, tokens, settings, people, secret providers) is still refused.

**Why this priority**: it is what the Aspire publisher and work item 44 need: one bounded credential for one project.

**Independent Test**: with a token `{project: shop}`, deploy two apps of shop and create a third; each answers 202; deploying an app
of another project answers 403 `token_scope` with "this token can only deploy apps of project shop".

**Acceptance Scenarios**:

1. **Given** a token `{project: shop}`, **When** it deploys, creates, reads or promotes any app of shop in any environment, **Then**
   the call is allowed as for an app token's own app.
2. **Given** the same token, **When** it calls any route outside today's deploy-token table, or names an app of another project,
   **Then** it gets 403 `token_scope`, nothing changes.
3. **Given** the same token, **When** it lists `GET /v1/apps?project=shop`, **Then** it gets the apps of shop (those its person may
   see); without `project`, or with another project, it gets 403 `token_scope`.
4. **Given** the token's person has only `view` on shop's production, **When** the token deploys to production, **Then** it gets
   403 `not_allowed`, as a full token of that person would.

### User Story 2 - A staging token can't touch production (Priority: P1)

A developer makes a token `{project: shop, environment: staging}`. It deploys and creates any app of shop in staging, but any call
about production (deploy, read, create, promote into production) is refused.

**Why this priority**: a credential held by a pull request's workflow must not reach production.

**Independent Test**: with that token, deploy `shop--staging--web` (202), deploy `shop--production--web` (403 `token_scope`),
promote `shop--staging--web` to production (403 `token_scope`).

**Acceptance Scenarios**:

1. **Given** a token for shop in staging, **When** it calls an allowed route for an app in staging, **Then** it is allowed.
2. **Given** the same token, **When** the route names an app in production or another environment, **Then** 403 `token_scope`
   with "this token can only deploy apps of project shop in staging".
3. **Given** the same token, **When** it promotes an app of staging into production, **Then** 403 `token_scope`: promotion needs a
   token whose scope covers the target environment. A token for shop in production may promote staging's `web` into production.
4. **Given** the same token, **When** it opens or closes a preview, or deletes an app in one, **Then** 403 `token_scope`: previews
   are for tokens with no environment.
5. **Given** the same token, **When** it lists `GET /v1/apps?project=shop`, **Then** only staging's apps come back;
   `?project=shop&environment=production` is 403 `token_scope`.

### User Story 3 - Make one from the console or the API (Priority: P2)

In Settings › API tokens the developer chooses what a new token can do: everything they can do, or deploy only, to a project,
optionally one environment, optionally one app. `POST /v1/tokens` takes `scope: {project, environment?, app?}`. The token list says
what each token can do in the same words as its refusal.

**Independent Test**: create a token for shop in staging from the console; the list's "Can do" says so; the API's `GET /v1/tokens`
shows `scope: {project: shop, environment: staging}`.

**Acceptance Scenarios**:

1. **Given** the form, **When** the developer picks deploy only, project shop, environment staging and no app, **Then** the token is
   made with that scope and shown once.
2. **Given** a scope naming an environment shop doesn't have, or a preview environment, **When** the token is made, **Then** it is
   refused with a field error naming `scope.environment`.
3. **Given** a person who has deploy on shop's staging but not on production, **When** they make a token for shop in production,
   **Then** it is refused (403 `not_allowed`), as an app token is today when the person can't deploy anywhere in the project.

### User Story 4 - Tokens already made keep their meaning (Priority: P1)

Every deploy token made before 068 has a project and an app and no environment: it still means exactly the app in every
environment of its project. Full tokens stay full.

**Independent Test**: the migration on a database with a deploy token and a full token; both answer as before.

## Requirements *(mandatory)*

- **FR-001**: `service.TokenScope` is `{Project, Environment, App}`. Project is required. An empty App is every app of the project,
  existing or new. An empty Environment is every environment, previews included.
- **FR-002**: `TokenScope.Covers(place)` is the one test of "in scope": same project, and the environment and app when the scope
  names them.
- **FR-003**: a scoped token may make exactly the requests of today's deploy-token table (`scopeRules`), each for a place the scope
  covers, plus `GET /v1/apps` and `GET /v1/projects/{project}/environments/{environment}/apps` (FR-006). Everything else stays
  refused by the default deny.
- **FR-004**: promotion (`POST /v1/apps/{id}/promote` and `/promote/preview`) is allowed when the source app's project and name are
  in scope and the target place (the body's `to`) is covered.
- **FR-005**: preview calls (open, close, delete an app in one) are allowed only to a scope without an environment; delete only for
  an app the scope covers.
- **FR-006**: listing with a scoped token needs `project` to be the scope's; an environment it names must be the scope's when the
  scope has one. The answer holds only the apps the scope covers (and the person may see).
- **FR-007**: every call is still held to the token's person's role (054), unchanged.
- **FR-008**: making a scoped token checks the project exists; an environment, when named, exists in it and is not a preview; an app
  name, when given, is valid. The person needs deploy or more: on the environment when one is named, else on some environment of
  the project.
- **FR-009**: `TokenScope.Describe` says what the token may do, for every refusal and the console:
  "this token can only deploy app web of project shop", "… app web of project shop in staging",
  "this token can only deploy apps of project shop", "… apps of project shop in staging".
- **FR-010**: the API (`TokenScope` schema, `POST /v1/tokens`, `GET /v1/tokens`, `GET /v1/me`) carries `environment` and makes `app`
  optional. The contract's minor version moves.
- **FR-011**: a migration adds `scope_environment` (nullable) to `api_tokens`. Stored tokens are unchanged.
- **FR-012**: the console's new-token form chooses full or deploy-only and the scope's three parts; the token table's "Can do"
  follows FR-009 (rulings in plan D7).
- **FR-013**: the audit entry of a token's creation records the scope with its environment; the console-address facts count every
  scoped token as a deploy token.
- **FR-014**: what the Aspire publisher relies on is unchanged: a single-service app answers to its bare name across its place, and
  `GET /v1/apps/{id}` returns `app.services` and `addresses[].conflicts`.

## Success Criteria

- **SC-001**: the scope walk over every protected route passes for a project token, with and without an environment.
- **SC-002**: a staging token is refused on production and on promotion into it; listing is filtered.
- **SC-003**: every existing deploy-token test passes unchanged in meaning.

## Out of scope

- A role for tokens, or a scope of several projects.
- Tokens for a preview environment (a preview comes and goes).
- caravana-action and the Aspire publisher's own changes (their sessions are told).
