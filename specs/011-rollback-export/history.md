# 011 Rollback and export (branch `011-rollback-export`)

Feature 011 is
implemented on branch `011-rollback-export`: every deployment records the app definition it
deployed (`deployments.definition`, secret values left out, migration `0006_rollback.sql`) and
its `source` for a redeploy. `Service.RedeployVersion` deploys a past healthy deployment again:
`Deployer.CheckDigests` (a registry `HEAD` per pinned digest, `registry.Client.Exists`) refuses a
deleted image first, then the normal deploy runs with those digests pinned (no tag lookup), and
the definition becomes the stored app. Any deploy that drops a secret warns that its value is
deleted. Export is `nomadjob.HCL`, a small pure writer for the fields `Translate` sets (golden
`*.golden.nomad.hcl`; a reflection test fails naming any field it doesn't write), behind a
header naming what the job needs (Traefik, host volumes, secret variable paths); there is no HCL
module. API 0.9.0: `redeployDeployment`, `exportApp`, `exportDeployment` (`text/plain`
downloads), `Deployment.source`/`definitionRecorded`, codes `deployment_not_healthy`,
`definition_not_recorded`, `no_live_deployment`. Console: each history entry offers "Redeploy
this version" and "Export jobspec"; Configure has Export. The gate has a step `rollback-export`,
and `exportMatchesLive` parses an export with Nomad and plans it against the live job (diff
`None`) for whoami, the secrets app and the compose app. Stored times now keep nine fraction
digits so they sort as text.
