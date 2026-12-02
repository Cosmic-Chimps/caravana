# 012 One-command install (branch `012-one-command-install`)

Feature 012 is implemented on branch `012-one-command-install`:
`deploy/install/install.sh` turns a fresh Ubuntu 24.04 VM into a Caravana host (preflight that
refuses before changing anything; Docker, Nomad with ACLs and CNI at the lab's pins with
checksums; `caravana0`, ufw, Traefik with one static route, the console domain to
`127.0.0.1:7070`; Caravana under systemd from `/opt/caravana/<version>` via the `current` link,
`CARAVANA_TRUSTED_PROXIES=127.0.0.1,::1`; the admin via `/dev/tty`). Rerunning it upgrades (the
data is copied first and put back with the old binary if the new one fails health); an older
version is refused; `--uninstall [--purge]` keeps Nomad, Traefik and the apps. The host files
live in `deploy/install/` and ship in each release, which `tools/release.sh build` makes
(tarballs per arch, `install.sh` with its version, `SHA256SUMS`) and `.github/workflows/release.yml`
publishes on a `v*` tag. Builds carry a version (`caravana version`, `/v1/health` answers it,
`api/openapi.yaml` 0.9.1). On a host: `sudo caravana admin …`, `sudo caravana-nomad …`.
`deploy/vm/host.sh up` builds a dev release and runs the installer over SSH (`setup.sh` is gone),
and `prove` goes through the public console domain. `deploy/dev/install-test.sh` runs every
installer path on a throwaway Lima VM. The Phase 2 gate passed on 2026-10-11: Hollo (two services,
Postgres on a volume, backed up to R2 and restored) on a netcup VPS installed from release `v0.1.0`.
`deploy/examples/hollo/` holds its files and a runbook.
