# Feature Specification: Hardened container defaults

**Feature Branch**: `alta/kindly-corinth-w6pg` (CodeAlta task `8g6t`, GitHub #49)

**Created**: 2026-12-03

**Status**: Draft
<!-- A release updates the Status line of every feature it contains: "Implemented, vX.Y.Z" (or "Implemented, unreleased" before the release). -->

**Input**: GitHub #49 (QA, 2026-11-26): restrictive, documented defaults for every container Caravana runs: capabilities
dropped except a short documented list, no new privileges, a process limit, and a read-only root filesystem on request. Anything
an app needs beyond the defaults is asked for in its definition and shown in the console next to the app.

## Today

Every container Caravana generates runs with Docker's default capabilities minus `net_raw` (13 capabilities: chown, dac_override,
fowner, fsetid, kill, setgid, setuid, setpcap, net_bind_service, sys_chroot, mknod, audit_write, setfcap), may gain privileges
through setuid binaries, has no process limit of Caravana's own, and has a writable root filesystem. Nothing about it is
written down or visible. A Compose `cap_add` is refused outright.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - New apps run with a documented minimum (Priority: P1)

An owner deploys a new app (an image, a Compose file, a template, from CI or Aspire) without saying anything about security. Its
containers run with the documented default: eight capabilities (chown, dac_override, fowner, fsetid, kill, setgid, setuid,
net_bind_service), no new privileges, a limit of 4096 processes, a writable root filesystem.

**Why this priority**: it is the outcome #49 asks for: a container may do on the server the documented minimum and no more.

**Independent Test**: deploy a new app with one service and no security settings; inside its container, the effective capability
set is exactly the eight, `NoNewPrivs` is 1 and the process limit is 4096.

**Acceptance Scenarios**:

1. **Given** a new app with no security settings, **When** it is deployed, **Then** its containers have exactly the default
   capability set, no new privileges and the default process limit.
2. **Given** a new app running Postgres, MySQL, MongoDB, nginx, Caddy, Redis or WordPress, **When** it is deployed, **Then** it
   starts and passes its health check as it did before.
3. **Given** a service that did not ask for a capability, **When** it runs, **Then** it does not have that capability (negative
   test of #49).

### User Story 2 - An app asks for an exception, and everyone sees it (Priority: P1)

A service that needs more (a capability outside the default set, setuid binaries, a higher process limit) asks for it in its
definition (Compose `cap_add`, `security_opt: [no-new-privileges:false]`, `pids_limit`, or the API's service security). It may
also ask for less (`cap_drop`, `read_only: true`). The deploy shows the exceptions it asked for, and the console lists them on
the app.

**Why this priority**: without a way to ask, the defaults would break the few images that need more; without showing it, the
exceptions would be invisible.

**Independent Test**: deploy a Compose app with `cap_add: [SYS_CHROOT]`; the container has sys_chroot, the deploy result carries a
warning naming it, and Configure lists it on the service.

**Acceptance Scenarios**:

1. **Given** a service with `cap_add: [SYS_CHROOT]`, **When** it is deployed, **Then** its container has the default set plus
   sys_chroot, the deploy result lists the exception, and the app's Configure page shows it on that service.
2. **Given** a service with `cap_add: [NET_ADMIN]` (a capability the servers don't allow), **When** it is deployed, **Then** the
   deploy fails before anything runs, with an error naming the field and the capabilities that may be asked for.
3. **Given** a service with `cap_drop: [ALL]` and `cap_add: [NET_BIND_SERVICE]`, **When** it is deployed, **Then** its container
   has only net_bind_service.
4. **Given** a service with `read_only: true`, **When** it is deployed, **Then** its root filesystem is read-only (volumes and
   Caravana's own folders stay writable).
5. **Given** `security_opt` with anything but no-new-privileges, or `pids_limit: -1`, **When** it is deployed, **Then** the deploy
   fails naming the field.
6. **Given** an app with exceptions, **When** it is exported as a Nomad job (JSON or HCL), **Then** the job holds the same settings.

### User Story 3 - Existing apps keep running until their owner turns hardening on (Priority: P1)

An owner upgrades Caravana. Their apps keep running as before, also after their next deploy: hardening is off for every app that
existed before the upgrade. Configure shows "Docker's defaults" for such an app with a way to turn hardening on; the API has the
same. Once on, the app's next deploy replaces its services with hardened ones; if a service then fails its health check, the
deploy reverts as any failed deploy does, and the owner can add the exception the service needs or turn hardening off again.

**Why this priority**: dropping capabilities can break a running app on its next redeploy; an upgrade must never do that on its own.

**Independent Test**: with an app created before the migration, deploy it again; its container still has the 13 capabilities.
Turn hardening on and deploy; it now has the eight.

**Acceptance Scenarios**:

1. **Given** an app that existed when the upgrade ran, **When** it is deployed again, **Then** it runs with Docker's defaults as
   before, and Configure says so and offers to turn hardening on.
2. **Given** such an app, **When** its owner turns hardening on, **Then** the change is recorded in the audit log, nothing is
   redeployed by it, and the next deploy runs the services hardened.
3. **Given** a hardened app, **When** an owner turns hardening off, **Then** the audit log records it and the next deploy runs the
   services with Docker's defaults.
4. **Given** an app with hardening off, **When** it is copied or promoted to a new app, **Then** the new app takes the source's
   setting; an app that already exists keeps its own.
5. **Given** an app created after the upgrade, **When** it is deployed, **Then** it is hardened.

### User Story 4 - Caravana's own helpers run with their own minimum (Priority: P2)

The helper tasks and jobs Caravana adds to an app (the names sidecar, volume preparation, SQLite copies, site unpacking, backups,
restores, copies, checks, dumps, scans) run with the capabilities each needs, no new privileges and a process limit, whatever the
app's own setting. Builds keep what rootless BuildKit needs.

**Why this priority**: helpers run next to the app on the same server; they should not be the loosest thing there.

**Independent Test**: the lab's backup, restore, SQLite, site and scan steps pass with the helpers hardened.

**Acceptance Scenarios**:

1. **Given** any app, **When** its job is built, **Then** every helper task has its own minimal capability list, no new
   privileges and a process limit.
2. **Given** a build, **When** its job runs, **Then** it keeps today's settings (rootless BuildKit needs them) and succeeds.

### Edge Cases

- A capability named in upper case or with the `CAP_` prefix (`CAP_SYS_CHROOT`) is the same as `sys_chroot`.
- A capability both added and dropped is refused naming the field.
- `cap_add: [ALL]` is refused: it would ask for capabilities the servers don't allow.
- A process limit above 65536 is refused naming the field.
- A read-only root with an image that writes outside its volumes fails its health check and the deploy reverts; that is the
  owner's explicit choice.
- Schedule runs use the service's image and its security, and the app's hardening setting.
- A deploy that changes only the hardening setting replaces every service of the app (each one's definition changed).
- The setting is kept beside the app, so turning it on or off moves no app revision and asks for no If-Match.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Every service of a hardened app MUST run with the documented default: capabilities chown, dac_override, fowner,
  fsetid, kill, setgid, setuid, net_bind_service; no new privileges; a process limit of 4096; a writable root filesystem.
- **FR-002**: A service MUST be able to ask for capabilities beyond the default from the set the servers allow (audit_write,
  mknod, setfcap, setpcap, sys_chroot), to drop default capabilities (one by one or all), to allow new privileges, to set its
  process limit (1 to 65536), and to make its root filesystem read-only.
- **FR-003**: A capability outside the allowed set, an unknown name, `security_opt` other than no-new-privileges, an unlimited or
  too-high process limit, and a capability both added and dropped MUST fail the deploy before anything runs, with an error naming
  the field.
- **FR-004**: Compose `cap_add`, `cap_drop`, `read_only`, `security_opt` (no-new-privileges only) and `pids_limit` MUST map to the
  service's security settings; `privileged` stays refused.
- **FR-005**: A deploy MUST return a warning listing each service's exceptions (anything beyond the default or a read-only root
  or a changed process limit), and the console MUST show them on the app's Configure page.
- **FR-006**: Hardening MUST be a per-app setting kept beside the app, never in its definition. Apps that exist when the upgrade
  runs MUST have it off; apps created afterwards MUST have it on; a new app made by copy or promotion takes its source's setting.
- **FR-007**: An app with hardening off MUST start from Docker's defaults as before this feature (13 capabilities, new privileges
  allowed, no process limit of Caravana's), with what its services ask for applied on top: dropped capabilities, a process limit,
  a read-only root. An app with no security settings and hardening off runs exactly as before.
- **FR-008**: Owners (and those allowed to change the app) MUST be able to turn hardening on or off from the console and the API;
  each change MUST leave one audit entry and MUST NOT redeploy by itself.
- **FR-009**: Helper tasks and jobs MUST run with their own minimal capability list, no new privileges and a process limit,
  whatever the app's setting; build jobs keep today's settings.
- **FR-010**: The Nomad job export (JSON and HCL) MUST hold the same settings the deploy registers.
- **FR-011**: The API contract MUST describe the service security settings and the hardening setting, with a new version.
- **FR-012**: The guide MUST document the default set, how to ask for exceptions, the rollout and how to turn hardening on.

### Key Entities

- **Service security**: what one service asks for beyond or below the default: added capabilities, dropped capabilities,
  new privileges allowed, process limit, read-only root. Part of the app's definition.
- **App hardening setting**: on or off, kept beside the app; off for apps that existed at the upgrade.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A new app with no security settings runs with exactly 8 capabilities instead of 13, no new privileges and a
  process limit, proven in the lab.
- **SC-002**: The seven common images tested in the lab (Postgres, MySQL, MongoDB, nginx, Caddy, Redis, WordPress) and the lab's
  existing apps deploy and pass their health checks hardened, with no exception asked.
- **SC-003**: No app that existed before the upgrade changes how it runs until its owner turns hardening on.
- **SC-004**: Every exception an app asks for is visible in two places: the deploy result and the app's Configure page.

## Assumptions

- Nomad's Docker plugin keeps its default `allow_caps` (Docker's default set minus net_raw); Caravana doesn't change it, so the
  capabilities an app may ask for are the five the default leaves out.
- The rollout (off for existing apps, on for new ones, per app) is the recommended choice; the maintainer has not ruled yet.
- Build pools (servers set aside for builds) are already possible with 042's placement labels and are out of scope, as are
  seccomp and AppArmor profiles, user namespaces and changing `allow_caps`.
