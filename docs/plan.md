# Plan: from nothing to the vision

How we get from an empty repo to the roadmap in [vision.md](vision.md). Each numbered item
is a **Spec Kit feature**: `/speckit-specify` → `/speckit-plan` → `/speckit-tasks` →
`/speckit-implement`, one git branch per feature. The details go in each feature's spec. This file
only sets the order and the reason for it. From Phase 2.6 on, features are named after the
screens of the design handoff (`design/console/`), and "The handoff, screen by screen" after
Phase 4 says where each screen lands.

Versions checked 2026-09-30: Go 1.27.1, Nomad 2.0.7, Traefik v3.7.

## Phase 0: Groundwork (no product code)

| # | What | Done when |
| --- | --- | --- |
| 0.1 | Repo basics: `go.mod` (`module github.com/cosmic-chimps/caravana`, `go 1.27`), empty `cmd/caravana`, `.gitignore`, `LICENSE` (AGPL-3.0), GitHub Actions CI, first commit | CI is green: build, vet, test, `gofmt -l`, `CGO_ENABLED=0 GOOS=linux GOARCH=arm64` build |
| 0.2 | Constitution: `/speckit-constitution`. It **owns the rules**: vision principles, hard constraints, design rules, API rules. Then trim CLAUDE.md to state, commands and working notes, with a link to the constitution. | No placeholders left; no rule written in two places |
| 0.3 | Local Nomad lab (see below and `deploy/dev/README.md`). Plain scripts, not a Spec Kit feature. | Done 2026-09-30: `deploy/dev/lab.sh up` brings it up; `lab.sh check` deploys whoami by hand and it answers through Traefik at `https://whoami.localhost:8443` |

`scratchpad/` has its own `go.mod`, so it's a separate module and root `go build ./...` ignores
it until feature 001 deletes it.

**Why a Linux VM for the lab.** Nomad's `bridge` networking needs Linux network namespaces and
CNI plugins, and Nomad on macOS can't use Docker Desktop's VM for that. So the lab is a small
arm64 Linux VM on the Mac (Lima, native arm64; `lima-additional-guestagents` isn't needed). It
contains:

- Docker Engine inside the VM (Docker Desktop on the Mac isn't used), CNI plugins, `br_netfilter`.
- Nomad 2.0.7 as a **single-node server + client under systemd**, with a persistent data dir and
  **ACLs on**. It's close to production and a rehearsal for the installer (012). Caravana uses
  `NOMAD_TOKEN`; Traefik gets its own read-only token.
- Traefik v3 as a Nomad system job with the Nomad provider. It authenticates with a workload
  identity token scoped by an ACL policy, so there's no static token. It listens on 80/443 in
  the VM, which the Mac sees as 8080/8443: macOS only lets root bind low ports on `127.0.0.1`.
  Self-signed cert locally (`curl -k`). Real Let's Encrypt needs a public VM and a domain,
  which is feature 005.

Lima forwards the VM's ports to `localhost`, so the Caravana binary runs on the Mac against
`NOMAD_ADDR=http://127.0.0.1:4646` (`eval "$(deploy/dev/lab.sh env)"`). `lab.sh delete` plus
`lab.sh up` rebuilds the lab from scratch in about two minutes.

Learned while building the lab, for the installer (012) and later features:
- ARM VMs often report no CPU clock speed. Nomad then sees 0 MHz and places nothing, so the
  installer must detect `cpu.totalcompute = 0` and set `client.cpu_total_compute`.
- Generate the ACL bootstrap token first and pass it to `nomad acl bootstrap <file>`, so it's
  saved before Nomad accepts it.
- Nomad 2.0.1+ warns about services without `shutdown_delay`. The translator sets one (5s) so
  Traefik drops a route before its container stops.
- Locally, routers use `tls=true` with Traefik's default cert. With Let's Encrypt they add a
  `certresolver`. The translator needs this as an option, not a hard-coded value.

The hand-written `whoami` job from the 0.3 gate becomes the golden file for feature 001, so the
translator is tested against a job we know really runs. 0.3 and 001 can run in parallel.

## Phase 1: Engine (single node)

| # | Feature | Notes |
| --- | --- | --- |
| 001 | **App model + translator** | Move `scratchpad/` into `internal/app` and `internal/nomadjob`, then delete `scratchpad/`. Pure code, table tests and golden JSON. Fix the sketch's gaps: health check required, every domain/port routed or rejected, HTTPS by default, no floating tags. **Best first feature for learning Go**: no I/O, no infra. |
| 002 | **Control plane skeleton + API contract** | `cmd/caravana` (config from env/flags), `api/openapi.yaml`, `net/http` server, structured JSON errors, `charset` handling, log redaction, SQLite store with embedded migrations (`apps`, `deployments`). |
| 003 | **Deploy flow** | `POST` deploy (idempotent upsert) → resolve tag → digest from the registry (Docker Hub + GHCR, anonymous and token) → translate → register → watch the Nomad deployment → store its status and job version. Plain env vars only; secrets come in Phase 2. |
| 004 | **Webhook redeploy** | Per-app secret token, constant-time compare, same service call as 003. Token shown once, stored hashed. |
| 005 | **Real HTTPS + auto-revert, on a cheap VM** | One arm64 VM (a few €/month) with a domain. Traefik ACME HTTP-01. Scripted proof that a failing health check makes Nomad auto-revert and our deployment record says `failed`. |

**Phase 1 gate:** `traefik/whoami` is deployed by a webhook, is reachable over real HTTPS on the
VM, and a broken deploy auto-reverts.

**Status: passed 2026-10-04.** `deploy/vm/host.sh prove` printed `GATE PASSED` on an EC2
instance (Ubuntu 24.04, sslip.io names, Let's Encrypt production certificates): whoami deployed
and redeployed by webhook, a publicly trusted certificate, HTTP redirected to HTTPS, the webhook
host serving only the webhook, a broken deploy reverted by Nomad with no failed requests, and
every port but 22, 80 and 443 closed from outside. The same checks pass in the local lab
(`TestLab`).

## Phase 2: Compose + UI (the "Heroku on your own VM" experience)

| # | Feature | Notes |
| --- | --- | --- |
| 006 | **Minimal auth** | One admin login for the UI, API tokens for clients. Needed before anything is public; teams and roles stay in Phase 4. |
| 007 | **HTMX UI v1** | App list, app detail, deploy button, deployment history with live status (SSE), logs streamed from Nomad allocations. Calls only `internal/service`. |
| 008 | **Secrets** | `secrets.Provider` interface, Nomad Variables implementation, declarative replace on every deploy. Per-service, write-only; a failed deploy puts the running version's secrets back (specs/008-secrets-provider). |
| 009 | **Compose translator** | `compose-go`; loud errors for unsupported fields, warnings for changed ones, explicit host volumes. Services reach each other by name (a sidecar keeps `/etc/hosts` current); named volumes are Nomad dynamic host volumes (specs/009-compose-translator). |
| 010 | **Databases + backups** | Postgres/MySQL/Redis as regular apps pinned to a node with a host volume. Backups as Nomad periodic batch jobs to S3-compatible storage. Done for PostgreSQL (dump with the service's image, upload and retention with rclone, restore with `pg_restore --clean`; specs/010-database-backups). MySQL/MariaDB and Redis are a follow-up. |
| 011 | **Rollback + export** | Redeploy any past version from the UI or API; export any app as a plain Nomad jobspec. Done: every deployment records its definition, a past healthy one redeploys with its pinned digests, and exports are HCL from a small writer of our own, parsed and planned by Nomad in the gate (specs/011-rollback-export). |
| 012 | **One-command install** | A fresh VM becomes Docker + Nomad (ACLs on) + Traefik + Caravana. Caravana runs as a systemd service, not as a Nomad job, so a cold start never waits on anything. Done: `deploy/install/install.sh` from each GitHub release, reruns upgrade with rollback, `--uninstall` keeps the apps, the console is public on one domain (specs/012-one-command-install). |
| 012.5 | **Console v2** | What the design handoff has that no feature above brings. Done as feature 014 (specs/014-console-v2): Configure edits each service (image, env, port, domains, copies, health check, CPU, memory) and saves with a deploy, refused if the app changed since the form was drawn (`If-Match` on the app's revision in the API); New app takes a pasted Compose file with a preview, and Configure redeploys one; the Running tab shows CPU and memory per copy (Nomad's allocation stats, read only while the tab is open); the Apps home opens with a "needs you" list (failed or reverted deploys, out-of-memory kills, crash loops, unhealthy copies, failed backups and restores, no backup destination), `GET /v1/attention`. |
| 015 | **Keep and edit the Compose file** | Done (specs/015-compose-file-edit). An app made from Compose keeps the file as typed, comments included, with each deployment, and never a secret value. Configure edits the file and its overlay (preview, then deploy, refused if the app changed since the form was drawn) and shows the definition read-only. An app made before the file was kept is asked for it once. Rollback brings back the version's file, history downloads each entry's file, and secret edits, redeploys and the webhook keep it. A deploy from a definition drops it, with a warning. API 0.12.0: `getCompose`, `getDeploymentCompose`, `composeKept`. |
| 016 | **Volumes panel + volume backups** | Done (specs/016-volume-backups). A `volume` backup engine: the service stops, its volumes are archived to 010's destination with its retention, back up now and restore, and it starts again. It runs as a `caravana-volumes` prestart task in the app's own copy, triggered by restarting the copy's tasks, so a backup adds no job version. Caravana schedules these backups itself. The Backups tab has a Volumes section (mount, host path, size, last backup). API 0.13.0: `listVolumes`. First test case: Uptime Kuma 2 with its embedded MariaDB. |
| 017 | **Private registries** | Done (specs/017-private-registries). Settings › Registries keeps a user name and a write-only password or token per registry host, in a Nomad Variable (`caravana/registries/<key>`), with Test. The digest lookup (Basic and credentialed Bearer) and the node's pull both use them: each private service gets a per-task copy of the credentials that its docker `auth` block interpolates, so the job holds placeholders only. Images from any host work (ports, GitLab, Quay, self-hosted). Changing credentials updates the copies with no restarts. A refused credential is 422 `registry_auth_failed` with a console fix. API 0.14.0: `listRegistries`, `putRegistry`, `deleteRegistry`, `testRegistry`. Accepted trade-off: the credentials reach each private app's own container environment, so use a read-only token. |

**Phase 2 gate:** a real multi-service compose app runs, with a database on a host volume and a
backup that restores. 008–012 are the MVP: after 012, someone else can install and use it.

**Status: passed 2026-10-11.** On a netcup VPS (Ubuntu 24.04, amd64), installed with the
published one-line command from release `v0.1.0`, behind Cloudflare DNS: Hollo
(`deploy/examples/hollo/`) runs as two services, Hollo and Postgres 17, each on a host volume,
at its own domain with a Let's Encrypt certificate, and federates. Its image was upgraded
(0.6.16 to 0.9.22) by a deploy. A backup to Cloudflare R2, then a restore, brought back the post
written before the backup and dropped the one written after.

**Working rule from 008 on:** each feature ships its console part with it, not later (backups
on the app page in 010, "redeploy this version" in 011). Constitution V already makes the API
and the console share the service layer; this keeps the console from falling behind.

## Phase 2.5: Running real apps day to day

Reordered 2026-10-16 with the maintainer. After 017, what was missing on the maintainer's own host
was being told when something breaks, a way to group apps by project and environment, and
building from source. Aspire and Bella Baxter move to Phase 2.75.

| # | Feature | Notes |
| --- | --- | --- |
| 018 | **Notifications** | Done (specs/018-notifications). Pushes what the "needs you" list derives (failed or reverted deploys, out-of-memory kills, crash loops, unhealthy copies, failed backups and restores) and deploy outcomes to the owner. Channels are signed outgoing webhooks, Slack and Discord incoming webhooks, and ntfy, set in Settings › Notifications; their secrets live in Nomad Variables (`caravana/notifications/<id>`). A notifier diffs the list every 30 s against the problems already sent (so a flapping problem sends one "opened"), deploys queue their outcome, and a SQLite delivery queue retries twice before marking a message failed. API 0.15.0: `/v1/notifications/channels`. Email later. |
| 019 | **Organization / Project / Environment** | Done (specs/019-projects-environments). Apps live in a project and an environment; every existing app is in Default › production with its ID, so nothing moved. An app's ID is its name there and `<project>--<environment>--<name>` elsewhere, still the key of its job, router, variables, volumes and backups, so constitution VI's `<app>-<service>` router name needed no change. **One Nomad namespace, not one per environment** (lab finding, 2026-10-17): Traefik's Nomad provider watches `default` only, `namespaces=*` broke routing for every app, and a namespace list needs Traefik redeployed (a gap on 80/443 and its ACME state) each time an environment is added; secrets are already isolated per job, so namespaces wait for teams (Phase 4). Copy to environment makes the app elsewhere without deploying; promote deploys one environment's newest healthy deployment into another by digest, keeping the target's env, secrets, domains, memory, copies and backups, and refuses to delete a service. API 0.16.0, console pages for projects, copy and promote, migration 0011. The gate step `projects-promote` and the console step `console-projects` cover it. |
| 019.5 | **Create an app without deploying it** | Done (specs/019.5-create-without-deploy; added 2026-10-18 at the maintainer's request, outside the numbering). Found while setting up CI for a new app: "create" always deployed, so an image CI hadn't pushed yet gave a failed deployment, a needs-you item and a notification on day one. New app gets "Create without deploying" (with an image, or with only a name), and `createApp` / `createEnvironmentApp` take `?deploy=false`. An app with no services is stored and listed ("not defined yet") but never reaches `Translate`: a redeploy as stored of it (Deploy now, the webhook, an empty-body deploy, a past version) is 409 `app_not_defined` and records nothing; a deploy that brings a definition (API body, Compose, Configure's "Define the app" form) works as for any app. A defined app that was never deployed deploys as stored on its first webhook call. The webhook still never chooses an image. Secret values are refused on a create without deploying (names are kept). No migration. API 0.17.0: `defined` on `AppRecord` and `AppSummary`, code `app_not_defined`. The console step `console-create-only` covers it. |
| 020 | **Deploy from CI: caravana-action** | Done (specs/020-deploy-from-ci). Decided 2026-10-18 with the maintainer, instead of building on the host: the build is the heaviest thing a PaaS can do (1–3 GB and minutes of CPU for a Node or .NET app), and on one host it would compete with the apps on a 2 GB VM. CI already has the memory and the cache. So CI builds the image and Caravana deploys it. A GitHub Action, `Cosmic-Chimps/caravana-action` (its own public repo, a composite action in shell with curl and jq): redeploy, deploy with a definition (creating or defining the app on its first run), wait for healthy or failed with the deploy's warnings in the job summary, promote to another environment (019), outputs for the deployment, version and status. Caravana gains per-app deploy tokens (a token that can only deploy, promote into and read one app, the one to put in a repo's secrets) and New app › "From a GitHub repo", which creates the app without deploying it (019.5) and shows the workflow to paste with its ID, URL and the token. Drawn as `NewAppScreen`'s Git repository source and the deploy's "pushed by" trigger (the commit and the workflow run the action sends). Umbral's release workflow is the first user. Building on the host moved to Phase 3 ("Build on a build server"). |

**Gate:** on the maintainer's host, an app built from a git repo deploys to a staging environment,
is promoted to production, and a failure during it reaches the owner as a notification. Built by
CI and deployed by caravana-action (020).

**Passed 2026-10-20** on the maintainer's host (0.9.1) with the `lacalabaza` blog (Eleventy into an
nginx image on GHCR):
- caravana-action deploys `default--staging--lacalabaza` and promotes it to production.
- A commit whose container exits at start (`8355583`) failed staging's rollout on the progress
  deadline and was reverted, production was untouched and nothing was promoted, and ntfy received
  the failed deploy and the "needs you" problem.
- The fix (`7412885`) went healthy on staging and was promoted to production, with "from CI" and
  the run link in each notification.

## Phase 2.6: The Developer view, complete (single node)

Added 2026-10-18. From here on the plan follows the design handoff ("caravana console",
Handoff 2, 2026-10-04, `design/console/`, local only): every feature names the screen it builds,
and the index at the end of Phase 4 lists every screen and where it lands. The handoff draws the
whole Developer view; after 020 these are the screens it has that the console doesn't, one
feature each, in the order a single-host owner reaches for them. Nothing here needs a second
node, and the rule from 008 on holds: each feature ships its console part with it.

| # | Feature | Drawn as | Notes |
| --- | --- | --- | --- |
| 020.5 | **App actions and Run a command** | `AppScreen` (Restart), the ○ stopped mark | Done (specs/020.5-app-actions). Split out of 021 on 2026-10-18 because it is small and needed now. Stop, Start and Restart per app: Nomad job stop without purge, and the task restart 016 uses (the handoff has Restart; Stop is the one addition). **Run a command in a running copy**: one non-interactive command in the live copy (Nomad alloc exec, no TTY), its stdout, stderr and exit code shown once on the page that answers the form, with a timeout (60 s) and an output cap (64 KB). The output may hold a secret (Umbral's `reset-credential` prints a new operator credential), so it never lands in a log, a record, a notice or the live stream; what is recorded is that a command ran, its first word and its exit code. API `POST /v1/apps/{id}/copies/{copy}/run`. The scoped policy gains `alloc-exec` (rerun the installer). The interactive terminal came next, in 020.6. Built: API 0.18.0 (`runCommand`, `stopApp`, `startApp`, `restartApp`, `listAppActions`), migration 0012 (`stopped_at`, `app_actions`), a stopped app refuses every deploy path (409 `app_stopped`) and skips its scheduled backups, Restart goes copy by copy without taking an app offline, and the gate step `app-actions` and console step `console-app-actions` cover it. |
| 020.6 | **Terminal into a copy** | none (the handoff draws "Open shell" for servers only) | Done (specs/020.6-terminal). An interactive shell in a running copy, drawn in the console with xterm.js (vendored) over a websocket (`openTerminal`, API 0.20.0) to Nomad's alloc exec with a TTY. Shell picker (automatic, bash, sh), resize, 15 minutes idle and 60 minutes at most, 5 at once. Only a session whose Origin is the console's own or a full API token opens one; a deploy token is 403. Nothing typed or printed is kept: the record has the shell, the exit code and how it ended. Run a command stays for what needs no JavaScript. Gate step `terminal` and console step `console-terminal`. |
| 021 | **Console IA: the handoff's shape** | `AppScreen` Configure, `Shell` sidebar, `SettingsScreen` nav, `DevHome` "Deploying now" | Put the build back on the handoff's information architecture. Configure becomes the short form the handoff draws (copies and size, shipping, the domains list, secret names) and Variables and secrets, Domains and Backups become their own app pages; Settings gets the grouped left nav (Connections, Security, People) with counts and warning marks per entry; the Apps home gets the "Deploying now" card for a rollout in progress; the deployment entry gains the handoff's stages (Queued, Roll out, Live; Build from 020). The app actions came first, in 020.5. Cheap things ride along: a kind word per row on the Apps table (`NowScreen` shows `compose`, `database`), an app filter on the Apps home (open question 2 of the 007 review), and the deployment entry naming which token or person deployed (`DeployList` says "by ana"). |
| 022 | **Schedules** | `SchedulesScreen` | Built (specs/022-schedules). A command on a timer in a fresh copy of an app: the newest healthy deployment's image, variables and secrets, no traffic, as **one one-off batch job per run** on Caravana's own clock (not a periodic job: a periodic job would carry a stale image and secrets after every deploy and can't record a skipped run). Words ("every day at 03:00") over a cron line, a stop-after limit, the run's memory, skip a run if the last one is still going (or overlap, 3 at most), Run now, Stop this run, Pause and Resume, the last 14 runs as marks with each run's page (exit code, the last 64 KiB of output with secret values masked), failed runs on the needs-you list and in notifications, three skips in a row a warning. Backups appear in the list as built-in schedules. Time, by the maintainer's ruling: everything is UTC, and the console draws the viewer's local time beside each clock time (no timezone setting). API 0.24.0. |
| 023 | **Domains** | `DomainsScreen`, `AddDomainPanel` | Built (specs/023-domains). One page for every address: status (live, getting certificate, DNS points elsewhere, no DNS record, certificate expiring, Traefik's own certificate, redirect, not served), the app and port it goes to, the certificate's renewal date, and per-domain options drawn as switches: Team only (basic auth, user `team`, a password Caravana makes and shows once), the www redirect and a path. Add a domain shows the record to create (an A record to this host; an edge CNAME is Phase 3) and checks DNS and the certificate before you save. Settings › Certificates holds the certificate table and the issuer settings. **What changed from the row's first text:** (1) a domain with options gets **its own router** `<app>-<service>-<hash of host>` with the options as middlewares on it, under constitution 1.0.1 (router names stay `<app>-<service>` for a domain with none), and nothing existing moved; (2) **Force HTTPS is global**, not a switch: the installer's `web` entrypoint already redirects, a real off switch needs a Traefik restart and a second router per domain, so the page shows it on for every domain and says so; (3) the **port stays per service**, chosen in Configure ('Domains go to' when a service has several), not per domain; (4) the **certificate state comes from a TLS handshake** Caravana makes to Traefik's entrypoint (`CARAVANA_EDGE_ADDRESS`) with the domain as the server name, not from the proxy's files, and DNS from the system resolver plus two public ones (`internal/edge`); (5) **Team only's hash is in a Nomad Variable** (`nomad/jobs/traefik`) that Traefik's file provider renders into a middleware, so no job, export, record or log holds the password or a hash (the installer's Traefik job changes: rerun it, Traefik restarts once); (6) the **issuer settings are read-only** (`CARAVANA_ACME`, `CARAVANA_ACME_EMAIL` come from the installer) and only the warn window (7, 14 or 30 days) is edited. Domain problems reach the needs-you list and notifications (`domain_dns_elsewhere`, `domain_cert_expiring`). API 0.25.0. Cluster certificates wait for Phase 3. |
| 024 | **Logs** | `LogsScreen` (Developer mode) | Built (specs/024-logs). One page for the output of every copy of every service of a project › environment, newest first: levels read from the line (error, warn, info, debug), a search box, time ranges, a histogram with the error share and deploy markers, repeated lines folded, a rail of services with copy counts, "Only this service", "Lines around this", Raw for a JSON line, deploys as rows in the stream, Live and Paused, and Download. An app's Logs tab is the same page filtered to the app. **What changed from the row's first text:** (1) the lines are **read live from Nomad's log files with a byte budget and a time limit** (1 MiB per stream, 16 MiB and 5 s per page, two reads at once) and **nothing is stored**: a ring buffer of lines was rejected because it would put app output, and any secret in it, at rest in SQLite and keep an always-on follower on every copy; so search, ranges and the histogram cover what was read, and the page says from when; (2) **levels and times come from one pure rule set** (`internal/logline`): the time is read at fixed places and checked against the copy's start and the file's last write (a line that fails it is marked estimated with `~`, never "now"), and an **unmatched line is info on either stream**, not a warning on stderr, since Go's `log` and many entrypoints write there with no level; (3) **"Lines around this" is addressed by a stable line id** (copy, stream, file, byte offset), not by a time, which can be missing or shared by many lines; (4) the **histogram is over what was read**, and slices before that are drawn hatched, never as zero; (5) **Download is oldest first**, with `# newest last` on its first line, while the page stays newest first; (6) ANSI sequences are **stripped, not rendered**, so a downloaded file or an API answer can't drive a terminal; (7) **retention stays Nomad's** (10 files of 10 MiB per stream by default; a stopped copy stays readable until Nomad collects it), and "send them somewhere longer" remains a later Settings connection. No migration, no new module and no policy change (`read-fs` since 016). API 0.26.0: `listLogs`, `getLogsAround`, `downloadLogs`, and `getLogs` gains `id`, `level`, `timeSource` and a stripped `text`. |
| 025 | **Monitoring and capacity** | `MonitoringScreen`, the Platform panel on `DevHome`, the Capacity panel of `NowScreen` for one host | Requests, errors and slowest 5 % per app from Traefik's metrics, memory per app, each compared with the same hour over the last 7 days (the shaded band) with deploy markers, and a table of apps sorted "unusual first". The host's own capacity: memory reserved against used, disk, "room for about 4 more apps like whoami", with "disk nearly full" on the needs-you list. History in a small SQLite ring buffer fed by Nomad's allocation and node stats and Traefik's metrics endpoint on loopback. Built (specs/025-monitoring). **What changed from the row's first text:** (1) the HTTP numbers are read **per Traefik service (`<app>-<service>@nomad`), not per router**: every per-domain router of 023 already names the service (lab, observed), so there is nothing to sum and no router label in a series; (2) the sampler stores **per-bucket counts per minute, and the slowest 5 % is computed on read** from merged buckets (Prometheus' interpolation over finer bounds, 5 ms to 10 s, since the defaults would read any fast app as 95 ms), so a window, a point, a service and the environment all merge counts instead of averaging percentiles; websocket and server-sent-event requests count as requests, never in latency; (3) **memory is Nomad's `Usage` minus `Cache`**, so the Running tab drops for apps that read files, and a copy Nomad didn't measure is "—", never 0; (4) **reserved is Nomad's own lifecycle rule** (per copy the larger of the prestart tasks' sum and the main and sidecar tasks' sum), which matched Nomad's `allocated` gauges exactly in the lab where a plain sum didn't; (5) **two watched filesystems** (the one holding Nomad's data, the one holding Docker's root from `CARAVANA_DOCKER_ROOT`; one row when it is the same disk), and `disk_nearly_full` opens at 85 % and resolves below 83 %; (6) **no host reservation** (backlog): the room counts what Nomad has reserved, ceilings left out; (7) history is **minute rows for 48 hours and 10-minute rows for 8 days** in a ring buffer (migration 0019) and the band builds from the upgrade (none for the first day); (8) the page is `/monitoring` with the Platform panel on the Apps home, and the Capacity panel of `NowScreen` stays Phase 3's. Installer: Traefik's two metrics arguments (a one-time restart), `node { policy = "read" }`, `CARAVANA_DOCKER_ROOT`. No new module. API 0.27.0: `getMetrics`, `getAppMetrics`, `getHost`, and `disk_nearly_full` on the attention items. |
| 027 | **The Operator view for one host** | `NowScreen`, `NodeScreen`, `UpdatesScreen`, the Developer and Operator toggle of `Shell` | Built (specs/027-operator-view). Moved here from Phase 3 on 2026-10-30 (the maintainer: "let's start the operator view"), after the owner learnt from outside the console that a kernel fix was installed and waiting for a reboot. The sidebar's toggle and three pages about the host Caravana runs on, built and reviewed one at a time: **Overview** (`/ops`: the shared headline, the server panel, every app across places, needs-you, a feed of what happened in Caravana's own words), the **server page** (`/ops/servers/<name>`: state, numbers, copies running here, the server's facts and recent events) and **Updates** (`/ops/updates`: a newer Caravana from GitHub's latest release with its notes, the OS's pending updates and reboot read from files on the host, package names from `pro security-status` only when asked, how to apply each by hand, past updates). It reads and never applies, names no vulnerability, and needs no new Nomad call or policy line. Updates takes over the "Caravana X.Y.Z is available" notice that this phase listed (step 1 of "Updates from the console"). Needs-you gained `os_reboot_required` and `os_security_updates`, and a `caravana.release` notification. API 0.29.0, migration 0020. **Stays in Phase 3:** everything that needs several servers (the server list, Move work off, cluster-wide Updates and applying them, Activity as its own page, Operator Logs, Proxy, Placement). |

Also in this phase, with no screen of their own: "Start from an example" on New app, fed by
`deploy/examples/` (the handoff has no templates screen; one to ask for), Telegram and email
channels in Notifications (`NotifySettings` draws Email), 2-step sign-in for the one admin
(`LoginScreen` draws the code step), a `sqlite` backup engine (done in 029: `VACUUM INTO`, so an
app that keeps SQLite in its volume, like Umbral and Fhodor, is backed up without being stopped;
"Backups for more than Postgres" below), and, done in 027, "Caravana X.Y.Z is available" with its release notes (step 1
of "Updates from the console" below, on the Operator view's Updates page; the sidebar has shown the running version since 019.5).
Also done outside the screens' numbering, in 041 (CodeAlta task `dfn8`): **published ports**, a service's fixed TCP or UDP
port on the address of the first server for apps that aren't HTTP (a TURN server, LiveKit, a game, MQTT), as Nomad's
static port on a host network `public` that the first server declares: one copy, stop then start, no firewall rule
(`docs/published-ports.md`, API 0.45.0).

Last in this phase: **the API becomes 1.0.** `api/openapi.yaml` changed in every feature so far
(0.15 to 0.17 in two days). Before Phase 2.75 generates the Aspire client from it, one review pass
settles names and shapes, the version becomes 1.0, and from then on constitution V's "breaking
changes need a new version path" holds in earnest.

**Gate:** on the maintainer's host, each of the five pages shows real data for the apps already
there, a schedule runs and fails visibly, and Configure for a two-service Compose app fits on
two screens.

## Phase 2.75: Aspire (done 2026-10-21)

Reordered 2026-10-19 with the maintainer: 026 starts now, before the rest of Phase 2.6, because
real apps (Frunchy, an F# Aspire AppHost) want to deploy from their AppHost instead of a
hand-written definition. 026.5 follows it. The rest of 2.6 resumes after them; the API 1.0
review stays at its end, and the publisher, which we maintain too, follows the API until then.

- 026: `PublishToCaravana`, `builder.PublishToCaravana(...)` for `aspire deploy`, in its own repo
  `Cosmic-Chimps/aspire-hosting-caravana` (package `CosmicChimps.Aspire.Hosting.Caravana`), a
  sibling of the Dokploy publisher (`Cosmic-Chimps/aspire-hosting-dokploy`). Smaller than that one:
  Aspire's own Compose output plus an overlay (domains, health, secrets, volumes, backups) goes to
  `POST /v1/apps/{id}/compose` as one Caravana app in a project and environment (019); then it
  waits for the deploy like caravana-action. On Caravana's side: fixtures of real Aspire Compose
  output in `internal/compose/testdata/aspire/`, and whatever they show missing. Aspire's
  references already arrive as `services__<name>__<endpoint>__0=http://<service>:<port>`, which
  resolve inside one app by service name, so rendering them from Nomad may not be needed.
  **Status (2026-10-19): Caravana side done** (branch `026-publish-to-caravana`: Compose accepts the
  default network and volume drivers and warns about networks once, `entrypoint` in the app model,
  Translate, the export and the console, API 0.21.0, the Aspire fixtures). **The publisher shipped
  as `CosmicChimps.Aspire.Hosting.Caravana` 0.1.0 on NuGet (2026-10-20).** Frunchy, the first real
  AppHost, deploys with it from CI.
- 026.5: **an MCP server for Caravana**, so agents (Claude Code and others) can read and act on an
  installation through the API: list apps, deployments and copies, read logs, the needs-you list,
  backups; deploy, promote, restart. Read-only tools first; a deploy token limits it to one app.
  It goes through the API only (constitution V), as `caravana mcp` over stdio (the binary run
  where the agent is, with an API URL and token), so nothing new runs on the host. Settles in its
  spec: whether it is that subcommand or an `/mcp` endpoint on the API, and the Go MCP module.
  **Status (2026-10-20): done** (specs/026.5-mcp-server). It is the stdio subcommand, with the
  official `modelcontextprotocol/go-sdk`. It offers 18 read tools by default and 8 action tools
  with `--allow-actions`. It never offers delete, restore, Run a command, the terminal or
  secret-bearing settings. A deploy token keeps it to one app by the API's own scope. Releases
  carry macOS binaries, and the setup is in `docs/mcp.md`. An `/mcp` endpoint for remote agents
  waits until someone asks.
- 027, the Bella Baxter secrets provider, moved to the Backlog on 2026-10-21 with the maintainer
  ("Secrets from Bella Baxter"). Bella Baxter itself won't run on Caravana, so the gate is a real
  Aspire app instead.
- The `PublishToCaravana` integration (separate C# repo) is generated from `api/openapi.yaml`.

**Gate:** a real Aspire AppHost deploys to Caravana from CI through `PublishToCaravana`, with
secrets, a database on a volume and a nightly backup. (It was "Bella Baxter deploys through
`PublishToCaravana`" until 2026-10-21, when the maintainer decided Bella Baxter won't run on
Caravana.)

**Passed 2026-10-21** with Frunchy, an F# Aspire AppHost, on the maintainer's host (0.10.0). Its app
`frunchy--production--frunchy` was read through `caravana mcp`:
- two services: `frunchy` (HTTP check on `/healthz`, domain `frunchy.lacalabaza.xyz`) and `pg`
  (Postgres 18.3 on the volume `frunchy-pg`, TCP check);
- deployed by `aspire deploy` from GitHub Actions: deployment v6, commit `fb19216`, healthy, with
  the expected `depends_on` warning;
- five secrets, carried as Caravana secrets and none in the Compose file;
- the nightly Postgres backup succeeded on 2026-10-21 at 03:00.
The first run (tag v0.1.0) ended `superseded`, because the owner fixed a wrong secret from the
console during the rollout. The publisher should name what superseded it (a CodeAlta task).

## Phase 3: Cluster

Add a node over SSH, WireGuard mesh, Nomad TLS (Bella PKI or self-generated), placement and
drain in the UI, cluster-wide routing. The handoff's Operator view is this phase, screen by
screen. Features are numbered when they are specified, in about this order:

| Feature | Drawn as | Notes |
| --- | --- | --- |
| Add a server | `AddServerScreen`, the list of `ServersScreen` | Built (specs/031-add-a-server, 2026-11-10). A join command with a one-time token made in the console, the checks as they pass (connected, Docker and disk, reaches the others on the private network, ready to take work), the server named and put in a pool. The installer from 012 has two roles, `--first` and `--join`. **What changed from the row's first text:** (1) **servers form a full WireGuard mesh** whose addresses all derive from one index per server (mesh `10.98.0.N`, app ports `10.99.0.N` on `caravana0`, a container subnet per server), so Traefik reaches a copy on any server and service names resolve across servers, and nothing on the first server moved; (2) **Caravana is the CA** for Nomad's RPC and raft TLS (the key in a Nomad Variable, each server sends a CSR and keeps its key) and serf is encrypted, from the first install; an existing host is converted by its next installer run, with two Nomad restarts, once; (3) **a root agent on every server** (the `caravana` binary on a 30 s timer) keeps peers, role and certificate in line with the console and applies checked values only, so the console still never gets root; it polls the console's public address, the managed tier's shape; (4) **Nomad servers: one until three servers are ready, then three**, promoted in place one at a time, with a lost leader noticed in one minute instead of Nomad's five; (5) **one ingress**: Traefik stays on the first server (Let's Encrypt's HTTP-01 with a certificate store per server fails), so losing the first server keeps the scheduler and the other servers' copies but takes the console and public traffic down until it is back; (6) **SSH access as a way to add a server is not built**; (7) **Remove is for a server that is down**; moving work off a live one is the next row; (8) pools are accepted and apps run in `default`; (9) copies of a service spread across servers, and all volumes of a service are created on one. API 0.34.0, migration 0024. The gate's first form is `deploy/dev/cluster-test.sh` (three Lima VMs), which passed on 2026-11-10: a host installed before the feature is converted, two servers join from the console's tokens, a three-copy app has a copy on each, and it answers after server 3 is stopped (11 failed calls) and again after server 1 is stopped and started. What the test found on the way is in the feature's research (L14 to L18): Nomad's defaults notice a lost leader after five minutes and call a healthy server down when its heartbeat was on its way to the lost one, a server must leave raft before it stops, and systemd rewrites a container interface's MAC so a Nomad restart replaces the copy. The gate on real servers at a provider is the maintainer's. |
| Build on a build server | `NewAppScreen` (Git repository source), `DeployScreen` (Build stage and log), Settings › Git providers | **Built in 050 (specs/050-build-from-git, 2026-11-23), on the host rather than a build pool:** a service has `build: {repository, branch, path, dockerfile, access, hostKey}` and its `image` is the repository builds push to; a deploy runs a Nomad batch job (`alpine/git` clones, rootless BuildKit builds and pushes `<image>:git-<commit>` with the credentials of the registry entry from 017/032), then deploys the pushed digest like any image. Public repositories, a deploy key Caravana makes (kept in a Nomad Variable) or a token; github.com and gitlab.com host keys built in, any other SSH host gives its own. The app's webhook is the push webhook (GitHub, GitLab, Gitea and Forgejo bodies; other branches, deletions and pings build nothing). Limits in Settings › Builds (memory, CPU, timeout, builds at once, cache per app on a host volume), builds never on the proxy's server once there is another, a newer deploy cancels the build in progress. Console: New app › Build from Git, Next steps, Configure's Build panel and Git access, the Build stage and log page. API 0.56.0. See `docs/building-from-git.md`. **Left:** Compose `build:`, more than one built service per app, polling a repository, build arguments and secrets, multi-architecture images, a registry run by Caravana, Git providers as installation-wide accounts (Settings › Git providers), and a `build` pool of servers (builds go to any server but the proxy's). First test case: Phanpy. |
| Servers and the server page | `ServersScreen`, `NodeScreen` | The server page is built (027) and works for every server, and the list with CPU, memory and disk meters (used and reserved) and copies per server is built (031). **Move work off and Accept work again are built (specs/042-placement-and-drain, 2026-11-17):** the server stops taking new work and Caravana moves each movable copy with Nomad's allocation stop, one at a time, waiting for the replacement to pass its checks; a service with a volume or a published port, Traefik and batch runs stay and are listed with their reason, and the page follows the move. Nomad's own `node drain` is deliberately not used: it would stop Traefik on the first server and a service whose volume is there (research R4). Still to build: the agent versions, and what happened on this server. |
| Overview, the Operator home | `NowScreen` | The one-host Overview and the Developer and Operator toggle are built (027). The cluster version: the cluster headline, a panel per node with its copies, the apps table with a node column, needs-you, the live activity feed from Nomad's event stream, capacity for the cluster. The Developer and Operator toggle in the sidebar arrives here. |
| Activity | `ActivityScreen` | 027's Overview has a feed of recent events; this is the page. One row per operation (deploys, restarts and moves, servers, schedules, failures) with its steps, trigger and outcome, by day. |
| Placement | `PlacementScreen`, `SchedulerScreen` | **Labels and placement rules per service are built (specs/042-placement-and-drain, 2026-11-17):** a server's labels (its page, `PUT /v1/servers/{name}/labels`, written to its node as dynamic metadata), and `placement.require`, `prefer` and `avoid` on a service (API, Compose overlay, Configure's Placement panel), which become Nomad constraints and affinities; a rule no server satisfies is refused naming the field before anything is registered, and a service with rules whose copies wait is on the needs-you list (`copies_unplaced`). Still to build: why a copy can't be placed with the free memory per server and the ways to fix it, the scheduler's settings in plain words (spread or pack, priorities per environment, crash and server-loss rules), "never two on one server". |
| Autoscaling | Configure's Scaling panel, `MonitoringScreen` | **Built (specs/043-autoscaling, 2026-11-18):** `scale: {min, max, target, cooldownSeconds}` per service (API, Compose overlay, Configure), with one target (`cpu`, `requestsPerCopy` or `p95`). Caravana decides after each minute's sample with a pure rule (one step at a time, the cooldown, never past `min`/`max`) and calls Nomad's scale API; each step is an app action `scale` with its reason, a deploy keeps the current count, and a service stuck at its maximum is on the needs-you list (`scale_at_max`). No autoscaler service. Still to build: scaling on memory or several values, scheduled scaling, scale to zero. |
| Reclaim space | The server page's Space section | **Built (specs/045-reclaim-space, 2026-11-20):** each server's agent reports its Docker images, Docker's leftover volumes, the build cache and the size of its Nomad volume directories; the Space section shows what could go, a daily clean-up (04:00 UTC, on by default) and Clean up now remove the images no container uses except the digests of each app's last N healthy deployments (3 by default), every deployment under way, stored definitions and Caravana's helper images, and an orphan volume (one no stored app declares) is deleted only after its name is typed, with Back up first archiving it to the backup destination. Still to build: other disk users (logs, Nomad's own data, old backups on the host), a console editor for the hour, pruning the registry cache. |
| Proxy and routing | `ProxyScreen` | A proxy per server with req/s, p95 and errors, take one out of rotation, routes with healthy copies per domain, and the defaults for every route (HTTP to HTTPS, timeout, upload size, requests per visitor, health check, slow start). |
| Certificates | `CertsScreen` | The cluster parts: the cluster CA and the server and client certificates Caravana renews (Nomad TLS), and wildcard certificates through a DNS provider (`SettingsScreen` › DNS providers; the provider and the records it makes for domains are built in 048, the wildcard certificates are not), which previews need later. |
| Updates | `UpdatesScreen` | 027 built the one-host page (the notice, the OS's pending updates and reboot, how to apply them by hand); 030 applies caravana's own update on that host. The backlog's "Updates from the console", cluster-wide: available updates (Caravana, Nomad, OS security fixes), the plan server by server with what stops, an update window, past runs. |
| Operator logs | `LogsScreen` (Operator mode) | 024 plus the scheduler, Docker and Caravana sources per server. |
| Capacity | `CapacityScreen` | 025 across servers: memory by server and project, "sizes worth changing" from 30-day peaks, what still fits per size, the reserved-memory trend and the date it runs out. |
| A shell into a server | `NodeScreen` has "Open shell" for a server only | The terminal into a copy shipped in 2.6 (020.6); this is the same page for the server itself (SSH from Caravana to the node, over the cluster's keys). Exposing a TCP port (a ufw rule beside Traefik) belongs here too. |

**Gate:** 3 nodes that survive the loss of 1. Node pools that add servers at a provider by
themselves (`PoolsScreen`) wait for Phase 4. Previews no longer wait for it: CI builds the image, so a
preview needs no build server (feature 049).

## Phase 3.5: GPU + binaries

**On demand:** not part of the MVP, and built when users ask for it. Phase 3 comes first: it
proves the core promise (one VM to twenty). Consul Connect versus native discovery over
WireGuard is decided at the start of Phase 3; Nomad namespaces per project or environment wait
for teams (Phase 4, see 019), so app IDs stay unique across the installation.

- GPU nodes: node bootstrap installs the NVIDIA driver, the container toolkit and Nomad's NVIDIA
  device plugin (not part of the Nomad download), then checks that the GPU fingerprint shows up.
- App model: a GPU request per service (count, vendor, minimum memory) becomes a Nomad `device`
  block. No GPU node that fits means a clear error, not a job stuck pending.
- Binary sources: a release artifact URL plus checksum becomes a Nomad `artifact` + `exec` task.
  Drawn as `NewAppScreen`'s Binary source (download URL, checksum, command, arguments) with the
  Sandboxed and Java isolation choices. The handoff's third choice, "Full host access", is not
  built: `raw_exec` is never enabled (`docs/vision.md`).
- Templates: Ollama, vLLM and ComfyUI with a GPU request and a model cache on a host volume.

Needs a real GPU box to test (a rented GPU VM by the hour is enough). Nothing in Phases 1–3
changes for this. The pure translator only gains new fields.

**Gate:** an Ollama template serves a model on a GPU node, and a plain binary app deploys and
rolls back.

## Phase 4: Platform

More build sources (buildpacks, monorepos), more app templates (the first catalog is feature 035, in 2.6), teams and roles, managed Cloud tier
(needs legal review of Nomad's BSL first). Git sources with a Dockerfile moved to Phase 2.5 (020).
Drawn as:

- `MembersScreen`: built by feature 053 (people and roles): organization roles (owner, admin,
  member), a role per project with an override per environment (view, deploy, maintain), guests whose
  access ends, invites and API tokens that act as their person. Still to come: Nomad namespaces per
  project (019's finding), single sign-on and the audit log (below).
- `SsoSettings`, `AuditSettings`, `SshSettings`: single sign-on with join-automatically and
  require-SSO, the 90-day audit log with diffs, SSH keys placed on every server.
- The org switcher and `NewOrgScreen`: an organization on the shared servers with a memory
  limit, or on a pool of its own.
- `PreviewsScreen`: the handoff's page. The mechanics are built (feature 049, CI-built images): a
  preview per pull request, a limit per project, expiry and a project password. Still to draw: the
  page itself, which apps get their own copy and which share, starting data (empty, seed, a copy
  of staging) and sleep when idle.
- `PoolsScreen`: pools by server type and region, minimum and maximum, servers added by
  themselves at the provider, labels for placement rules.
- `BackupsScreen` extras: restore to any second, weekly restore tests, "not backed up" gaps with
  "safe to lose", download.
- `VariablesScreen`'s grid: one row per name and one column per environment, shared variables,
  "not shipped yet" changes, edit as `.env`.

### The handoff, screen by screen

Where each of the handoff's 26 screens lands. "Built" means the console has it in the handoff's
sense, even where the layout differs (007 and 014 record the differences).

| Screen | Built | Lands in |
| --- | --- | --- |
| `LoginScreen` | password sign-in | 2-step code in 2.6; SSO and reset link in Phase 4 |
| `DevHome` | Apps home: headline, needs-you, activity | "Deploying now" card in 021; the Platform panel in 025 |
| `DevHome` › `ProjectScreen` | project page, copy, promote (019); the environment tabs, the apps table and the rail with "Deploys in staging" (027.5, `specs/027.5-project-page`) | shared variables in Phase 4 |
| `AppScreen` | Running, Deployments, Configure, Logs, Backups | Restart and Stop in 020.5; Configure's short form in 021 |
| `DeployScreen` | a progress line in the deployment entry | 021 (stages); the Build stage and log in 050 |
| `NewAppScreen` | image and Compose sources | "From a GitHub repo" (CI builds) in 020, examples in 2.6, binary in 3.5, git built on the host in 050 |
| `VariablesScreen` | per service, inside Configure | its own app page in 021; an external source (Bella Baxter) in the Backlog; the cross-environment grid in Phase 4 |
| `LogsScreen` | per app: copy, stream, pause, wrap | 024; Operator mode in Phase 3 |
| `DomainsScreen` | domains inside Configure | 023 |
| `SchedulesScreen` | backups only | 022 |
| `BackupsScreen` | per app: volumes, back up now, restore | its own app page in 021; the extras in Phase 4 |
| `MonitoringScreen` | CPU and memory per copy, live only | 025 |
| `PreviewsScreen` | the project settings page's Previews section and a Close preview on each preview environment (049) | the handoff's page in Phase 4 |
| `PlacementScreen` | — | Phase 3 |
| `SettingsScreen` | one page: password, tokens, destination, registries, notifications | the nav in 021; git providers with the build server in Phase 3; SSH keys, SSO, audit in Phase 3 and 4; DNS providers (Cloudflare) built in 048 |
| `MembersScreen` | Settings › People: the list, Invite, a person's page and Remove, and the page an invite link opens (053) | namespaces per project, SSO and the audit log in Phase 4 |
| `NewOrgScreen`, org switcher | — | Phase 4 |
| `NowScreen` | Overview for one host (027) | the cluster version in Phase 3 (its Capacity panel for one host in 025) |
| `ServerScreens` (list, server, add) | `NodeScreen`, the server page (027); the list and Add a server (031) | "Move work off" and "Open shell" in Phase 3 |
| `CapacityScreen` | — | Phase 3 (one host in 025) |
| `ActivityScreen` | — | Phase 3 |
| `SchedulerScreen` | — | Phase 3 |
| `PoolsScreen` | — | Phase 4 |
| `ProxyScreen` | — | Phase 3 |
| `CertsScreen` | Let's Encrypt through Traefik | issuer settings in 023; cluster certificates in Phase 3 |
| `UpdatesScreen` | the notice and how to apply by hand, for one host (027) | applying updates, cluster-wide, in Phase 3 |

Not drawn by the handoff and to ask for: templates ("Start from an example"), Stop as an action,
a shell or "run a command" into a copy, exposing a TCP port (done in 041), a light theme (done in 2.6, 028: the
system's choice, or Settings › This browser › Appearance).

## Backlog (found while running real apps, not scheduled yet)

Each item names the phase it belongs to. Its feature spec settles the details.

### Secrets from Bella Baxter (was 027; on demand)

Moved here from Phase 2.75 on 2026-10-21 with the maintainer. Caravana would read a service's
secret values from Bella Baxter instead of keeping them in Nomad Variables:
- workload identity auth, and the secret-change webhook to redeploy when a value changes;
- drawn as `VariablesScreen`'s "Where secrets come from" panel, with one external source and not
  the handoff's provider gallery.
The constitution (VII) already allows it as optional. Caravana must work fully without it, a cold
start must never wait on it, and running apps keep their last rendered env when it is down. Only
Caravana reading secrets from it is planned; Bella Baxter itself won't run on Caravana.

### Memory per service (done: feature 013, release v0.1.1)

Done 2026-10-11 (specs/013-memory-per-service). Each service reserves memory (`memoryMB`, 256 MB
by default) and may burst to a ceiling while the node has memory spare (`memoryMaxMB`, by default
the larger of the reservation and 1024 MB). Compose's `mem_reservation` is the reservation and
`mem_limit` the ceiling. The installer and the lab turn on Nomad's memory oversubscription.
The real host upgraded from `v0.1.0` to `v0.1.1` on 2026-10-12 with the published command, Hollo
answering throughout: the first upgrade on a server with real data.

### Private registry credentials (done: feature 017)

Added 2026-10-11, done 2026-10-16 (specs/017-private-registries). Caravana resolved digests and
Nomad pulled images anonymously, so only public images deployed. Most real apps, Bella Baxter
(Phase 2.5's gate) and anything published by `PublishToCaravana` need private ones. Built:

- credentials per registry, write-only like secrets, kept in Nomad Variables
- the digest lookup using them (`internal/registry`)
- the job's docker `auth` taken from a template, never written into the job
- the console (Settings › Registries) and the API (`/v1/registries`)

### Node-level registry credentials (Phase 3)

Added 2026-10-16, from feature 017's research. Nomad's docker driver has no per-job way to give a
pull credential except the task's `auth` block, so 017 hands each private service its credentials
through a template with `env = true`. That puts `CARAVANA_REGISTRY_USERNAME` and
`CARAVANA_REGISTRY_PASSWORD` in the app's own container environment: the owner's own app can read
them (one owner per installation until Phase 4), which is why the console asks for a read-only
token. A client-level Docker auth file or credential helper on each node would keep the secret out
of containers, but Caravana can't own a file the Nomad client reads: it runs as a sandboxed
service, and in Phase 3 on another node than the copies. Once Phase 3 puts a Caravana agent on
each node, the agent can serve a node-level credential helper that reads the credentials from
Nomad Variables, and the per-task copies and the `auth` block go away.

### Amazon ECR (Phase 2.5 or later, on demand)

Added 2026-10-16. ECR's registry password is a token from `ecr:GetAuthorizationToken` that
expires after 12 hours, so 017's "user name and secret" breaks half a day after it is pasted.
Other PaaS tools hit exactly this: logging in at deploy time only still fails on a restart or
reschedule after 12 hours, and lowercasing the user name breaks `AWS`.

The plan, built on 017 with no breaking change:

- **A second credential kind.** A host matching `<account>.dkr.ecr.<region>.amazonaws.com` (the
  region comes from the host) takes an AWS access key ID and secret instead of a user name and
  password, for an IAM user with `AmazonEC2ContainerRegistryReadOnly`. Kept write-only in
  `caravana/registries/<key>` as today; an additive migration adds `kind` (`static` | `ecr`) to
  `registries`.
- **Caravana mints the token.** One SigV4-signed call to `ecr:GetAuthorizationToken` returns the
  token and its expiry. Prefer a small standard-library signer tested against AWS's published
  vectors over the AWS SDK (constitution I); take the SDK only if the signer proves fragile.
- **Caravana refreshes it.** A background refresher, like 016's scheduler, renews each ECR token
  at about half its life (6 h), with backoff, and once at startup. Each new token goes through
  017's `SyncRegistryCopies`, so every private app's copy gets it without a restart.
- **Digest lookups** use user `AWS` (case kept) and the token as Basic auth, which 017's client
  already speaks.
- **Fail loudly.** A refresh that keeps failing near expiry goes on the needs-you list with AWS's
  error. "Test" checks the AWS keys by minting a token.
- **What stays safe.** Images already on the node are reused without a pull, so a lapse only
  affects copies that must pull.

Not needed: public ECR (`public.ecr.aws`) works anonymously today; Azure ACR (service principal)
and Google Artifact Registry (`_json_key`) use long-lived credentials that 017 already handles.

The alternative, for AWS-only hosts: AWS's `docker-credential-ecr-login` with an EC2 instance
role, as Nomad's docker credential helper. No keys are stored, but it needs the node-level work
above (Phase 3) and still leaves Caravana's own digest lookup needing credentials.

Check before building:
- in the lab, that a task restarted after its variable changed pulls with the new value;
- against a real ECR repository (needs an AWS account), the challenge and the manifest answer.

### Backups for more than Postgres (sqlite: done in 029; the rest later)

Added 2026-10-11. Feature 010 backs up PostgreSQL only. Real apps also keep data in SQLite files
(Fhodor) and in plain volumes (Hollo's uploaded media). Next engines:

- `sqlite`: done in feature 029 (a `VACUUM INTO` copy made beside the running service, checked,
  gzipped and uploaded; a restore stops the service only to put the file in place). One file per
  service; several files are for later
- `volume`: done in feature 016 (a tarball of each volume, taken while the service is stopped)
- MySQL/MariaDB and Redis, as 010 already planned

All use the same destination, retention, back up now and restore.

### Network isolation between apps (Phase 3)

Added 2026-10-15, found while documenting Umbral's trusted proxies. Every app's copies share
Nomad's one bridge on a host, and ufw allows routed traffic. So any container can reach any other
app directly: by its copy's address, or by its host port on `caravana0`, which arrives masqueraded
as the bridge gateway (172.26.64.1, lab-checked). An app that trusts `X-Forwarded-*` should trust
only `10.99.0.1`, the address Traefik's requests come from, never the gateway. Isolation (a network
per app, or firewall rules between copies) belongs with Phase 3's networking work. Until then the
docs say: apps on one host trust each other. Asked for on 2026-10-24 by Frunchy's Megáfono sidecar,
whose internal port (publish, approve, block) has only a bearer token as its lock here: a port that
only the same app's services can reach, or a per-app network option; either shape would do.
Until then Frunchy and Megáfono trust `172.26.64.0/20` with the risk accepted (a sibling can pick
the client address they see); when isolation lands, tell Frunchy's session so it narrows that.

### Routing by path and header (Phase 3 or later)

Added 2026-10-11. Traefik routes one domain to one service today. Fediproxy, the maintainer's
ActivityPub sidecar, needs one domain split by path (`/.well-known/webfinger`, `/inbox`, `/ap/*`)
and by `Accept` header, between the app and Fediproxy. Until then, an app ships its own gateway
(YARP, Caddy) as the one service with the domain, and that gateway trusts Traefik's
`X-Forwarded-*` headers. Path prefixes and headers would join the overlay's `domains`, still as
Traefik tags. More than one router per service needs a constitution amendment, because VI names
the router `<app>-<service>`.

### Sign-in in front of apps, through Umbral (with 023 Domains, or on demand)

Added 2026-10-19 with the maintainer. Apps with their own logins (Uptime Kuma, Seq, the Aspire
dashboard) could share one social login through Umbral: oauth2-proxy (PKCE, which Umbral requires)
as a Traefik forward-auth middleware. Caravana can't attach a middleware today: it writes router
tags only from `domains`. The smallest piece: a per-domain `signIn` option (Configure and the
definition) that adds the middleware to that router, plus `deploy/examples/oauth2-proxy/` (Umbral
as the issuer, one cookie for the parent domain, its own redirect domain, allowed emails, the
middleware defined in its tags, reached through its own HTTPS domain since app ports move). It is
the better form of 023's "Team only" switch. To settle in its spec:
- machine endpoints must stay open (Uptime Kuma's `/api/push/*`, status pages and badges,
  Caravana webhooks, ntfy's phone app): per-domain exemptions (`skip_auth_routes`) or no sign-in;
- apps still ask for their own password unless their auth is turned off, and then they are open
  to any other container on the host until Phase 3 isolates apps;
- never the console's own domain: Caravana's sign-in must not depend on an app.
Related, and small enough to do first: refuse an app domain equal to the console's (an app took
it on 2026-10-19 and the console answered 502s during its rollout), and give the console's
Traefik route the highest priority.

### Hitless restart (Phase 2.6 or later, on demand)

Added 2026-10-18, from 020.5's lab run. Restart restarts each copy in place, one at a time; the
copy stays registered with Traefik while its process restarts, so a request that reaches it in
that second fails (2 of 103 in the lab), though the app never goes dark. A hitless restart would
replace copies the way a deploy does: register the same version with a restart marker in the job's
meta, so Nomad starts new copies as canaries hidden from Traefik until healthy, promotes them and
stops the old ones. That is a new job version per restart, and an app with a volume (one copy,
stop-then-start) can't be hitless either way.

### Updates from the console (the notice: done in 027; updating one host: done in 030)

Added 2026-10-11. Today Caravana is updated by running the install command again on the
server (feature 012: newer versions upgrade with rollback, apps keep running). Nothing tells the
owner a new version exists. Two steps:

1. **A notice:** the console shows "Caravana X.Y.Z is available" with the release notes and the
   command to run. It only reads the releases list.
2. **Updating from the console:** "Update" only records a request. A root systemd timer from the
   installer picks it up and runs that release's installer, checksum-verified, with the same
   rollback. Opt-in automatic updates (patch releases at a set hour) use the same timer. The
   console never gets root: Caravana's service user can't touch `/opt/caravana` or systemd, so a
   compromised console can't take over the host.

Step 2 is built for one host in 030 (`specs/030-update-from-console`, 2026-11-06), moved out of
Phase 3 at the maintainer's request (2026-11-04): on one server it needs no Phase 3 piece. The request
holds an ID and a version; `caravana-update.timer` runs `/usr/local/libexec/caravana-update` as root
every minute, which validates the version, downloads the release's `SHA256SUMS`, `install.sh` and
tarball, checks them and runs the installer; its status file says how it went, the Updates page follows
the run across Caravana's restart, and a rolled-back or failed run is a needs-you item and a message.
Automatic updates (patch releases at a set UTC hour) are off by default.

Phase 3 adds nodes over SSH with the same install, so updating Nomad and Caravana on every node, one
at a time with the update window, stays with it.

### Bring your own Nomad (Phase 4)

Added 2026-10-11. Caravana can run as the PaaS alone, on a machine without Nomad. People create
an account in Caravana and connect the Nomad clusters they already run. They get Caravana's
console over those clusters: deploys, rollbacks, secrets, backups, logs and their status. Today one installation is one admin and one Nomad (`NOMAD_ADDR`)
on the same host. This is also the shape of Phase 4's managed Cloud tier. Questions its spec
has to settle:

- **Accounts:** sign-up and more than one user, which is Phase 4's teams and roles.
- **Clusters per account:** an address, a token and a CA per cluster, stored safely.
  Constitution VII keeps the control plane's own secrets in Nomad Variables, but here there is no
  local Nomad, so this needs an amendment.
- **Reaching the cluster:** Caravana calls a public Nomad API over TLS, or a small agent in the
  cluster connects out to Caravana. The agent works behind firewalls and NAT.
- **Jobs Caravana didn't create:** today they are refused (`job_conflict`). For observability,
  Caravana shows them read-only, and can later adopt them as apps.
- **What a cluster must have:** Caravana assumes Traefik's Nomad provider (routing tags), dynamic
  host volumes and Docker. It checks the cluster when connecting and says what's missing.
- **The scoped policy:** connecting includes making Caravana's own limited token from
  `caravana-policy.hcl`, never keeping a management token.

### What other PaaS tools have that we don't (ranked 2026-10-17)

Added 2026-10-17, from comparing the live console, the design handoff in `design/console/` and
`internal/app` against the self-hosted PaaS tools people come from. Not gaps: digest-pinned
deploys with auto-revert, rollback by recorded definition, promotion by digest, the needs-you
list with signed notifications, volume backups inside the app's copy, export as a Nomad job,
`If-Match` on edits and the kept Compose file. Those stay the pitch.

Ranked by day-to-day value for the single-host owner against cost and fit with the Nomad model.
"Drawn" names the handoff screen that already covers it. Scheduled on 2026-10-18: the Phase column
names the feature (Phase 2.6 is the handoff's Developer view, screen by screen).

| # | Gap | Elsewhere | How it fits Caravana | Drawn | Phase |
| --- | --- | --- | --- | --- | --- |
| 1 | Build from source | Git providers, autodeploy on push, build server, concurrent-build limit | Feature 020. Ship "autodeploy on push" with it, as the git twin of the image webhook | `NewAppScreen` | 2.5 (020: CI builds, caravana-action deploys), 3 (050: built on the host) |
| 2 | Stop, start, restart | Deploy, Reload, Rebuild, Stop per service; bulk actions per environment | Nomad `job stop` without purge, and the task restart 016 already uses. The design has the ○ stopped mark; `docs/design-feedback-007.md` 3.4 notes "no Restart yet" | `AppScreen` (partly) | Done in 2.6 (020.5) |
| 3 | Scheduled tasks | A cron plus a command run in the service's container, with a run history | Nomad periodic batch jobs, which backups already are. The design feedback's "workload kinds: web, worker, scheduled" (7.1) and a Runs tab | `SchedulesScreen` | 2.6 (022) |
| 4 | Domain extras | Path, strip path, redirects, basic auth, custom middlewares, "Validate DNS", DNS providers that create records (built in 048, Cloudflare first) | Basic auth and a www or apex redirect are Traefik tags. A DNS check (the A record points at this host) and the certificate state are reads. Path and header routing stays in "Routing by path and header" above | `DomainsScreen` | 2.6 (023) |
| 5 | Monitoring with history | CPU, memory, disk, block and network I/O per app and per server, with a time range | Caravana reads CPU and memory only while the Running tab is open. A small ring buffer in SQLite from Nomad's node and allocation stats, host disk and memory on the Apps page ("room for about 4 more apps"), and "disk nearly full" on the needs-you list | `MonitoringScreen`, `CapacityScreen` | 2.6 (025) |
| 6 | Templates | About a hundred one-click apps, each a Compose file with a form | Compose plus an overlay already is a template. Start with "Start from an example" on New app, fed by `deploy/examples/` | none | 2.6 (New app, no screen). **Built: feature 035** (`specs/035-app-templates`, 2026-11-12): New app › From a template, a catalog in its own repository (`Cosmic-Chimps/caravana-templates`) embedded in each release and refreshed once a day, six templates (Uptime Kuma, Hollo, PostgreSQL with Adminer, Adminer, Umbral, Codemagic Patch), API 0.36.0, MCP read tools. |
| 7 | More notification kinds | Email, Telegram, Teams, Gotify, Resend, Lark | Telegram is one HTTPS call with a bot token; email needs SMTP settings. Both are 018 channels | `SettingsScreen` | 2.6 (Notifications). **Built:** email and Telegram (task c6v8), Teams, Mattermost, Gotify and Pushover (task pntg, 2026-11-28). Left: Resend, Lark. |
| 8 | A shell into a copy | "Open Terminal" per container | Nomad alloc exec over a websocket. A terminal needs scripted UI; the no-JavaScript first step is "Run a command" with captured output | none | Run a command: done in 2.6 (020.5). The terminal into a copy: done in 2.6 (020.6). A shell into a server: 3 |
| 9 | Databases as a kind | Postgres, MySQL, MariaDB, Mongo, Redis with generated credentials, an internal connection URL, an optional external port | A database stays a service. Missing: dump engines for MySQL, MariaDB, Mongo and Redis ("Backups for more than Postgres" above; sqlite is done in 029), the internal address on the app page, and exposing a TCP port (done in 041 on the first server, as Nomad's static port: no ufw rule, since the mapping bypasses the firewall's input rules) | partly | 3 (a proxy on every server) |
| 10 | Preview deployments | A pull request gets its own deploy on a wildcard domain | An environment per pull request on top of 019 and 020. **Built: feature 049** (`specs/049-previews`, 2026-11-22): an environment `pr-<number>` that a deploy token opens and closes, caravana-action's `preview: true`, a limit of open previews and an expiry per project, one project preview password (Team only on every preview address), API 0.54.0. The one wildcard DNS record is set by hand (`docs/previews.md`); DNS records through a provider are feature 048. Still to build: the handoff's `PreviewsScreen`, sleeping previews, starting data | `PreviewsScreen` | 4 (the page); the mechanics shipped with 049 |
| 11 | Account security | 2FA, passkeys, a Sessions page, invitations (built in 053), custom roles and an audit log (enterprise) | Teams are Phase 4. 2FA or a passkey for the one admin, a sessions list with "sign out everywhere" and an audit trail keyed by token name are cheap now | `LoginScreen`, `MembersScreen` | 2.6 (2-step for the admin), 4 (teams) |
| 12 | Shared variables | Project-level env referenced as `${{project.VAR}}` | Variables shared by an environment would help the staging and production split from 019 | `VariablesScreen` | 4 (`VariablesScreen` grid) |
| 13 | Requests log | Traefik's access log, filterable, with a cleanup schedule | Traefik's JSON access log, shown as per-app request counts and status mix. Watch disk use | none | 2.6 (025 reads Traefik's metrics); the log itself: done: feature 047 |
| 14 | Updates and host upkeep | "Check for updates", a cleanup button, Let's Encrypt email in settings | "Updates from the console" above. Nomad's docker driver removes unused images by default, so a daily image cleanup is covered; 020's build cache will need its own pruning | `UpdatesScreen` | 2.6 (027, the notice; 030, updating one host), 3 (updating every node) |
| 15 | List ergonomics | Filter, type and status selects, tags, bulk select | The Apps page has no filter. The design feedback (5.2) already asks at what size one appears | none | 2.6 (021) |

Not to copy: the Traefik file editor, the Docker containers, images, networks and events pages
and per-app Traefik config (the Caravana twin is the Operator view and a read-only view of jobs
Caravana didn't create); Swarm-isms (Reload, Rebuild, a replicas box applied by a redeploy,
"Clear deployments", since the history is a ledger and edits are deploys); the AI assistant and
Import.

## Open decisions (settle them in the feature spec that needs them)

1. **Digest resolution**: settled in feature 003: our own small registry v2 client in
   `internal/registry`. go-containerregistry pulls in docker/cli, the moby client, oauth2 and
   cobra for one `HEAD` request (specs/003-deploy-flow/research.md R1).
2. **Tool pinning**: `staticcheck` through Go's `tool` directive in `go.mod`. Needed for 0.1.
3. **UI live updates**: settled in feature 007: server-sent events, with the htmx SSE extension
   vendored (no CDN, no Node). One stream per open page carries small notices ("deployments
   changed"); the page refetches that region, so the pages stay plain HTML and work without
   JavaScript (specs/007-htmx-ui-v1/research.md R1).

Decided 2026-09-30: Lima lab; Nomad under systemd with ACLs in the lab; AGPL-3.0; CI from 0.1;
the constitution owns the rules and CLAUDE.md links to it.
