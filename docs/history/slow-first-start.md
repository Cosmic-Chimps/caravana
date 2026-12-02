# A slow first start (branch `alta/cheery-centauri-shtf`)

A slow first start (CodeAlta task `9x9j`, GitHub #53, worktree branch `alta/cheery-centauri-shtf`): a service's health check may set
`startPeriod` (`app.HealthCheck.StartPeriod`, `omitzero`, 30 s to 30 min, 0 is `app.DefaultStartPeriod` = 3 min; refused at
`services[i].health.startPeriod`). Only such a service's task group gets its own `update` block's `healthy_deadline` (the start period)
and `progress_deadline` (the longer of 10 min and the start period plus 5 min); every other group is unchanged, so no spec hash moved
(Nomad merges the group's block over the job's; lab, 2026-12-02, `/v1/validate/job` and a plan of the `start-period` golden). A copy
outside a rollout is `starting` for its group's healthy deadline (`deploy.groupChecks`). Compose's `healthcheck.start_period` above
3 min sets it (above 30 min refused at that path), the overlay's `health.startPeriod` wins, Configure › Services has "Start-up time" in minutes (whole
minutes). API 0.82.0. The troubleshooting guide says what a failed first deploy looks like
and that a revert never undoes a migration.
