# Container security

Every service of a new app runs with a small, fixed set of rights on its server: eight Linux capabilities, no new
privileges and a limit on how many processes it may run. You set nothing to get this. A service that needs more asks
for it in the app's definition, and the console and every deploy say which services do. An app that already ran when
Caravana started hardening keeps running as before until you turn hardening on for it.

This page says what the default is, how a service asks for more or for less, and how to turn hardening on for an
older app.

## The default

| | A hardened app | An app with hardening off |
| --- | --- | --- |
| Capabilities | 8: `chown`, `dac_override`, `fowner`, `fsetid`, `kill`, `net_bind_service`, `setgid`, `setuid` | Docker's 13: the same 8 and `audit_write`, `mknod`, `setfcap`, `setpcap`, `sys_chroot` |
| New privileges | Not allowed: a setuid program in the container gains nothing | Allowed |
| Process limit | 4096 | None of Caravana's |
| Root filesystem | Writable | Writable |

The eight capabilities are what common images need to start: change the owner and mode of their files (`chown`,
`dac_override`, `fowner`, `fsetid`), switch from root to the app's own user (`setgid`, `setuid`), signal their own
processes (`kill`) and listen on a port below 1024 (`net_bind_service`). The process limit counts threads too.

"Docker's 13" is Docker's own default set without `net_raw`, which Caravana's servers do not allow. No server lets a
container have a capability outside those 13, so `net_admin`, `net_raw`, `sys_admin` and the like are never
available, hardened or not.

A new app is hardened, whatever made it: the console, a Compose file, a
[template](../deploy/templates.md#container-security-in-a-template), CI or Aspire. The one exception is a copy of an
app that has hardening off, see [What follows the setting](#what-follows-the-setting).

## What an app runs with

The **Container security** panel is at the end of **Configure › Services**, below the service panels. For a hardened app it says "Hardened: services
run with the documented minimum (8 capabilities, no new privileges, a process limit)." For an app with hardening off
it says "Docker's defaults: hardening is off for this app." Anyone who can see the app sees the panel. The button
under it is for people who maintain the app, see [Apps from before hardening](#apps-from-before-hardening).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-configure-hardening-dark.png">
  <img alt="The Container security panel of the web app on Configure › Services: Hardened, services run with the documented minimum of 8 capabilities, no new privileges and a process limit, with a Turn off hardening button." src="../../images/app-configure-hardening-light.png" width="760">
</picture>

Each service on the page has its own **Container security** group, below its placement and scaling. It is read-only:

- A service that asks for nothing says "The default: 8 capabilities, no new privileges, at most 4096 processes." In
  an app with hardening off it says "Docker's defaults."
- A service that sets something shows four rows, **Capabilities**, **New privileges**, **Process limit** and **Root
  filesystem**, and, when it asks for more than the default, a line such as "Asks for more than the default: process
  limit 8192." Under them: "Set through the Compose file, the overlay or the API."

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-configure-security-dark.png">
  <img alt="The lower half of the search service's panel on Configure › Services: placement, scaling, and the Container security group with Capabilities the default, New privileges not allowed, Process limit 8192, Root filesystem writable and the line Asks for more than the default: process limit 8192, beside the Also set rows and above the backups." src="../../images/app-configure-security-light.png" width="760">
</picture>

The panel follows what the app's copies run with, which is what its newest healthy deployment ran with. After you
turn hardening on or off, it says that the change waits for the next deploy. Saving a service on this page keeps its
security settings as they are.

## Ask for more, or for less

A service's security settings are part of the app's definition. The console has no inputs for them: set them in the
Compose file, in the Compose overlay or through the API.

| What | In a Compose file | In the definition | Rules |
| --- | --- | --- | --- |
| Add a capability | `cap_add` | `security.capAdd` | One of Docker's 13. Beyond the default that leaves `audit_write`, `mknod`, `setfcap`, `setpcap` and `sys_chroot`. `ALL` is refused. |
| Drop a capability | `cap_drop` | `security.capDrop` | Any of Docker's 13, or `ALL` alone to start from none. |
| Allow new privileges | `security_opt: ["no-new-privileges:false"]` | `security.newPrivileges: true` | For an image that relies on a setuid program. |
| Process limit | `pids_limit`, or `deploy.resources.limits.pids` | `security.pidsLimit` | 1 to 65536. Left out: 4096 in a hardened app. No limit at all (`-1`) is refused. |
| Read-only root filesystem | `read_only: true` | `security.readOnlyRoot: true` | See [A read-only root filesystem](#a-read-only-root-filesystem). |

In a Compose file a service asks like this:

```yaml
services:
  search:
    image: opensearchproject/opensearch:2.19.1
    pids_limit: 8192
  web:
    image: ghcr.io/acme/web:1.8.2
    read_only: true
    cap_drop: [ALL]
    cap_add: [NET_BIND_SERVICE]
```

Here `search` may run 8192 processes, and `web` runs with one capability on a read-only root. A Compose file may
write a capability as `SYS_CHROOT`, `CAP_SYS_CHROOT` or `sys_chroot`.

In the definition the same settings are the service's `security` object. The Compose overlay takes the same object
per service (`services.<name>.security`), for a file you would rather not change:

```json
{
  "name": "search",
  "image": "opensearchproject/opensearch:2.19.1",
  "security": { "pidsLimit": 8192 }
}
```

```json
{
  "name": "web",
  "image": "ghcr.io/acme/web:1.8.2",
  "security": { "capDrop": ["all"], "capAdd": ["net_bind_service"], "readOnlyRoot": true }
}
```

In the definition and the overlay a capability is written in lower case without `CAP_`.

A deploy is refused before anything runs, with an error that names the field, when:

- a capability is not one of Docker's 13, for example `cap_add: [NET_ADMIN]`. The message lists what a service may
  add and drop;
- a capability is both added and dropped, or listed twice, or `all` is dropped together with other names;
- the process limit is above 65536;
- `security_opt` holds anything but `no-new-privileges`. Caravana does not change a container's seccomp, AppArmor or
  SELinux profile;
- a service sets its security both in the Compose file and in the overlay. Set it in one place;
- the file has `privileged`, which is never allowed.

`security_opt: [no-new-privileges]` is accepted with a warning: a hardened app's services always run that way, and an
app with hardening off does not get it for one service.

### What a deploy says

When a service of a hardened app asks for more than the default, the deployment carries one warning for that service,
for example `service "search" asks for more than the default: process limit 8192`. You see it on the entry in the
app's **Deployments** tab and in the deployment's `warnings` in the API. What counts as more: a capability outside
the default eight, new privileges, and a process limit above 4096. Dropping capabilities, a lower limit and a
read-only root ask for less, so they carry no warning.

### In an app with hardening off

The service's settings apply on top of Docker's defaults: dropped capabilities are dropped, a process limit is set and
a read-only root is read-only. Adding one of the 13 changes nothing, since the service already has them all, and new
privileges are already allowed. No deploy warns, since nothing goes beyond what the app already runs with.

## A read-only root filesystem

With `read_only: true` (or `readOnlyRoot`) a service can't write to its image's files. Its volumes stay writable, and
so do the folders Nomad gives each copy: `/alloc`, `/local` and `/secrets`. Everything else is read-only, `/tmp`
included. An image that writes anywhere else fails to start or fails its health check, and the deploy is reverted as
any failed deploy is. Give such a service a volume where it writes, or leave the root writable.

## Apps from before hardening

An app that existed when Caravana was upgraded to hardened defaults has hardening off. It runs with Docker's defaults
as it always did, also after its next deploy, so the upgrade breaks nothing by itself. Its **Container security**
panel says "Docker's defaults: hardening is off for this app."

To harden it, you need the maintain level on the app:

1. On **Configure › Services**, choose **Turn on hardening**. The panel opens a confirmation: "Services will run with
   8 capabilities, no new privileges and a process limit of 4096. Nothing changes until the next deploy, which
   replaces every service. A service that needs more asks for it in its definition." Press **Turn on hardening**
   there.
2. The page says "Saved. Nothing changes until the next deploy, which replaces every service." Nothing was deployed.
   Until a deploy ends healthy, the panel reads "Hardening is on from the next deploy: the services still run with
   Docker's defaults."
3. Deploy the app, for example with **Deploy** in its header. The deploy replaces the copies of every service, also
   the ones whose image and settings did not change.
4. If every service passes its health check, the panel's first line starts with "Hardened:". If one does not, the
   deploy is reverted and the old copies, which run with Docker's defaults, keep serving. Read the failed copy's
   output under **Logs** (a missing capability usually shows as "Operation not permitted"), give the service what it
   needs as described above, and deploy again.

**Turn off hardening** is the way back, with the same steps: "Services run with Docker's defaults again: 13
capabilities, new privileges allowed and no process limit. Nothing changes until the next deploy, which replaces every
service." Until that deploy, the panel reads "Hardening is off from the next deploy: the services still run with the
documented minimum."

Turning hardening on or off is written to the [audit log](../../audit-log.md), as a change of `hardening` from
`Docker's defaults` to `hardened` or back.

### Through the API

`GET /v1/apps/{id}/hardening` answers `{"hardened": true}` or `{"hardened": false}`, for anyone who can see the app.
`PUT` on the same path turns it on or off and needs the maintain level. A deploy token can't call it. Like the button,
it deploys nothing.

```bash
auth="Authorization: Bearer $CARAVANA_TOKEN"
curl -s -X PUT -H "$auth" -H "Content-Type: application/json" \
  --data '{"hardened": true}' "$CARAVANA_URL/v1/apps/shop--production--web/hardening"
```

A body without `hardened` is refused with `400`. The setting is kept beside the app, not in its definition, so it
does not change the app's revision and takes no `If-Match`. Each deployment says what it ran with in its `hardened`
field. See [The HTTP API](../reference/api.md).

## What follows the setting

- **Copy to** another environment makes a new app with the source's setting: a copy of an app with hardening off has
  it off too. See [Projects and environments](../operate/projects.md#copy-to).
- **Promote to** keeps the target's own setting. The services take the source's security settings, like the rest of
  their shape.
- A [preview](../../previews.md) is always hardened, also when the app it copies is not. It shows early what
  hardening would do to that app.
- **Redeploy this version** runs an earlier version with the app's setting of today, not the one that version ran
  with. See [Go back to an earlier version](../deploy/rollback.md#go-back-to-an-earlier-version).
- A [schedule](../operate/schedules.md) that runs in a new copy has the security its service's copies have.
- **Export jobspec** writes the same settings into the Nomad job. See
  [Export a jobspec](../deploy/rollback.md#export-a-jobspec).

## Caravana's own tasks

Caravana runs small tasks of its own beside your services: the one that keeps service names up to date, the ones that
prepare volumes, static sites and the runs of a schedule, backups and restores, and image scans. They do not follow
the app's setting. Each always runs with no new privileges, a limit of 1024 processes and only the capabilities its
work needs:

- none at all for service names, image scans, the task that prepares a [schedule's run](../operate/schedules.md#what-a-run-sees),
  and the checks and copies of a backup destination;
- the four that change the owner and mode of files (`chown`, `dac_override`, `fowner`, `fsetid`) for the tasks that
  copy files: volumes and their archives, static sites, SQLite copies, and the upload and download of a backup;
- the default eight for a database dump or restore, which runs in the database's own image.

A build from Git keeps the settings its builder needs, see [Build from a Git repository](../../building-from-git.md).

## Next

- [Copies, memory and health checks](resources.md)
- [Limits, sysctls and files](../../opensearch-apps.md)
- [From a Compose file](../deploy/compose.md#which-attributes-compose-files-may-use)
- [People and roles](../../people.md)
