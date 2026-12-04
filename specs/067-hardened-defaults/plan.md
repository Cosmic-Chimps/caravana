# 067 Hardened container defaults: eight capabilities, no new privileges, a process limit

CodeAlta task `8g6t`, GitHub #49 (QA, 2026-11-26, part of the multi-tenant set #43–#50). Spec: [spec.md](spec.md).

Every container Caravana generates runs today with Docker's default capabilities minus `net_raw` (Nomad's `allow_caps`
default), may gain privileges through setuid binaries, has no process limit of Caravana's and a writable root. Nothing says so.
This feature makes the default a documented minimum, lets a service ask for an exception in its definition, shows every
exception, and rolls out per app so no running app breaks on an upgrade.

## Lab research (2026-12-03, Nomad 2.0.7, the lab VM, default docker plugin config)

| Job config | Result |
| --- | --- |
| nothing | CapEff `0xa80405fb`: chown, dac_override, fowner, fsetid, kill, setgid, setuid, setpcap, net_bind_service, sys_chroot, mknod, audit_write, setfcap (13). NoNewPrivs 0. `pids.max` 2100 (systemd's TasksMax of the scope, 15 % of the VM's threads-max: not ours, and larger on a larger host) |
| `cap_drop = ["all"]`, `cap_add = [the 8]` | accepted, CapEff `0x4fb` (the 8) |
| `cap_add = ["net_raw"]` or `["sys_admin"]` | the task fails at the driver: `driver does not allow the following capabilities: net_raw` |
| `security_opt = ["no-new-privileges"]`, `pids_limit = 100`, `readonly_rootfs = true` | accepted: NoNewPrivs 1, `pids.max` 100, root read-only |

With the 8 + no-new-privileges + `pids_limit = 1024`, these initialise and run: `postgres:17-alpine`, `mysql:8.4`, `mongo:7`,
`nginx:1.27-alpine`, `caddy:2`, `redis:7-alpine`, `wordpress:6-apache` (binds 80, drops to www-data),
`lscr.io/linuxserver/nginx` (s6-overlay with PUID/PGID). Rootless BuildKit (050 R1) needs seccomp/AppArmor unconfined and
`newuidmap`'s file capabilities, which no-new-privileges blocks: build jobs keep today's config.

## Decisions

### D1 The default, and what may be asked

In `internal/app` (new file `security.go`):

```go
// DefaultCapabilities: what every service of a hardened app runs with.
var DefaultCapabilities = []string{"chown", "dac_override", "fowner", "fsetid", "kill", "net_bind_service", "setgid", "setuid"}
// DockerCapabilities: Docker's default set minus net_raw, which is also Nomad's default allow_caps: what an app
// with hardening off runs with, and the only capabilities a service may ask for (anything else the driver refuses).
var DockerCapabilities = []string{"audit_write", "chown", "dac_override", "fowner", "fsetid", "kill", "mknod",
	"net_bind_service", "setfcap", "setgid", "setpcap", "setuid", "sys_chroot"}
const DefaultPidsLimit = 4096
const MaxPidsLimit = 65536
```

So a service may add audit_write, mknod, setfcap, setpcap, sys_chroot. Caravana doesn't change Nomad's `allow_caps`
(out of scope); a refusal names the five.

### D2 The model: `app.Service.Security`

```go
// Security is what a service asks for beyond or below the default its app runs with (feature 067). nil asks nothing.
Security *Security `json:"security,omitzero"`

type Security struct {
	CapAdd        []string `json:"capAdd,omitempty"`        // from DockerCapabilities, beyond the base
	CapDrop       []string `json:"capDrop,omitempty"`       // from DockerCapabilities, or exactly ["all"]
	NewPrivileges bool     `json:"newPrivileges,omitzero"`  // let setuid binaries gain privileges
	PidsLimit     int      `json:"pidsLimit,omitzero"`      // 0: DefaultPidsLimit (hardened) or none (Docker's)
	ReadOnlyRoot  bool     `json:"readOnlyRoot,omitzero"`
}
```

`omitzero` on the pointer, so no stored app's revision moves (CLAUDE.md, model fields). Validation (`validate.go`, field paths
`services[i].security.capAdd[j]` etc.):
- a capability is lower case without `CAP_` (the API refuses `SYS_CHROOT` saying to write `sys_chroot`; Compose maps, D4);
- `capAdd` entries in `DockerCapabilities`; anything else: "isn't allowed on Caravana's servers; a service may add audit_write,
  mknod, setfcap, setpcap or sys_chroot"; `all` refused;
- `capDrop` entries in `DockerCapabilities`, or exactly `["all"]`;
- no duplicates; a name in both lists refused;
- `pidsLimit` 0 or 1..65536.
- An empty `Security{}` is allowed and means nothing (like an empty check, it reads back the same).

Methods: `Effective(hardened bool) []string` = (base − CapDrop) ∪ CapAdd, sorted, where base is DefaultCapabilities when
hardened and DockerCapabilities otherwise (CapDrop `all` empties the base). `Exceptions(hardened bool) []string`: the human
words for what goes beyond the default, used by the deploy warning and the console (D7): "adds sys_chroot", "allows new
privileges", "process limit 8192" (only above DefaultPidsLimit). Lowering things (drops, read-only root, a lower limit) are not
exceptions; the console shows them as settings.

### D3 The translation

`nomadjob.withSecurity(config, svc, hardened)` beside `withLimits`, used by `task()` and `ScheduleRunJob` (a run has the
security its service's copies have):

- hardened: `cap_drop = ["all"]`, `cap_add = Effective(true)` (left out when empty), `security_opt = ["no-new-privileges"]`
  unless NewPrivileges, `pids_limit = PidsLimit or DefaultPidsLimit`, `readonly_rootfs = true` when asked.
- hardening off: nothing for capabilities when Effective(false) equals DockerCapabilities, else `cap_drop = ["all"]` and
  `cap_add = Effective(false)`; no security_opt; `pids_limit` only when asked; `readonly_rootfs` when asked. **A service with no
  Security in an app with hardening off gets a config identical to today's** (its golden files don't move).

Where `hardened` comes from: a new field of `app.Deployment`:

```go
// Hardened says the deploy ran the app's services with the documented default (feature 067). false for an app with
// hardening off, and for every deployment recorded before 067, which ran with Docker's defaults.
Hardened bool `json:"hardened,omitempty"`
```

Translate reads `d.Hardened`, so it stays pure and its signature doesn't change. The deployment record keeps it (migration
0056 adds `deployments.hardened`, default 0), so the export of a deployment (011) writes what that deployment ran; old records
read false, which is what they ran. `ScheduleRunJob` takes a `hardened bool` parameter: a run takes the live deployment's, so it
has the security its service's copies have, and turning the setting on or off changes runs only from the next deploy. `internal/templates/check.go` translates with `Hardened: true` (a template makes a new
app). The spec hash covers the task config, so turning hardening on or off rolls every service at the next deploy (spec
edge case).

### D4 Compose and the overlay

`internal/compose`:
- `fields.go`: allow `cap_add`, `cap_drop`, `read_only`, `security_opt`, `pids_limit` (and the `deploy.resources.limits.pids`
  form compose-go folds into `pids_limit`, if it does: check `types.ServiceConfig`); drop the `cap_add` hint; `privileged` stays
  refused.
- mapping: names are upper-cased in Compose files (`SYS_CHROOT`, `CAP_SYS_CHROOT`): lower-case them and strip `cap_`. `ALL` in
  cap_drop maps to `all`; in cap_add it is refused naming `services.<name>.cap_add`. `security_opt`: `no-new-privileges`,
  `no-new-privileges:true` (the default, nothing set) and `no-new-privileges:false` (NewPrivileges) only; anything else
  (`seccomp=…`, `apparmor=…`, `label=…`) refused naming `services.<name>.security_opt`. `pids_limit` ≤ 0 (unlimited) refused
  ("a service always has a process limit; ask for a larger one, up to 65536"). `read_only: true` → ReadOnlyRoot.
- `Overlay.Security *app.Security` (`omitzero`, in `Empty()`): the owner's way to set it without editing the file (Aspire's
  file). A service with security in both the file and the overlay is refused naming `services.<name>.security`, as files are.
- The console's Compose form (`composeform.go` `draftService`) keeps an overlay's Security on save, as it keeps Placement.

### D5 Rollout: per app, beside the app (recommended; the maintainer has not ruled yet)

Migration `0056_app_hardening.sql`:

```sql
-- app_docker_defaults lists the apps that run with Docker's default capabilities instead of the documented minimum
-- (feature 067). The apps that exist when this migration runs keep how they ran; an app not listed is hardened.
CREATE TABLE app_docker_defaults (
	app_id TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE,
	since  TEXT NOT NULL
);
INSERT INTO app_docker_defaults (app_id, since) SELECT id, strftime('%Y-%m-%dT%H:%M:%fZ','now') FROM apps;
```

Absent means hardened, so every path that creates an app (deploy, create without deploying, templates, previews, CI, Aspire,
restore of a self-backup that lacks the table's rows) makes a hardened app with no code of its own. Store: `AppHardened(ctx,
id) (bool, error)`, `SetAppHardened(ctx, id, on bool) (changed bool, err error)`. The self-backup (063) covers the SQLite file, so
the table comes along.

- Deploy (`service/deploy.go`, where `app.Deployment` is made): `dep.Hardened` from the store.
- A copy to a new app (`CopyApp`) takes the source's setting. A promotion's target already exists and keeps its own; a preview
  (049) is created from CI's definition with no source app on the server, so it is hardened, which shows early what a
  hardened production would do.
- Schedule runs: the live deployment's (D3).
- `Service.SetHardening(ctx, appID, on)`: LevelMaintain (as image-update settings); one audit entry (the log's
  closed action list has no new action: `updated`, path `hardening`, from "Docker's defaults" to "hardened" or back) when it changes, `s.noChange` otherwise; it never deploys.

Why not the alternatives: a field in the app's document fights the declarative API (a client that doesn't know the field, like
`PublishToCaravana`, would turn it off at each deploy, or the server would have to merge); an installation-wide switch hardens
every app at once with no way to try one; waiting for a major release leaves new apps unhardened for months.

### D6 Helpers: their own minimum, whatever the app's setting

`nomadjob.helperSecurity(config, caps ...string)`: `cap_drop = ["all"]`, `cap_add = caps` (left out when none),
`security_opt = ["no-new-privileges"]`, `pids_limit = 1024`. Sets:

| Helper | Image | Set |
| --- | --- | --- |
| names sidecar (`names.go`) | BusyBox | none |
| `caravana-volumes` prestart (`volumes.go`), `caravana-site` (`site.go`), `caravana-sqlite` and `caravana-upload` (`sqlite.go`), archive (`archive.go`), OpenSearch helpers (`opensearch.go`), backup `upload`, restore `download` (`backup.go`), dump-engine rclone tasks (`dumps.go`) | rclone/BusyBox, alpine/sqlite | files: chown, dac_override, fowner, fsetid |
| backup `dump` and `restore` tasks, dump-engine dump/restore tasks (the database's own image) | the service's | DefaultCapabilities (they may switch to the database's user) |
| backup copy, backup check, image scan | rclone, Grype | none |
| build (`build.go`) | BuildKit, git | unchanged (050 R1) |

The lab steps that run each helper prove its set; a helper that fails gets the files set (or the default set) and the table here
is updated with why. Every helper change moves golden files; they are regenerated and read.

Upgrade note: the helpers change in every app's job, so the first deploy of an existing app after the upgrade replaces the
services that have a helper (most have the names sidecar), even with hardening off. Their own containers run as before.

### D7 What the owner sees

- **Deploy result**: one warning per service with exceptions (hardened apps only): `service "api" asks for more than the
  default: adds sys_chroot, allows new privileges`. It reaches the API answer, the console's deploy result and CI's output like
  every warning.
- **Configure › Services** (`internal/ui/configure.go`, `hardening.go`): a "Container security" panel: "Hardened: services run
  with the documented minimum (8 capabilities, no new privileges, a process limit)" with Turn off hardening, or "Docker's
  defaults: this app was created before hardening" with Turn on hardening (POST `/apps/{id}/hardening`, LevelMaintain; the
  confirm says nothing changes until the next deploy, which replaces every service). Per service, a "Security" group of
  read-only rows like Placement's: Capabilities ("the default + sys_chroot", or the list when it drops some), New privileges,
  Process limit, Root filesystem, the exceptions line in `Security.Exceptions`' words (so the deploy warning and the page say
  the same) and "Set through the Compose file, the overlay or the API". A service that asks nothing shows one line: the
  default, or Docker's defaults.
- **Export** (HCL and JSON): the job's config holds `cap_drop`, `cap_add`, `security_opt`, `pids_limit`, `readonly_rootfs`
  (hcl.go writes config keys generically; check lists and ints render).

### D8 API

- `api/openapi.yaml` 0.84.0 → 0.85.0: `ServiceSecurity` schema on `Service.security`; `Deployment.hardened`;
  `GET /v1/apps/{id}/hardening` → `{"hardened": bool}` (LevelView) and `PUT /v1/apps/{id}/hardening` `{"hardened": bool}` →
  the same (LevelMaintain), 404 for an unknown app. Rules in `internal/api/access.go`; no `scopeRules` entry (a deploy token may
  not turn hardening off); the console route in `internal/ui/access.go` and its parity with the PUT.
- MCP (`internal/mcpserver`): nothing new; `get_app` shows the definition with its security.

### D9 Constitution

VII (Secure by Default) gets: "Every container Caravana runs starts from a documented minimum (capabilities, no new
privileges, a process limit); anything more is asked for in the app's definition and shown in the console. Apps from before
067 keep Docker's defaults until their owner turns hardening on." Through `/speckit-constitution`, its own commit, 1.3.1 →
1.4.0 (MINOR: a material expansion). Pending the maintainer's yes, like the rollout.

## Constitution Check

- I Small by Default: no new runtime dependency or Go module. ✔
- II One Model: the security settings live in `app.Service`; Compose and the API normalise into them; Translate stays pure
  (reads `Deployment.Hardened`) with golden tests. No new helper task or job. ✔
- III Safe, Reversible Deploys: turning hardening on is an explicit owner action; the deploy after it is health-checked with
  auto-revert like any other. The helpers' change rolls services once at the first deploy after the upgrade (D6): a service's
  definition (the job's spec) did change. ✔
- IV Fail Loudly: every capability, security_opt and pids_limit Caravana can't honour fails with the field named, before Nomad
  is called; exceptions are warnings in the deploy result. ✔
- V API-First: the console's toggle and the API's PUT call the same service method; openapi changes in the same commit. ✔
- VI Nomad-Native: plain docker driver options in the job JSON; export holds them. ✔
- VII Secure by Default: this feature; amendment D9. ✔
- VIII Plain, Tested Go: table tests for validation, Compose mapping and translation; golden files; lab gate step. ✔

## Testing

- `internal/app`: validation table (canonical names, allowed set, `all`, duplicates, both lists, limits), `Effective`,
  `Exceptions`, JSON round trip (an empty `{}` reads back), no-revision-move check (an app without security marshals as before).
- `internal/compose`: mapping table (`CAP_` prefix, upper case, `ALL`, security_opt forms, pids_limit ≤ 0, read_only), overlay
  security, file + overlay refused.
- `internal/nomadjob`: goldens for a hardened app, a hardened app with exceptions, an app with hardening off and security set;
  existing goldens move only for helpers; schedule run test; HCL export test with the new keys.
- `internal/store`: migration test (existing apps listed, new ones hardened, cascade on delete), get/set.
- `internal/service`: deploy records `Hardened`; copy/promote to a new target carries the setting; SetHardening audit/no-change;
  the deploy warning; schedule runs.
- `internal/api`, `internal/ui`: access walks, parity, the PUT/GET, Configure rendering both states and a service's exceptions,
  `TestEveryWriteRouteLeavesOneEntry`.
- Lab, new step `hardening` (`cmd/caravana/gate_hardening_test.go`): deploy a new one-service app (BusyBox `sleep`) and read
  `/proc/1/status` through Run a command (020.5): CapEff `00000000000004fb`, NoNewPrivs 1, `/sys/fs/cgroup/pids.max` 4096;
  redeploy with `cap_add: [SYS_CHROOT]`: CapEff has bit 18, the deploy's warnings name it, Configure lists it; mark the app
  as Docker's defaults through the API, deploy: CapEff `a80405fb`, NoNewPrivs 0; turn it on again. The existing steps that run
  helpers (backups, restores, SQLite, site, volumes, dumps, OpenSearch, scan, copies) prove D6.

## Docs

A guide page `docs/guide/configure/security.md` (default set, how to ask in Compose and the API, the rollout, turning it on),
a line in `docs/guide/deploy/compose.md`'s supported keys, the API reference, `changelog.d/067-hardened-defaults.md`
(### Security, ### Upgrade: existing apps keep Docker's defaults; the first deploy after the upgrade replaces services once),
and the Configure screenshot (by the docs workflow).
