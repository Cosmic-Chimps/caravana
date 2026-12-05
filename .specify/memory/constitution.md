<!--
Sync Impact Report
- Version change: 1.4.0 → 1.4.1 (2026-12-05, PATCH: II's list of helpers names the `caravana-linger`
  prestart task of a schedule run, CodeAlta task z444, history docs/history/fast-exit-output.md; the rule
  itself is unchanged). Approved by the maintainer 2026-12-05.
- Modified principles: II. One Model, Many Inputs (the list only: the schedule run jobs' `caravana-linger`
  prestart task, which copies a static busybox into the run's allocation so its command runs through the
  linger wrapper and keeps its output when it ends at once)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.4.0):
- Version change: 1.3.1 → 1.4.0 (2026-12-03, MINOR: VII gains a rule, feature 067 hardened container
  defaults, GitHub #49, CodeAlta task 8g6t). Approved by the maintainer 2026-12-04.
- Modified principles: VII. Secure by Default (a new bullet: every container starts from a documented
  minimum of capabilities, no new privileges and a process limit; anything more is in the app's
  definition and shown in the console; apps from before 067 keep Docker's defaults until their owner
  turns hardening on; helpers always run with their own minimum, builds keep what rootless BuildKit needs)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.3.1):
- Version change: 1.3.0 → 1.3.1 (2026-11-29, PATCH: II's list of helpers names the prestart task of feature 064,
  static sites, CodeAlta task hb43, which its plan names; the rule itself is unchanged)
- Modified principles: II. One Model, Many Inputs (the list only: the `caravana-site` prestart task of a
  service that serves an uploaded static site, which fetches the site's archive from a backup destination
  and unpacks it before the service starts)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.3.0):
- Version change: 1.2.3 → 1.3.0 (2026-11-29, MINOR: a MUST of III changes meaning, CodeAlta task sg56)
- Modified principles: III. Safe, Reversible Deploys (the first bullet: "every deploy is a new Nomad
  job version" becomes "a deploy that changes the job is a new version, and it replaces the copies of
  only the services it changes"; a deploy that changes nothing makes no version and is recorded
  against the live one. This makes the idempotence bullet, "the same payload twice changes nothing
  except a new deployment record", true; before, the two bullets disagreed)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.2.3):
- Version change: 1.2.2 → 1.2.3 (2026-11-23, PATCH: II's list of helpers names those of feature 052,
  several backup destinations and a second copy, which its plan names; the rule itself is unchanged)
- Modified principles: II. One Model, Many Inputs (the list only: the copy jobs
  `<app>_<service>_copy-<id>`, which belong to their app, and the check jobs `_backup-check-<id>`,
  which belong to no app, like `_scan-<id>`)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.2.2):
- Version change: 1.2.1 → 1.2.2 (2026-11-23, PATCH: II's list of helpers names those of feature 050,
  build from a Git repository, CodeAlta task c9fd, which its plan names; the rule itself is unchanged)
- Modified principles: II. One Model, Many Inputs (the list only: the build jobs `<app>_build-<id>`
  and the build cache host volume `<app>_caravana-build`)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.2.1):
- Version change: 1.2.0 → 1.2.1 (2026-11-19, PATCH: II's list of helpers names those of feature 044,
  image scanning, CodeAlta task z57f, which its plan names; the rule itself is unchanged)
- Modified principles: II. One Model, Many Inputs (the list only: helpers that belong to no app,
  the scan jobs `_scan-<id>` and the host volume `caravana-scanner`)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.2.0):
- Version change: 1.1.2 → 1.2.0 (2026-11-16, MINOR: VI materially expanded for feature 041, published
  ports, CodeAlta task dfn8)
- Modified principles:
  VI. Nomad-Native, No Lock-In (networking stays bridge mode with dynamic host ports on the private
  interface, except a port the owner publishes: a static port on the host network `public`, declared
  only by the servers that expose apps directly, never a reserved port, held by one app, open while
  its copy runs through Nomad's port mapping and not through a firewall rule Caravana writes)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.1.2):
- Version change: 1.1.1 → 1.1.2 (2026-11-11, PATCH: wording only, decided by the maintainer in the
  secrets talk; closes QA issues #33, #30 and VII's part of #12)
- Modified principles:
  III. Safe, Reversible Deploys (naming a secret without a value, an explicit keep, is not a merge:
  the deploy still names every secret it holds; 008 FR-002)
  VII. Secure by Default (secrets live at `nomad/jobs/<app-id>/…`, one variable per service, as
  008 built it; a secret is a value that grants access when read, so one-way hashes and verifiers
  may live in SQLite, as 004, 006 and 023 do)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.1.1):
- Version change: 1.1.0 → 1.1.1 (2026-11-05, PATCH: II's list of today's helper tasks names the
  `caravana-sqlite` and `caravana-upload` sidecars of feature 029, which its plan names; the rule
  itself is unchanged)
- Modified principles: II. One Model, Many Inputs (the list only)
- Added sections: none
- Removed sections: none
- Templates: ✅ no change (plan, spec and tasks templates read this file); ✅ CLAUDE.md links here
- Deferred TODOs: none

Earlier report (1.1.0):
- Version change: 1.0.1 → 1.1.0 (2026-10-29, MINOR: II is materially expanded; V and VI gain
  clarifications; from the QA review, issues #10, #11 and #21)
- Modified principles:
  II. One Model, Many Inputs (the one-task-per-group rule stays for the user's model; Caravana may
  add helper tasks and helper jobs, each named in a feature's plan: `names` sidecar (009),
  `caravana-volumes` task (016), backup and restore jobs (010), schedule run jobs (022))
  V. API-First (a 202 deploy answer before Nomad reports the version returns the deployment ID and
  its `Location`; the version appears on the record, 003 research R6)
  VI. Nomad-Native, No Lock-In (Caravana's own routes, the console domain and the webhook-only
  host, are static routes in Traefik's configuration, since Caravana runs under systemd)
- Added sections: none
- Removed sections: none
- Templates:
  ✅ .specify/templates/plan-template.md, spec-template.md, tasks-template.md: no change; the
  plan's Constitution Check reads this file
  ✅ CLAUDE.md: no change; it links here
  ✅ specs/003, 012, 016 and 022 plans: point at the amended principles (next commit)
- Deferred TODOs: none

Earlier report (1.0.1):
- Version change: 1.0.0 → 1.0.1 (2026-10-24, PATCH: a clarification of VI's router-name rule for
  feature 023 Domains, decided by the maintainer)
- Modified principles: VI. Nomad-Native, No Lock-In (the router `<app>-<service>` serves a
  service's domains; a domain with per-domain options gets its own router
  `<app>-<service>-<8-hex hash of the host>`, still configured only through service tags)
- Added sections: none
- Removed sections: none
- Templates:
  ✅ .specify/templates/plan-template.md: no change; its Constitution Check reads this file
  ✅ .specify/templates/spec-template.md, tasks-template.md: no change
  ✅ CLAUDE.md: no change; it links here
- Deferred TODOs: none

Earlier report (1.0.0):
- Version change: template (unversioned) → 1.0.0
- Principles defined (all new):
  I. Small by Default
  II. One Model, Many Inputs
  III. Safe, Reversible Deploys
  IV. Fail Loudly, Never Drop Silently
  V. API-First
  VI. Nomad-Native, No Lock-In
  VII. Secure by Default
  VIII. Plain, Tested Go
- Added sections: Technology Constraints, Development Workflow, Governance
- Removed sections: none
- Templates:
  ✅ .specify/templates/tasks-template.md: tests are required (Principle VIII), Go path conventions
  ✅ .specify/templates/plan-template.md: no change; its Constitution Check reads this file
  ✅ .specify/templates/spec-template.md: no change; already requires testable stories
  ✅ CLAUDE.md: rules moved here; CLAUDE.md now links to this file
  ✅ docs/integrations.md: Aspire and Bella Baxter feature context moved out of CLAUDE.md
- Deferred TODOs: none
-->

# Caravana Constitution

Caravana is an open source, self-hosted PaaS on HashiCorp Nomad: the PaaS that grows from one
cheap VM to twenty without ever touching Kubernetes. The product vision is in `docs/vision.md`;
this document holds the rules every feature must follow.

## Core Principles

### I. Small by Default

- Caravana MUST ship as one static Go binary with SQLite storage, installable with one command.
- The control plane plus a small app MUST fit on a 2 GB VM, amd64 or arm64.
- A new runtime dependency (a service Caravana needs running) MUST NOT be added. A new Go module
  dependency MUST be justified in the commit message.

Rationale: the target user runs budget VMs; every extra moving part is a cost they pay.

### II. One Model, Many Inputs

- Every input (image, compose, git) MUST normalize into `app.App`. Nothing after normalization
  reads `Source`.
- One `App` is one Nomad job; one `Service` is one task group with one task. That is the rule for
  the user's model. Caravana may add helper tasks to a service's group and helper jobs beside the
  app's job, each named in the feature's plan. Today these are the `names` prestart sidecar (009),
  the `caravana-volumes` prestart task (016), the `caravana-sqlite` and `caravana-upload`
  poststart sidecars of a service with a `sqlite` backup (029), the `caravana-site` prestart task of a
  service that serves an uploaded static site (064), the backup and restore jobs
  `<app>_<service>_backup` and `<app>_<service>_restore` (010) with the copy jobs
  `<app>_<service>_copy-<id>` that copy a backup to another destination (052), the schedule run jobs
  `<app>_run-<id>` (022) with their `caravana-linger` prestart task, which copies a static busybox into
  the run so its command keeps its output when it ends at once (fast-exit output), and the build jobs `<app>_build-<id>` with each app's build cache, the host volume
  `<app>_caravana-build` (050; app volumes may not take the `caravana-` prefix). Helpers that belong to no app are named so no app's ID or prefix can
  match them; today these are the image scanner's jobs `_scan-<id>` and its host volume
  `caravana-scanner` (044), which exist only while the owner has the scanner installed, and the
  backup destination check jobs `_backup-check-<id>` (052), one-off jobs that test a destination or
  look for a backup in one.
- `nomadjob.Translate` MUST stay a pure function (no I/O, same input gives the same job) and is
  covered by golden-file tests.

Rationale: one model keeps translation, routing and deploys testable and the same for every source.

### III. Safe, Reversible Deploys

- A deploy MUST NOT use a floating tag. Tags resolve to `repo@sha256:...` on every deploy. A
  deploy that changes the job is a new Nomad job version, and it MUST replace the copies of only
  the services whose definition or secret values it changes; the others keep running untouched.
  A deploy that changes nothing makes no new version and is recorded against the live one.
- The update strategy MUST be health-checked with `AutoRevert: true`. Every service that
  receives traffic MUST have a health check.
- Env and secrets are declarative: each deploy fully replaces them. Values are never merged with
  earlier ones; keys the new deploy doesn't send are removed. Naming a secret without a value (an
  explicit keep) is not a merge: the deploy still names every secret it holds, and only the stored
  value is carried over.
- Deploys are idempotent upserts keyed by app ID: the same payload twice changes nothing except
  a new deployment record.

Rationale: users must be able to deploy without fear and roll back with one action.

### IV. Fail Loudly, Never Drop Silently

- Input Caravana can't honor MUST fail with an error naming the field. No field (volume, port,
  domain, anything) is ever silently dropped.
- Input that is supported but changed in meaning (e.g. `depends_on` with conditions) MUST produce
  a warning in the deploy result.
- Volumes are explicit: each becomes a declared Nomad host volume, or the deploy fails.

Rationale: a deploy that "worked" but lost a volume is worse than one that failed.

### V. API-First

- The web UI and the public API MUST call the same `internal/service` layer. No feature exists
  only in the UI.
- `api/openapi.yaml` is the contract and MUST change in the same commit as any endpoint.
  Clients (the .NET Aspire integration) are generated from it, so breaking changes need a new
  version path.
- External tools go through the API, never straight to Nomad.
- JSON bodies MUST be accepted with or without media-type parameters (`charset=UTF-8`).
- Errors are JSON `{"error": {"code", "message", "field"}}` with the correct 4xx/5xx status.
  A bad request never gets a redirect.
- Deploy responses return the deployment ID, the Nomad job version and warnings. A deploy answered
  202 before Nomad reports the version returns the deployment ID and its `Location`, and the
  version appears on the deployment record (003 research R6).

Rationale: the API has real clients from day one; the UI is one of them, not a special case.

### VI. Nomad-Native, No Lock-In

- Nomad access MUST go through the official `github.com/hashicorp/nomad/api` client, submitting
  jobs as JSON. HCL is generated only by the "export jobspec" feature.
- No Kubernetes, Docker Swarm or Consul code paths. Service discovery uses Nomad's native
  provider (`Provider: "nomad"`).
- Networking is bridge mode with dynamic host ports (container ports via `To`), on the private
  interface. The one exception is a port the owner publishes: a static host port on the Nomad host
  network `public`, which only the servers that expose apps directly declare. Such a port is
  never SSH's, HTTP's, HTTPS's, Nomad's, WireGuard's or one of Caravana's own, and is held by one
  app. It is open exactly while its copy runs (Nomad's port mapping), not through a firewall rule
  Caravana writes. Traefik routing
  is configured only through service tags, except Caravana's own routes (the console domain and the
  webhook-only host), which are static routes in Traefik's configuration because Caravana runs
  under systemd, not as a Nomad service. The router `<app>-<service>` serves a service's
  domains; a domain with per-domain options (a www redirect, Team only, a path) gets its own
  router `<app>-<service>-<8-hex hash of the host>` on the same service, so a middleware can
  attach to that one domain. Domains without options stay on the service's router.
- Any app MUST be exportable as a plain Nomad job, and uninstalling Caravana MUST leave running
  workloads untouched.
- Nomad-specific code stays inside the packages that talk to Nomad (`nomadjob`, `deploy`), so the
  orchestrator could be replaced later (Nomad's BSL terms are a business risk).

Rationale: Nomad is the product's reason to exist; users must never be trapped by Caravana itself.

### VII. Secure by Default

- Secrets live in Nomad Variables at `nomad/jobs/<app-id>/…` (one variable per service) and are
  rendered as env by a template.
  External secret providers (Bella Baxter) are optional; Caravana MUST work fully without them.
- Secret values and tokens MUST NEVER be logged. Request logging redacts env values and tokens.
- The control plane's own secrets, and those of any secret provider, live in Nomad Variables. A
  cold start of the cluster MUST NOT wait on an external secret provider being up. A secret here is
  a value that grants access when read; one-way hashes and verifiers (token, password, session and
  Team-only hashes) are not secrets and may live in SQLite.
- If an external secret provider is unreachable, running apps keep their last rendered env; only
  new deploys fail, with a clear error.
- Installs enable Nomad ACLs from the first install; multi-node clusters add Nomad TLS and an
  encrypted network between nodes.
- Every container Caravana runs starts from a documented minimum: a short list of Linux
  capabilities, no new privileges and a process limit. Anything more is asked for in the app's
  definition and shown in the console. Apps from before 067 keep Docker's defaults until their owner
  turns hardening on; Caravana's helper tasks always run with their own minimum, and build jobs keep
  what rootless BuildKit needs.

Rationale: users who never read a security guide must still end up with a safe setup.

### VIII. Plain, Tested Go

- `go build`, `go vet`, `staticcheck`, `go test -race`, `gofmt` and the CGO-free cross-compile
  (linux/amd64, linux/arm64) MUST pass before a change is done. CI enforces them.
- Every feature ships with tests: table-driven tests with the standard `testing` package, and
  golden JSON files for translator output in the package's own `testdata/` folder.
- Errors are returned and wrapped with context (`fmt.Errorf("register job %q: %w", id, err)`).
  Library code MUST NOT panic.
- `context.Context` is the first argument of anything doing I/O.
- Prefer clear, plain Go over clever Go. Interfaces are added only when a second implementation
  or a test needs one. Packages stay small under `internal/`.

Rationale: the maintainer is learning Go; code must be easy to read, change and trust.

## Technology Constraints

- Go 1.27+ (`go` line in `go.mod`), no CGO.
- HTTP: standard library `net/http` with its routing patterns. No web frameworks.
- UI: `html/template` + HTMX, assets embedded with `embed`. No SPA, no Node build step.
- Storage: SQLite via `modernc.org/sqlite` (pure Go).
- Orchestrator: Nomad 2.x. Router: Traefik v3 with its Nomad provider.
- Dev tools (e.g. `staticcheck`) are pinned with the `tool` directive in `go.mod`.

## Development Workflow

- Work follows the phases in `docs/vision.md` and the ordered plan in `docs/plan.md`. Features
  outside the current phase MUST NOT be built without the maintainer's approval.
- Product features go through Spec Kit (specify → plan → tasks → implement), one feature per git
  branch. Small infrastructure tasks (scripts, CI) may skip it.
- Every plan's Constitution Check lists each principle it touches; a violation needs an entry
  in the plan's Complexity Tracking table, or the plan changes.
- Originality: code, UI, docs text, names and branding MUST NOT be copied from Dokploy, Coolify
  or other PaaS projects. Feature ideas are fine; implementations are ours.

## Governance

- This constitution overrides other project guidance. `CLAUDE.md` holds working notes and
  commands, and links here instead of repeating rules.
- Amendments are made through `/speckit-constitution` in their own commit, with the Sync Impact
  Report updated and dependent templates brought in line in the same change.
- Versioning follows semver: MAJOR removes or redefines a principle; MINOR adds a principle or
  section, or materially expands one; PATCH clarifies wording.
- Reviews check compliance with this document; the plan's Constitution Check is the first gate.

**Version**: 1.4.1 | **Ratified**: 2026-09-30 | **Last Amended**: 2026-12-05
