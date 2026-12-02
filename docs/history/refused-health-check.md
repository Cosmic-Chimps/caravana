# A refused health check (branch `alta/clever-jasmine-25tx`)

A refused health check (CodeAlta task `9n8q`, worktree branch `alta/clever-jasmine-25tx`): an app that listens only on
127.0.0.1 (a dev server) refuses its check, which reaches the copy's address. API 0.73.0, no migration, module or policy change.
- Nomad purges a copy's check results at `PreKill`, and a rollout failing on its checks stops the copies at once, so
  `awaitRollout` reads them while the rollout goes (`refusedWatch`, at most every 10 s, `deploy.RefusedChecks`: copies of the
  version whose service task is running; a failing check whose output has Go's `connect: connection refused`). A failed or
  reverted rollout's error then gets `service.RefusedHint` per such service ("The app refused connections on port N: …",
  the container port of `app.Service.HealthPort`, "The service web" in a multi-service app). The one wording is
  `RefusedHintParts` (values mono); the console cuts the hints back off a stored error (`CutRefusedHints`, by the recorded
  definition) and draws them on their own line after "Nomad said:", and the Previews line leaves them out. The hint names start
  flags (`vite --host`, `next dev -H`, `flask run --host`) before `HOST=0.0.0.0`: none of those dev servers reads `HOST`.
- `deploy.Copy.Refused`: `settle` also reads the checks of an unhealthy copy (its status stays). The Running tab marks it
  "refused connections" and draws the hints under the table; the API's `Copy.refusedConnections`. No exec into the copy to
  confirm a listener on 127.0.0.1: the copy is being stopped when it would matter, and images rarely have `ss`.
