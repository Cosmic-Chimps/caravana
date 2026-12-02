# 009 Compose translator (branch `009-compose-translator`)

Feature 009 is implemented on branch `009-compose-translator` (stacked on 008):
`POST /v1/apps/{id}/compose` deploys an app from a Compose file plus a JSON overlay (per service:
domains, health, secrets) and `POST /v1/apps/{id}/compose/preview` shows the app it becomes
(`api/openapi.yaml` 0.7.0). `internal/compose` is the only importer of `compose-go` and is pure:
it loads from bytes with no disk and no OS environment, variables only take the file's defaults,
and an allowlist of Compose attribute paths (`fields.go`) decides what is honored, warned
(`depends_on`, a `healthcheck` command, published ports, ...) or refused, naming the path
(`services.web.build`). Two capabilities came with it for every input: services of a
multi-service app reach each other by name (each group gets a `names` prestart sidecar, busybox
pinned by digest via `CARAVANA_NAMES_IMAGE`, that rewrites the group's `/etc/hosts` from the
`<app>-<service>-internal` alloc-address registrations, skipping canaries), and `Service.Volumes`
become Nomad dynamic host volumes `<app>_<volume>` (`mkdir` plugin), created by
`deploy.EnsureVolumes` before register and deleted with the app; a group with a volume runs one
copy and deploys stop-then-start. The scoped policy gained `host-volume-create/-delete` and
`host_volume "*"` write with `"traefik-acme"` deny (Nomad allows no `_` in these names), and the
gate has a step `compose-app`.
