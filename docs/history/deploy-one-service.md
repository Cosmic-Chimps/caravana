# Deploys replace only what changed (branch `alta/rousing-wagtail-httj`)

Deploys replace only what changed (CodeAlta task `sg56`, worktree branch `alta/rousing-wagtail-httj`): saving one service of an
app no longer restarts the others. Migration 0052, API 0.74.0, no new module, no policy change; the constitution (III) says it.
- Nomad compares a task's combined meta (job, group and task), so the job meta `caravana.deployment` made every deploy a
  destructive update of every group. The job's meta keeps only `caravana.app`; each task group has `caravana.deployment`
  (`nomadjob.MetaDeployment`: the deployment that last replaced it) and `caravana.spec` (`MetaSpec`: the first 16 hex digits
  of the SHA-256 of the group as JSON, leaving out its count, its canary count and its meta, so a scale step or a deploy at the
  current count doesn't move it; `specHash` returns "" if it can't marshal, which counts as changed). `Translate` stays pure and puts
  the deployment's own ID on every group; `nomadjob.WithMarkers` sets the others.
- `deploy.Register(ctx, a, dep, owns, private, changed)`: a group keeps the live group's marker when its spec hash is the live
  group's and the service isn't in `changed` (the services whose secret values differ from the store's, from
  `service.buildSecrets`; Refresh secrets, 037 references and 053 templates all go through `deployRecorded`). It rolls every group
  (forced) when there is no live job, it is stopped, or its version isn't Stable and has no rollout going (a failed or reverted one),
  and a live group without a spec hash (a job from before) counts as changed. Registry credentials (017) never roll a group.
  `Registered` has `Markers` and `Unchanged`.
- Nomad makes no version for an identical job and answers the live job's `ModifyIndex` (`nomad/job_endpoint.go`), so
  `versionAfterRegister` finds the version whose `JobModifyIndex` is the answer and, when none has it, records the deployment against the live version (`Unchanged`): it follows that
  version and ends healthy at once when the version is Stable (`RolloutOutcome`'s fallback). Constitution III's "the same payload
  twice changes nothing" is true again; Restart (020.5) is how to restart copies.
- Ownership, purge and the revert read every marker (`jobMarkers`); `FindVersion` finds the oldest version carrying a deployment's
  marker. The deployment records the markers it registered (`deployments.markers`, `DeploymentRecord.Replaced()`), so an export
  of it plans with no diff (`Export(..., markers)`), and the API has `Deployment.replacedServices` (absent while unknown, `[]` when
  nothing changed; `omitzero`, since the encoder drops an `omitempty` empty list). A count change on a service that doesn't scale
  adds a spread block from two copies on, so that group still rolls once.
- Console (the designer's rulings, 2026-11-29): a history entry says "Replaced the copies of weblate; the copies of postgres and
  valkey kept running." or "No copy was replaced: the copies already running match this version. Restart restarts them." (never
  "nothing changed": a count-only change replaces none either), in `cv-deploy-note` (sans 13px, fg-2) right after the entry's
  sentence (`internal/ui/replaced.go`), and a deploy that replaced nothing shows "none replaced" as its Roll out stage.
  Configure's "are left as they are" is now true.
- The fake Nomad (`deploytest`) makes no version for an identical register, marks a version Stable when a successful rollout is
  read (`SetStable`) and counts versions (`Versions`). The first deploy of each app after upgrading still replaces every group once.
- Lab: the gate step `deploy-one-service` (`gate_deploy_one_test.go`: db with a volume, cache, web with a secret; a changed health
  check and a changed secret replace only web, a repeat makes no version, a failing web reverts alone, a restart of Caravana
  mid-rollout still ends healthy) and the changed `same-payload`, `broken-reverts` and `webhook-redeploy` (the webhook's deploy of the
  same images during the first rollout now follows that version, or supersedes it when Nomad hadn't started the rollout yet) passed in
  the lab on 2026-11-29 (22 min with `deploy`, `webhook-unchanged`, `missing-tag` and `rollback-export`; `deploy-one-service` 689 s).
  Its part 6 (cache 1 → 3 → 2 copies: the version that only lowered a count ends Stable, as Nomad's reconciler makes a deployment
  for in-place updates, and a later change to web replaces web alone) passed the same day (`deploy-one-service` 730 s, with
  `app-actions`, `secret-references`, `deploy-from-ci`, `previews` and `placement`), and the whole `TestConsoleLab` passed (48 steps,
  36 min). A running deployment no version carries follows the live version when the live job is Stable and every marker names an
  earlier deployment of the app (`service.unchangedVersion`, `deploy.Live`); a deploy that replaced no copy draws no Monitoring marker.
