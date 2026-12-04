# 067 Hardened container defaults (branch `alta/kindly-corinth-w6pg`)

Feature 067 (`specs/067-hardened-defaults`, CodeAlta task `8g6t`, GitHub #49): every container Caravana runs starts from a
documented minimum, and anything more is in the app's definition and shown in the console. `plan.md` D1–D9 are the decisions.
Migration 0056, API 0.85.0, no new module, constitution 1.4.0 (VII, approved by the maintainer 2026-12-04 with the rollout D5).

- The default (`app.DefaultCapabilities`): chown, dac_override, fowner, fsetid, kill, net_bind_service, setgid, setuid;
  no-new-privileges; `pids_limit` 4096 (`app.DefaultPidsLimit`). A service may add only what Nomad's default `allow_caps` allows
  beyond it (audit_write, mknod, setfcap, setpcap, sys_chroot; `app.DockerCapabilities` is the 13): anything else the driver
  refuses at start, so Caravana refuses it first, naming the field.
- `app.Service.Security` (capAdd, capDrop, newPrivileges, pidsLimit up to 65536, readOnlyRoot) from the API, Compose
  (`cap_add`, `cap_drop`, `read_only`, `security_opt` no-new-privileges only, `pids_limit`, `deploy.resources.limits.pids`) or
  the overlay. `Security.Exceptions` words the deploy warning and the Services page alike.
- Rollout (D5, recommended, not yet ruled on): per app, beside the document (`app_docker_defaults`, absent = hardened). Apps
  that existed at migration 0056 keep Docker's defaults until their owner turns hardening on (Services › Container security, or
  `PUT /v1/apps/{id}/hardening`, maintain level). `deployments.hardened` records what each deploy ran: Translate reads
  `Deployment.Hardened`, an export writes what ran, schedule runs follow the live deployment. A copy to a new app takes the
  source's setting; a promotion's target keeps its own; a preview is hardened.
- Helpers (D6) always run with their own set, no new privileges and `pids_limit` 1024: names, backup copy and check, scan: none;
  volumes, site, SQLite, archive, upload, download, dump-engine rclone tasks: chown, dac_override, fowner, fsetid; the dump and
  restore tasks in the database's own image: the default 8. Builds keep 050 R1's settings. The helper change rolls each existing
  app's services with a helper once, at its first deploy after the upgrade.

## Lab research (2026-12-03, Nomad 2.0.7)

Default task CapEff `0xa80405fb`; `cap_drop all` + the 8 gives `0x4fb`; `cap_add net_raw` or `sys_admin` fails the task at the
driver ("driver does not allow the following capabilities"); `security_opt no-new-privileges`, `pids_limit` and
`readonly_rootfs` are accepted under the default plugin config. Hardened, these initialise and run: postgres:17-alpine,
mysql:8.4, mongo:7, nginx:1.27-alpine, caddy:2, redis:7-alpine, wordpress:6-apache, lscr.io/linuxserver/nginx. Without
Caravana's limit the lab container's `pids.max` read 2100: systemd's TasksMax for the scope (15 % of the small VM's
threads-max), not Docker's.

## Lab results

The gate, 2026-12-03, in pieces (a full `TestLab` never reached the gate: see below):
- New step `hardening` passed alone (76 s) and in a gate run (64 s): a new app's CapEff `4fb`, NoNewPrivs 1, `pids.max` 4096;
  `capAdd sys_chroot` gives `404fb` and the deploy warning; hardening off gives `a80405fb` and NoNewPrivs 0; on again, `4fb`.
- With the helpers hardened, these passed: the 23 console steps up to `console-app-actions` (names, volumes) and the gate steps
  clean through `service-dns`, `names-across-apps`, `static-site`, `backup-restore`, `volume-backup-restore`,
  `sqlite-backup-restore`, `backup-copies`, `mysql-backup-restore`, `mongodb-backup-restore`, `self-backup`, `stop-timeout`,
  `broken-reverts`, `deploy-one-service`, `rollback-export`, `projects-promote`, `app-actions`, `schedules`, `schedule-in-copy`
  through `autoscale` (builds, previews, templates, published ports, placement, space), `image-scan`, `image-updates`.
  `dns-records` and `deploy-from-ci` skip without their lab settings; `ports-closed` runs only in a whole gate and wasn't run.
- Failures that passed when run again alone: `console-terminal` (a timeout at a different point each time), `mongodb-backup-restore`
  (2 of 16 writer inserts got an empty exec answer, Nomad's exec race), `schedules` (a run's kept output empty after the three
  reads), `image-scan` (the candidate not judged within 10 minutes in a long run).
- Failures on `main` too, so not 067's: `console-domains-states` (a saved path not shown beside its domain; task `qjs7`), which
  stops every full `TestLab` before the gate, and `opensearch` / `opensearch-snapshot` (the deployment not healthy in 6 or 8
  minutes on the 2 GiB VM, with Docker's defaults as well; task `tg9w`).

## The maintainer's rulings (2026-12-04)

Yes to every open decision as built: the rollout D5 (apps from before 067 keep Docker's defaults until their owner
turns hardening on), constitution 1.4.0, a rollback using the current setting, automatic deploys applying it,
`cap_drop` outside Docker's 13 refused, the API taking `sys_chroot` (uppercase refused with a hint), previews always
hardened, and the docs page and taller screenshot. Two changes, made by the lead: the Container security panel moved
below the service panels (the designer's suggestion), and the Saved line takes the idle mark when hardening was
turned off or nothing changed, the healthy mark only when it was turned on (green reads as "safe").
