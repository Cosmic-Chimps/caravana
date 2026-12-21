# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What we're building

Caravana: an open source, self-hosted PaaS (Heroku-style) on **HashiCorp Nomad**
instead of Docker Swarm or Kubernetes. Two first-class front doors: the HTMX web UI in this repo,
and a public HTTP API whose first client is a .NET Aspire integration (`PublishToCaravana`,
separate C# repo).

- Vision, principles and roadmap: @docs/vision.md
- **The rules every change must follow**: @.specify/memory/constitution.md
- Ordered plan: `docs/plan.md`. Aspire and Bella Baxter feature context: `docs/integrations.md`
- Target layout and Go conventions with C# comparisons: `docs/go-guide.md`

Rules live only in the constitution. Don't restate them here; amend it with `/speckit-constitution`.

## Facts every change needs

Picked from the feature histories (linked in the index below); each history keeps the full story.

- Lab: run one `TestLab` or `TestConsoleLab` at a time, they share the lab VM. Run one step with
  `-run 'TestLab/^(api-needs-token|<step>)$'` or `-run 'TestConsoleLab/^console-(sign-in|<step>)$'`.
  The lab stops at its first failure, so a stale step hides every step after it.
- Lab memory: the VM is small, so clear review apps before a lab step, or a deploy fails for lack of
  memory. `go test` caches a passing lab run unless something changed: add `-count=1` to run it again.
- Lab from a worktree: take `eval "$(deploy/dev/lab.sh env)"` from the main checkout (a worktree has no
  `deploy/dev/.data/env`). The lab's Traefik and `nomad.hcl` come from the branch that last ran
  `deploy/dev/lab.sh up`.
- Generated files: `internal/ui/static/app.css` comes from `tools/ui-css.sh build` (never edit it); vendored
  and our own scripts in `internal/ui/static/js` are pinned with checksums in `tools/ui-vendor.versions`
  and checked by `tools/ui-vendor.sh check`. CI checks both.
- API: `api/openapi.yaml` changes (and its version moves) with every endpoint or schema change. Every new
  API route needs a rule in `internal/api/access.go` (`accessRules`), every console route one in
  `internal/ui/access.go` (`consoleAccess`): routes without a rule are refused, and the role walks fail.
  Deploy tokens are refused by the scope middleware's default deny unless `scopeRules` lists the route.
  A console-only route goes in `api/parity_test.go`'s `consoleOnly` with its reason.
- Audit: the service notes each change with `s.audit` once it is stored. An API write that notes nothing
  gets a fallback entry and a warning in the log; a console post that notes nothing leaves no entry.
  `TestEveryWriteRouteLeavesOneEntry` walks every non-GET API route; exceptions are named in `auditExempt`.
- Model fields: a new field of `app.App` is `omitempty` (numbers and structs `omitzero`), so no stored
  app's `revision` moves; the API's encoder writes a zero number under `omitempty`.
- Migrations: a migration that rebuilds a table another table references starts with
  `-- caravana: foreign_keys off`, or the rebuild cascades deletes (foreign keys are enforced since 054).
- Secrets: no page, answer, error, log line, job, export or SQLite file holds a secret value; tests
  search for a sentinel (`s3cret-sentinel-…`). A new secret-bearing path gets such a test.
- Nomad calls and time: every Nomad call has a known limit, and every answer arrives before the server's 30 s
  WriteTimeout. A request shares one 10 s clock of Nomad time over its reads and short writes, GET or post
  (`service.NomadReadLimit`, `deploy.WithReadLimit`, 75bk); the writes that wait longer are named in `postlimit.go` of
  `ui` and `api`. A new Deployer or Variables method takes `limitRead` or `limitWrite`, or is named in the guard test
  with its reason. A long read (a follow, a download, the terminal) drops it with `deploy.WithoutReadLimit`. A change
  that must not stop halfway (a deploy, Stop/Start, a schedule run, Delete) runs on `ownTime` (not cancelled, off the
  clock) with a budget of its own (`s.budgetAfter`, km2t's `DeleteBudget`), and its record is written on a context of
  its own, never on one that has just run out (73nw). Work that can't fit before the WriteTimeout goes to a watcher in
  the background, or the handler extends its write deadline (km2t). Errors say which: unreachable, "didn't answer in
  time" (chosen by `service.NomadTimedOut(err.Error())`, never by `errors.Is(err, context.DeadlineExceeded)`, which a
  dial timeout also matches), refused, or cancelled (zzzj, p235). A call Nomad didn't answer may still have been
  applied: look before calling it failed (tsc2, 63x3).
- Exec: Nomad can answer an alloc exec with exit 0 and no output while the command goes on running (its Docker driver
  inspects the exec before it starts), so its output is lost. It can also end an exec with an error (`ErrExecFailed`)
  after the command started, so an error is no proof that nothing ran (gzcc, 020.5 history). A step run by exec proves it ran with a marker (stdout or
  a result file); an early-answered step is followed in its result file, run again only when it marked no start within
  `Timing.UnansweredWaits` (about 15 s), never taken for a success (`followStep`, 061 history). It can also start without its standard input, so a step's input ends with a line
  (`nomadjob.StepInputEnd`) and a script that doesn't find it does nothing and is run again. The sqlite engine's
  copy, upload, download and stage steps and the opensearch engine's follow the same rule (`deploy/steprun.go`); so do Run a
  command and a schedule in a copy, whose command runs through a marking wrapper (`Deployer.RunCommand`, `deploy/commandrun.go`).
  Nomad never stops an exec's command when the exec ends, at its deadline or cancelled: the command runs on. A wrapper
  command past its limit, or whose caller cancelled (a Stop, a closed request, Caravana stopping), is stopped by its session
  on a context of its own, and called stopped only when a check finds none of it left (`stopCommand`, pp6d and b44w in the
  020.5 history). The wrapper marks its session before it reads its input, so one held there with no start mark is
  stopped with the wrapper itself counted (pgrh), also when it was followed after an early answer, and a stop
  that finds none of it left and no start mark after it proves the command never ran (`NeverRan`, 4n6f); a lost or
  pending copy proves nothing (ggb9).
- Needs-you: a new attention kind gets its words in `service.ProblemParts`
  (`TestEveryKindSaysTheSameWordsEverywhere` walks `service.AttentionKinds`).
- Docs: a change that alters what a user sees or does updates its guide page under `docs/` and its
  screenshot (made by `site/scripts/screenshots/run.sh`, never by hand) in the same branch.

## Features

Product features go through Spec Kit (`/speckit-specify` → `/speckit-plan` → `/speckit-tasks`
→ `/speckit-implement`), one feature per git branch. Nomad runs in a Lima Linux VM
(`deploy/dev/`), because Nomad bridge networking needs Linux. From the Mac, apps are at
`https://<name>.localhost:8443`.

Each feature's story (what was built, its decisions, lab facts and results) is in its history file, in the
order the features were written up. A feature whose spec folder is missing has its history in `docs/history/`,
which the documentation site doesn't publish (only the pages `site/pages.mjs` names are). A new feature adds
its history file and one line here.

- 001 App model and translator: spec specs/001-app-model-translator/, history specs/001-app-model-translator/history.md
- 002 Control plane skeleton: spec specs/002-control-plane-skeleton/, history specs/002-control-plane-skeleton/history.md
- 003 Deploy flow: spec specs/003-deploy-flow/, history specs/003-deploy-flow/history.md
- 004 Webhook redeploy: spec specs/004-webhook-redeploy/, history specs/004-webhook-redeploy/history.md
- 005 VM HTTPS proof: spec specs/005-vm-https-proof/, history specs/005-vm-https-proof/history.md
- 006 Minimal auth: spec specs/006-minimal-auth/, history specs/006-minimal-auth/history.md
- 007 HTMX console v1: spec specs/007-htmx-ui-v1/, history specs/007-htmx-ui-v1/history.md
- 008 Secrets: spec specs/008-secrets-provider/, history specs/008-secrets-provider/history.md
- 009 Compose translator: spec specs/009-compose-translator/, history specs/009-compose-translator/history.md
- 010 Databases and backups: spec specs/010-database-backups/, history specs/010-database-backups/history.md
- 011 Rollback and export: spec specs/011-rollback-export/, history specs/011-rollback-export/history.md
- 012 One-command install: spec specs/012-one-command-install/, history specs/012-one-command-install/history.md
- 013 Memory per service: spec specs/013-memory-per-service/, history specs/013-memory-per-service/history.md
- 014 Console v2: spec specs/014-console-v2/, history specs/014-console-v2/history.md
- 015 Compose file edit: spec specs/015-compose-file-edit/, history specs/015-compose-file-edit/history.md
- 016 Volume backups: spec specs/016-volume-backups/, history specs/016-volume-backups/history.md
- 017 Private registries: spec specs/017-private-registries/, history specs/017-private-registries/history.md
- 018 Notifications: spec specs/018-notifications/, history specs/018-notifications/history.md
- 019 Projects and environments: spec specs/019-projects-environments/, history specs/019-projects-environments/history.md
- 019.5 Create without deploying: spec specs/019.5-create-without-deploy/, history specs/019.5-create-without-deploy/history.md
- 020.5 App actions: spec specs/020.5-app-actions/, history specs/020.5-app-actions/history.md
- 020 Deploy from CI: spec specs/020-deploy-from-ci/, history specs/020-deploy-from-ci/history.md
- 020.6 Terminal: spec specs/020.6-terminal/, history specs/020.6-terminal/history.md
- 026 Publish to Caravana: spec specs/026-publish-to-caravana/, history specs/026-publish-to-caravana/history.md
- 026.5 MCP server: spec specs/026.5-mcp-server/, history specs/026.5-mcp-server/history.md
- 021 Console IA: spec specs/021-console-ia/, history specs/021-console-ia/history.md
- 022 Schedules: spec specs/022-schedules/, history specs/022-schedules/history.md
- 023 Domains: spec specs/023-domains/, history specs/023-domains/history.md
- 024 Logs: spec specs/024-logs/, history specs/024-logs/history.md
- 025 Monitoring: spec specs/025-monitoring/, history specs/025-monitoring/history.md
- 027 Operator view: spec specs/027-operator-view/, history specs/027-operator-view/history.md
- 028 Light theme: spec specs/028-light-theme/, history specs/028-light-theme/history.md
- 029 SQLite backups: spec specs/029-sqlite-backups/, history specs/029-sqlite-backups/history.md
- 030 Update from the console: spec specs/030-update-from-console/, history specs/030-update-from-console/history.md
- 031 Add a server: spec specs/031-add-a-server/, history specs/031-add-a-server/history.md
- 032 Registry paths: spec specs/032-registry-paths/, history specs/032-registry-paths/history.md
- 033 Passkeys: spec specs/033-passkeys/, history specs/033-passkeys/history.md
- 034 Bring your own certificates: spec specs/034-byo-certificates/, history specs/034-byo-certificates/history.md
- 035 App templates: spec specs/035-app-templates/, history specs/035-app-templates/history.md
- 036 Scheduled restores: spec specs/036-scheduled-restores/, history specs/036-scheduled-restores/history.md
- 037 Secret providers: spec specs/037-secret-providers/, history specs/037-secret-providers/history.md
- 038 Workload identity: spec specs/038-workload-identity/, history specs/038-workload-identity/history.md
- Supported systems: history docs/history/supported-systems.md
- 039 Backup schedule never: spec specs/039-backup-schedule-never/, history specs/039-backup-schedule-never/history.md
- 040 Schedule in a copy: spec specs/040-schedule-in-copy/, history specs/040-schedule-in-copy/history.md
- Service DNS: history docs/history/service-dns.md
- 041 Published ports: spec specs/041-published-ports/, history specs/041-published-ports/history.md
- 042 Placement and drain: spec specs/042-placement-and-drain/, history specs/042-placement-and-drain/history.md
- Nomad's event stream: history docs/history/nomad-event-stream.md
- 043 Autoscaling: spec specs/043-autoscaling/, history specs/043-autoscaling/history.md
- Network blips: history docs/history/network-blips.md
- Boot ordering: history docs/history/boot-ordering.md
- 044 Image scanning: spec specs/044-image-scanning/, history specs/044-image-scanning/history.md
- 045 Reclaim space: spec specs/045-reclaim-space/, history specs/045-reclaim-space/history.md
- 046 Database dumps: spec specs/046-database-dumps/, history specs/046-database-dumps/history.md
- Email and Telegram notifications: history docs/history/email-telegram-notifications.md
- 047 Requests: spec specs/047-requests/, history specs/047-requests/history.md
- 048 DNS providers: spec specs/048-dns-providers/, history specs/048-dns-providers/history.md
- 049 Previews: spec specs/049-previews/, history specs/049-previews/history.md
- 050 Build from Git: spec specs/050-build-from-git/, history specs/050-build-from-git/history.md
- 051 Console address: spec specs/051-console-address/, history specs/051-console-address/history.md
- 052 Backup destinations: spec specs/052-backup-destinations/, history specs/052-backup-destinations/history.md
- 053 Secret templates: spec specs/053-secret-templates/, history specs/053-secret-templates/history.md
- 054 People and roles: spec specs/054-people-and-roles/, history specs/054-people-and-roles/history.md
- 055 Host I/O: spec specs/055-host-io/, history specs/055-host-io/history.md
- 056 Drop earlier certificates: spec specs/056-drop-earlier-certificates/, history specs/056-drop-earlier-certificates/history.md
- 057 Audit log: spec specs/057-audit-log/, history specs/057-audit-log/history.md
- 058 Template inputs: spec specs/058-template-inputs/, history specs/058-template-inputs/history.md
- 059 Configure sections: spec specs/059-configure-sections/, history specs/059-configure-sections/history.md
- 060 OpenSearch apps: spec specs/060-opensearch-apps/, history specs/060-opensearch-apps/history.md
- 061 OpenSearch snapshots: spec specs/061-opensearch-snapshots/, history specs/061-opensearch-snapshots/history.md
- 063 Self-backup: spec specs/063-self-backup/, history specs/063-self-backup/history.md
- 062 Names across apps: spec specs/062-names-across-apps/, history specs/062-names-across-apps/history.md
- Files in a copy: history docs/history/files-in-a-copy.md
- The remote CLI: history docs/history/remote-cli.md
- More channels and server load alerts: history docs/history/more-channels-load-alerts.md
- A refused health check: history docs/history/refused-health-check.md
- Deploys replace only what changed: history docs/history/deploy-one-service.md
- 064 Static sites: spec specs/064-static-sites/, history specs/064-static-sites/history.md
- 066 Keep images current: spec specs/066-keep-images-current/, history specs/066-keep-images-current/history.md
- Certificate refusals and Try again: history docs/history/certificate-refusals.md
- A slow first start: history docs/history/slow-first-start.md
- The documentation site: history docs/history/documentation-site.md
- Manual-only updates and signed releases: history docs/history/manual-updates-signed-releases.md
- 067 Hardened container defaults: spec specs/067-hardened-defaults/, history specs/067-hardened-defaults/history.md
- 068 Project deploy tokens: spec specs/068-project-deploy-tokens/, history specs/068-project-deploy-tokens/history.md
- Output of a task that exits at once: history docs/history/fast-exit-output.md
- 069 Server security: spec specs/069-server-security/, history specs/069-server-security/history.md
- Limits on Nomad time: history docs/history/nomad-time-limits.md

## Current phase: 2.5 — Running real apps day to day (single node)

Phases 1 and 2 are done (gates passed 2026-10-04 and 2026-10-11); 013–017 followed from running
real apps. Reordered with the maintainer on 2026-10-16. Scope right now, in the order of
`docs/plan.md`, nothing beyond it unless asked:
- 018 Notifications: push the "needs you" problems and deploy outcomes to the owner (signed
  webhooks, Slack/Discord, ntfy) (done, branch `018-notifications`)
- 019 Organization / Project / Environment: projects, environments with copy and promotion, app
  IDs `<project>--<environment>--<name>`, one Nomad namespace (done, branch
  `019-projects-environments`)
- 019.5 Create an app without deploying it: New app's "Create without deploying", `?deploy=false`,
  apps that have no definition yet (done, branch `019.5-create-without-deploy`)
- 020 Deploy from CI: CI builds the image, the GitHub Action `Cosmic-Chimps/caravana-action`
  (its own repo, cloned beside this one at `../caravana-action`) deploys, waits and promotes;
  per-app deploy tokens; New app › "From a GitHub repo". Building on the host moved to Phase 3.
  (Caravana's side done, branch `020-deploy-from-ci`.)

Gate to finish Phase 2.5: on the maintainer's host, an app built from a git repo deploys to a
staging environment, is promoted to production, and a failure during it reaches the owner as a
notification. Passed 2026-10-20 with the `lacalabaza` blog: staging → production by caravana-action,
a broken commit reverted on staging and reported to ntfy (see `docs/plan.md`).

After 020 comes Phase 2.6 (added 2026-10-18): the design handoff's Developer view, one feature
per screen (020.5 app actions and Run a command (done, branch `020.5-app-actions`), 020.6 terminal into a copy (done, branch `020.6-terminal`), 021 console IA, 022 Schedules, 023 Domains, 024
Logs, 025 Monitoring and capacity; also a sqlite backup engine and an "update available" notice),
ending with the API at 1.0. Phase 2.75 (Aspire: 026 `PublishToCaravana` and 026.5 `caravana mcp`)
was done out of order and passed its gate on 2026-10-21 with Frunchy. Bella Baxter won't run on
Caravana; its secrets provider (was 027) is in the backlog. Phase 2.6 resumes with 021. From 2.6 on, `docs/plan.md` names each feature after the screen it builds
and ends Phase 4 with "The handoff, screen by screen".

Phase 3 (Cluster) has started with 031 Add a server, built from a CodeAlta task before Phase 2.6's API
1.0; its gate is three servers that survive the loss of one (`deploy/dev/cluster-test.sh` is its first form).

Out of scope for now: the rest of Phase 3 unless asked (moving work off a server, a proxy per server,
cluster certificates and updates), single sign-on and per-project Nomad namespaces (053 built people and roles), secrets from Bella Baxter (backlog),
GPUs and binaries, Amazon ECR (backlog).

## Architecture

The core flow: API/UI handler → `internal/service` → `internal/deploy` (resolve the digest via
`internal/registry`, `nomadjob.Translate`, register, watch the Nomad deployment) →
`internal/store` records the result. `cmd/caravana` only wires dependencies together.

## Commands

```bash
go mod tidy
go build ./...
go test ./...
go test ./internal/nomadjob -run 'TestTranslate/whoami' -v   # one test or subtest
go vet ./...
go tool staticcheck ./...                                     # pinned in go.mod as a tool
gofmt -l .                                                    # must print nothing
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...          # proves the no-CGO cross-compile
go run ./cmd/caravana                                         # 127.0.0.1:7070, data in ./data
go run ./cmd/caravana -webhook-listen 127.0.0.1:7071          # plus the webhook-only listener
curl -s localhost:7070/v1/health
```

```bash
go run ./cmd/caravana admin init --email you@example.com      # the first owner (asks for a password); works while the server runs
go run ./cmd/caravana admin status | reset-password
TOKEN="$(go run ./cmd/caravana admin create-token --name local)"   # an API token, printed once
curl -s -H "Authorization: Bearer $TOKEN" localhost:7070/v1/tokens
tools/ui-css.sh build              # regenerate internal/ui/static/app.css after changing internal/ui/style or templates
tools/ui-css.sh check              # fails if the committed app.css is out of date (CI runs it)
tools/ui-vendor.sh fetch           # re-download the pinned htmx + SSE extension into internal/ui/static/js (after bumping tools/ui-vendor.versions)
tools/ui-vendor.sh check           # fails if the committed scripts don't match their pinned checksums (CI runs it)
open http://127.0.0.1:7070/        # the console, after `go run ./cmd/caravana` and `admin init`; sign in
```

```bash
eval "$(deploy/dev/lab.sh env)"                               # Caravana reads NOMAD_ADDR / NOMAD_TOKEN
CARAVANA_LAB=1 go test ./cmd/caravana -run TestLab -v -timeout 20m   # opt-in end-to-end test: console steps, then the gate (~12 min)
CARAVANA_LAB=1 go test ./cmd/caravana -run TestConsoleLab -v -timeout 60m   # only the console steps (~30 min)
```

```bash
deploy/dev/lab.sh up               # start (or create) the local Nomad lab
deploy/dev/lab.sh check            # deploy whoami.json by hand and call it over HTTPS
eval "$(deploy/dev/lab.sh env)"    # NOMAD_ADDR + NOMAD_TOKEN for Caravana on the Mac
deploy/dev/lab.sh shell            # inside the VM: sudo lab-nomad <cmd> (management token)
```

```bash
tools/release.sh build 0.0.0-dev.1 /tmp/rel   # a release: tarballs per arch, install.sh, SHA256SUMS
tools/release.sh notes 0.3.0       # that version's CHANGELOG.md section: the release's notes (a v* tag without one fails)
# Release notes: each branch adds changelog.d/<name>.md (### Added|Changed|Fixed|Security|Upgrade bullets,
# changelog.d/README.md); CHANGELOG.md holds released sections only and never gets "## Unreleased" back.
tools/release.sh unreleased        # what the next release will say, gathered from changelog.d/
tools/release.sh check             # fails on a bad note file or a "## Unreleased" section (CI runs it)
bash tools/changelog-test.sh       # tests notes, unreleased, prepare, commit and check (CI runs it)
gh workflow run release.yml -f version=0.6.0   # release: gathers changelog.d/, commits, tags, builds, publishes
git tag v0.6.0 && git push origin v0.6.0        # also releases: the run gathers the tag's notes, then commits the section and the deleted notes to main if main is still the tag
tools/release.sh prepare 0.6.0     # what both run: changelog.d/*.md become "## 0.6.0 - <today>" and are deleted
tools/release.sh commit 0.6.0      # then both commit CHANGELOG.md and the deletions (git add -A), so no note is gathered twice
deploy/dev/install-test.sh         # the installer on a throwaway Lima VM: install, rerun, upgrade, rollback, uninstall (~20 min; IMAGE=debian-12|debian-13|ubuntu-26.04)
deploy/dev/install-test-all.sh     # the same on all four supported images, one after the other (before a release)
deploy/vm/host.sh up               # build a dev release and install/upgrade it on the public VM (settings in deploy/vm/host.env)
deploy/vm/host.sh prove            # the gate against the VM (~15 min), ends GATE PASSED/FAILED
deploy/vm/host.sh admin status     # sudo caravana admin <cmd> on the VM
deploy/vm/host.sh tunnel           # private access to the VM's Nomad and Traefik dashboard
eval "$(deploy/vm/host.sh env)"    # NOMAD_ADDR, NOMAD_TOKEN through the tunnel, CARAVANA_URL
shellcheck deploy/dev/*.sh deploy/vm/*.sh deploy/install/*.sh deploy/examples/*/*.sh tools/*.sh
```

```bash
npm --prefix site ci               # once: the documentation site's packages (Node 22, site/.nvmrc)
npm --prefix site run build        # collect docs/ into pages, build site/dist, check it (CI runs it on every pull request)
npm --prefix site run dev          # the site at http://localhost:4321/caravana/ (restart to pick up a changed source)
site/scripts/screenshots/run.sh    # make docs/images/ again from the demo console (~6 min; ONLY=a,b for some)
```

CI (`.github/workflows/ci.yml`) runs all of these plus `go test -race` and `go mod tidy -diff`.
Run them before saying a change is done.

## Working with the maintainer

The maintainer comes from C#/.NET and is learning Go. When introducing a Go idiom that differs
from C# (interfaces satisfied implicitly, error returns instead of exceptions, goroutines and
channels, `new(expr)` for pointer fields), add a one-line explanation in your summary. Prefer
clear, plain Go over clever Go.

Code review is done by the review workflow: `review-task` with the role briefs in `.claude/agents/caravana-*.md`
(reviewer, and designer for the console's final look). See "When a task is done: review" below.

Task sessions report to the lead session `caravana`, which judges from the report and does the merges: the `merge-*`
branches, rebuilding `internal/ui/static/app.css` (`tools/ui-css.sh build`), and the test runs the merge affects. Only
the lead merges.

The documentation (the guide in `docs/guide/`, the operator docs and screenshots) is written by the `docs-task` workflow:
a fresh session on Fable whose knowledge is `.claude/agents/caravana-docs.md`. The task session runs it when a change
alters what a user sees or does (see "When a task is done: review"); it returns a `docs-<task>` branch that the lead
merges after the feature.

## Lab runs

`TestLab` and `TestConsoleLab` share one lab VM, so two of them never run at once, from any session or worktree. Wrap
every lab run in the lab lock:

```bash
until mkdir "$HOME/.alta/locks/lab" 2>/dev/null; do sleep 15; done; trap 'rmdir "$HOME/.alta/locks/lab"' EXIT; <command>
```

## When a task is done: review

After your last commit on the task branch, run the review workflow:

`workflow("review-task", { path: "<this worktree's folder>", task: "<one line: what this task did>" })`

- Fix every `must` finding, commit, and run it again. Stop after 2 re-runs and ask the user.
- Report `nice` findings, `notMine` items and an "incomplete" verdict to the user. Don't fix `notMine` items.
- Don't merge. The user merges.
- When you're done, report to the lead session `caravana` with SendMessage (load it with ToolSearch
  `select:SendMessage` if it is deferred): the task id and branch, the commits, the verdict, the `must` findings
  you fixed, and what is left (`nice`, `notMine`, decisions for the user). Say whether it is ready to merge.
  If SendMessage is missing or the send fails (the lead may be gone), append the same report under `## Report`
  to the task's file in `.alta/tasks/` before ending, and say so in your final answer.
- Every work item ends with that report, also one with nothing to review (an investigation, a go-live, a question)
  and one that stops to wait for the user: then report what is done and what you are waiting for. When the work item
  has its own Report section, it says what goes in the report; the report still goes to the lead.
- If the change affects templates (a Docker Compose key Caravana now manages, ignores or rewrites, or the template
  format: `internal/compose/**`, `internal/templates/**`), say so in the report under **Templates impact:** which key,
  and what a template should now do.
- If the change alters what a user sees or does (the console, the API, the CLI, the installer, settings, errors), run
  `workflow("docs-task", { path: "<this worktree's folder>", task: "<one line>", notes: "<what changed for the user,
  which files and pages to read, which screenshots are now out of date>" })` after the review passes. Put its result
  (the `docs-<task>` branch, pages, screenshots, `notDone`) under **Docs:** in your report to the lead. If it fails,
  put the same notes under **Docs:** so the lead can run it. Nothing for a user to see (tests, refactors): "Docs: none".

Review roles and checks are in `.alta/review-roles.json` (the lab checks there are manual and take the `lab` lock);
the role briefs are `.claude/agents/caravana-reviewer.md` and `.claude/agents/caravana-designer.md`. The docs are
written by `docs-task` (see "Docs"), not reviewed by the workflow.

## Work items (the lead)

- Every work item you create gets one epic tag. The epics, each with one line on what it covers, are in `.alta/tags.yaml`.
- Choose the epic yourself when one clearly fits. When none fits, or two do, ask the user before creating the item:
  propose a short lowercase name (e.g. `cluster`) and its one-line description. Add a new epic to `.alta/tags.yaml`
  only after the user agrees.
- Status tags such as `later` are not epics; an item can have both.
- The work item's text says what its report must hold, never where it goes: no "report in your final answer".
  The task session sends it to you (see "When a task is done").
- Title: `<number> · <what>`. The epic and number name the Clockify entry: `[epic|number] what`.
- Design rulings before a build (wording, layout, which component): ask the `caravana-designer` subagent (Agent tool,
  `subagent_type: caravana-designer`) with the task file and the question. It answers with numbered rulings and their
  reasons; write them into the task file before the task starts, so the builder follows them and the final-look review
  checks against them. Lasting rules go into the designer brief as lessons at `/checkpoint`.
- Docs branches: merge each `docs-<task>` after its feature. When two docs branches retook the same screen, their PNGs
  conflict: merge the text, then retake those screens once from `main` after both features are in.
- Templates live in the caravana-templates repo and its session `caravana_templates`. A new one-click app (for example
  WordPress) is asked of it. When a task's report has a **Templates impact**, tell `caravana_templates` with
  SendMessage, or tell the user if it isn't running.
