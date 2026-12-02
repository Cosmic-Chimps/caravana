# 059 Configure sections (branch `alta/hushed-mica-zmp3`)

Feature 059 (`specs/059-configure-sections`, CodeAlta task `4mvb`, worktree branch `alta/hushed-mica-zmp3`, phases A to C): Configure is six
sections, one concern per page and one deploy per change. `plan.md` D1–D9 are the decisions; the contract is `contracts/configure-sections.md`
(drafted from the maintainer's mockup, 2026-11-26). Console only: no migration, no new module, no Nomad policy change, **no API change**
(`openapi.yaml` stays 0.65.0: `deployApp` and `deployCompose` already set health and backup).
- Sections and addresses: Overview `/apps/{id}/configure` (read-only panels, Delete app last and without the danger edge), Source
  `/configure/source`, Services `/configure/services`, Variables & secrets `/apps/{id}/variables`, Domains `/apps/{id}/domains`, Integrations
  `/configure/integrations` (webhook, deploy token, export). The first three and Integrations are new GET routes (view level in `consoleAccess`
  and the parity table); every POST keeps its route and draws or redirects to the section that holds its form. The frame is `.cv-cfg` with a nav
  that reuses Settings' `cv-snav` items under the modifier `cv-snav-inpage` (`configNavOf`, counts on Services, Variables and Domains).
  `internal/ui/configsections.go` has the nav and Overview.
- D2: `POST /apps/{id}/configure` serves both the Source image form and the Services form. `parseEditForm` reads a service when the post carries
  `svc.<name>.form` (or its image, for a form drawn before) and each field only when the post has it, so one section never resets what another owns.
- D3: the Compose form of an app that exists (Source of a kept-file app, and `/apps/{id}/compose`) holds only the file, Preview, "Against the app
  today" and Deploy, with "Secrets, domains, health checks and backups stay as they are." `composeDraft.keepAll(rec)` makes the draft from the stored
  record: secrets by name (references and templates too), domains, identities, published ports, placement, scaling, disconnect and, new, `keepHealth`
  and `keepBackup` (the kept overlay as written, else the services'); a service the new file drops loses them and `composeChanges` says so. New app ›
  Compose keeps its full form. D4 (task gqbf, 2026-11-26): a kept-file app's Copies, Memory and Ceiling are inputs on Services, written into the file's
  text by the pure `compose.SetResources` (an existing scalar rewritten in its quoting, a missing key added as the service's first key at its
  siblings' indentation, comments and CRLF kept; a value stated twice, which Compose allows only when equal (`scale` and `deploy.replicas`,
  `mem_limit`/`mem_reservation` and `deploy.resources.*.memory`), is rewritten in both places, and a missing one is added as deploy.replicas,
  mem_reservation or mem_limit; the result must translate (tests); aliases, anchors, merge keys, tags, variables and flow mappings to add into are an `*compose.EditError` with the path).
  `compose.CheckResources` decides per service: a file it refuses keeps "Set in the Compose file." with the reason; CPU stays the file's; memory
  emptied back to the default is refused (`service.DefaultInFileError`, "Memory can't go back to the default from here…"). Placement and scaling still read "Set in the Compose overlay".
- D5: `Service.SetServiceIf(ctx, appID, service, ServiceSettings{Health, Size}, cond, trigger)` writes a service's health check into a kept file's
  overlay and its changed copies and memory into the file's text (or both onto the service) and deploys once with the revision as the condition;
  `POST /apps/{id}/services/{service}/settings` (`saveKeptService`, `keptservice.go`) is Services' form for a kept-file app. D6: `Service.ChangeBackupPolicy` and `POST /apps/{id}/backups/policy/change` add "Change the policy…" (engine, SQLite file, schedule, keep) to
  the Backups tab; the restore schedule, destination and copies stay. `compose.Overlay.Empty` is the one "sets nothing" test (`withDomains` had its
  own and dropped an overlay that held only identities, publish, placement, scale or disconnect when its last domain went).
- Tests: `internal/ui` (`configsections_test.go`, `keptservice_test.go`, `backupchange_test.go`), `service` (`serviceedit_test.go`,
  `backuppolicy_test.go`) and the two default-deny walks. The lab steps that read Configure were pointed at the section that now holds their form
  (`console-edit` reads Source and Services, `console-compose` and `console-compose-file-edit` deploy a file with no per-service inputs and check
  the health check and secret survive through the API, `console-create-only` defines on Source, `console-placement` and `console-space` use
  Services and Source); the whole `TestConsoleLab` passed on 2026-11-26 (37 min, after `console-project-page` learned the Previews and Requests sidebar items 049 and 047 added). The designer's
  review, the impeccable critique and the last look were done the same day at 1440 and 390 px in both themes (contract §9: findings,
  rulings, and two points left to the maintainer, D4 and "Also set"). Not in 059: copies and size as inputs for a kept-file app, a Compose-file editor for them.
