# 062 Names across apps (branch `alta/peaceful-castor-bcvs`)

Names across apps (`specs/062-names-across-apps`, CodeAlta task `2xg2`, worktree branch `alta/peaceful-castor-bcvs`): the apps of
one project › environment reach each other by name. `plan.md` D1–D9 are the decisions, R1–R2 the lab facts. API 0.68.0, no migration,
no new module, no policy change (a job's template lists its namespace's registrations with its default workload identity).
- Rule (`internal/app/hostnames.go`, pure): inside an app every service keeps its bare name (009); across the place it claims
  `<app>-<service>`, and the app's only service with ports (or, with none, its only service) also claims `<app>` (`ClaimedNames`, `HostAppName`, `HostPlace`). A name
  two services of the place claim resolves to neither; an app's own bare names win in its own copies. `app.Addresses(a, others)` says
  per service its ports, the names others reach it at, its own name (multi-service apps) and the conflicts.
- Job (`internal/nomadjob/names.go`): every service has its internal registration `<id>-<service>-internal` (since task vdq2, GitHub #51, a port-less one too: address only, port 0, lab-checked) with the tags
  `caravana-place=<project>/<environment>` and `caravana-name=<name>` per claim (canary tags are the same plus the canary tag); a name
  over 63 characters is cut and ends with 8 hex of its SHA-256. Every group of every app (workers too) and every schedule run gets the
  names sidecar, last of its tasks (`caravana-names` in the group of a service called `names`). Its template writes the own bare names,
  then reads `nomadServices` twice with `scratch` (mark each claimed name, `""` when claimed twice; write the names whose mark is their
  registration, except own bare names), so other apps appear and leave live and `Translate` stays pure. 16 MB and 20 MHz per group.
  Since task zk3k the app's job reads its own names from the Nomad Variable `nomad/jobs/<app>` (`nomadjob.NamesVariablePath`, one
  item per service: bare name = internal registration, guarded by `nomadVarExists`, lab-checked), so the template is the
  same whatever services the app has and adding or removing one replaces no other group (only the edges of the `<app>` rule move that
  claim). Removing a service would still replace the app's groups with a volume, by Nomad: for a
  single-writer host volume its scheduler (`feasible.go`, `hostVolumeIsAvailable`) treats the volume as unavailable while a copy on the
  node belongs to a group the new job no longer has, so the in-place update fails its fit check (plan diff None, create/destroy; lab,
  observed). So since task 423s `Register` keeps a removed group in the job at count 0 for one deploy (`keepRemovedGroups`: a copy
  of the live group with its marker, no canaries, left out of `Markers`; the next deploy drops it, a live group at count 0 is
  never kept and counts as absent for the markers and `JobOwnNames`); an export of that deployment lacks the count-0 group; `deploy-one-service` part 7 checks db's task untouched on removal
  and the group dropped a deploy later (lab, 2026-11-29, 786 s). `deploy.Register` writes it before the job (`ensureNamesVariable`: the new app's names plus the live
  job's, so a reverted rollout still finds a removed service; dropped at the next deploy), `DeleteAppJobs` deletes it, the export
  header names it. A schedule run can't read the app's variable and keeps the names in its template (`ownInTemplate`). Own names
  are marked in `scratch` (`own:<name>`), so a service that is down still keeps another app's claim on its name out.
- API and console: `getApp` and `getEnvironmentApp` answer `addresses` (`ServiceAddress`: `service`, `ports`, `names`, `ownName`,
  `conflicts`), from `Service.AppAddresses` (the place's defined apps that aren't stopped). Configure › Overview, the Running tab and a
  template's installed notice draw "Other apps in <place> reach it at `postgres:5432`" (`internal/ui/addresses.go`, `addr-lines`).
- Gate step `names-across-apps` (`gate_names_test.go`: Postgres alone, a worker without ports reaching `postgres` and
  `postgres-postgres` with `pg_isready`, again after the copy moves, staging resolving neither, a rival claiming `postgres-postgres`)
  passed in the lab on 2026-11-28 (89 s), with `compose-app`, `service-dns` and `schedules`. Apps get it at their next deploy.
