<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/lockup-dark.svg">
    <img src="docs/brand/lockup-light.svg" alt="caravana" height="40">
  </picture>
</h1>

A self-hosted PaaS on HashiCorp Nomad: bring an image or a Compose file and get an app with
HTTPS, health-checked deploys you can roll back, secrets, volumes and database backups. It starts
on one small VM. See [docs/vision.md](docs/vision.md) for where it's going.

## Install

On a fresh VM running Ubuntu 24.04 or 26.04 LTS, or Debian 12 or 13 (amd64 or arm64, 2 GB of
memory, ports 22, 80 and 443 open), with a domain pointing at it:

```bash
curl -fsSL https://github.com/Cosmic-Chimps/caravana/releases/latest/download/install.sh |
  sudo bash -s -- --email you@example.com --domain caravana.example.com
```

It installs Docker, Nomad (ACLs on), Traefik (Let's Encrypt) and Caravana. It asks for the admin's
password and ends with the console's address. Running it again upgrades. `--uninstall` removes
Caravana and leaves your apps running. Details: [deploy/install/README.md](deploy/install/README.md).

## Use

The documentation is at **<https://cosmic-chimps.github.io/caravana/>**: install, a first app, every way
to deploy, and running the host. Its sources are the Markdown in [docs/](docs/guide/index.md).

Sign in to the console to create apps, deploy, follow rollouts, read logs, set secrets and
back up databases. Everything the console does is also in the HTTP API
([api/openapi.yaml](api/openapi.yaml)), with API tokens made under Settings. Coding agents can
read and act on an installation through `caravana mcp`: [docs/mcp.md](docs/mcp.md). A .NET Aspire
AppHost deploys with `aspire deploy`, as one app or as one app per resource:
[docs/guide/deploy/aspire.md](docs/guide/deploy/aspire.md).

## Develop

Go 1.27+, no CGO. The Nomad lab runs in a Lima VM (`deploy/dev/lab.sh up`). The commands and
the index of features are in [CLAUDE.md](CLAUDE.md), each feature's story is in its
`specs/*/history.md`, and the rules every change follows are in
[.specify/memory/constitution.md](.specify/memory/constitution.md). To contribute, read
[CONTRIBUTING.md](CONTRIBUTING.md) first: contributions are made under its agreement.

## License and name

Caravana is © Cosmic Chimps S.L., licensed under the [GNU AGPL v3](LICENSE). "Caravana" and its
logo identify the official project: forks are welcome under the AGPL, under another name.
