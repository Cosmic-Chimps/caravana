# 008 Secrets (branch `008-secrets`)

Feature 008 is implemented on branch `008-secrets`: each service has `secrets`
(`{name, value?}`; no value means keep the current one), values are write-only and live only in
Nomad Variables at `nomad/jobs/<app>/<service>`, which only that service's tasks can read, and
the stored app, responses, logs and the Nomad job hold names only. `internal/secrets` is the
seam (`Provider`, `Sets`, `Build`, `ErrUnavailable`; `secretstest` has the in-memory store and
the shared contract suite `TestProvider`); the Nomad store is `deploy.Variables`. A deploy
replaces the sets just before `Register`; the replaced sets are kept at
`nomad/jobs/<app>/caravana/previous`, owned by the deployment, and once it ends they are
dropped (healthy) or put back (failed, reverted), also across restarts; a service that had no
values before keeps the failed deploy's values, so a failed first deploy can be deployed again. The task's env
template is `noop`, so values reach copies only through a rollout. Configure has a Secrets
section (set, remove, each a deploy); the API is `deployApp` with `secrets`
(`api/openapi.yaml` 0.6.0, new code `secret_store_unavailable`). The scoped policy gained
`variables` on `nomad/jobs/*` (run `host.sh up` on an existing host), and the gate has a step
`secrets-render`.
