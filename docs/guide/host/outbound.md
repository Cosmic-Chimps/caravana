# Where Caravana connects

Every address Caravana, its helper jobs and Traefik connect to on their own, why, when, and how to turn each off or
point it somewhere else. Use it to write a firewall's allow list, or to run Caravana on a network that reaches only
some of the internet.

Your apps' own traffic is not here: what an app connects to is the app's business. Connections that come in (the
console, webhooks, the domains Traefik serves, the servers of a cluster joining) are not here either.

## At a glance

| Destination | Who connects | When | To turn it off or move it |
| --- | --- | --- | --- |
| [Image registries](#image-registries) | Caravana, then Docker on each server | Each deploy, each image check | Deploy images pinned by digest; use your own registry |
| [GitHub, for releases](#github-for-releases) | Caravana, the updater | Once a day; when you update | Turn the release check off; update by hand |
| [The template catalog](#the-template-catalog) | Caravana | Once a day | Turn the catalog check off |
| [The certificate issuer](#the-certificate-issuer) | Traefik | When a domain needs a certificate, and to renew it | Choose another issuer, upload certificates, or install with `--acme none` |
| [DNS resolvers](#dns-resolvers) | Caravana | Each domain check | `CARAVANA_DNS_RESOLVERS` |
| [Backup destinations](#backup-destinations) | Backup jobs on your servers | Each backup, copy and restore | Back up to a destination you run |
| [Secret providers](#secret-providers) | Caravana | Each deploy, rollback and refresh that uses one, and Test | Don't add one |
| [DNS providers](#dns-providers) | Caravana | When a domain is added or removed | Don't connect a zone |
| [Notification channels](#notification-channels) | Caravana | Each message | Pause or remove the channel |
| [The image scanner's database](#the-image-scanners-database) | The scanner job | Each day while it is installed | Set a mirror, or don't install it |
| [Git hosts](#git-hosts) | Build jobs | Each build | Build in CI instead |

## Image registries

On every deploy, Caravana asks each service's registry which digest its tag points to, and deploys that digest. An
image already pinned by digest (`repository@sha256:…`) is used as it is: Caravana asks its registry nothing. Without a
registry host in its name, an image comes from Docker Hub (`registry-1.docker.io`, which sends logins to
`auth.docker.io`).

The same registries are asked when:

- you press **Test** on a registry in **Settings › Registries**;
- the [image checks](../operate/image-updates.md) look for a newer image, once a day in the scanner's daily pass and when
  you press **Check for newer images**;
- a build pushes the image it made (see [Git hosts](#git-hosts)).

Then Docker, on the server a copy runs on, pulls the image from the same registry, unless it already has it. Caravana's
own helper images are pulled the same way, each pinned by digest, from Docker Hub (`busybox`, `rclone/rclone`,
`alpine/sqlite`, `alpine/git`, `moby/buildkit`, `anchore/grype`) and from GitHub's registry
(`ghcr.io/cosmic-chimps/caravana-static`). Traefik's image comes from Docker Hub too.

To keep to registries you choose, deploy images from a registry you run, and replace each helper image with your own
copy: [Helper images](../reference/settings.md#helper-images) has a setting for each.

## GitHub, for releases

- **The release check.** About a minute after it starts and then once a day, Caravana asks
  `api.github.com` for Caravana's latest release. When there is a new one, it reads that release's `install.sh` from
  `github.com` (release assets) and its Traefik job from `raw.githubusercontent.com`, to say which Nomad and Traefik
  it brings. The requests carry Caravana's user agent and nothing about your server. Turn the check off on **Operator ›
  Updates**, with **Check GitHub for new releases once a day**: then no request is made. See
  [Upgrade](upgrade.md).
- **Updates.** When you update from the console, or the automatic patch updates run, the server's updater downloads
  the release from `github.com/Cosmic-Chimps/caravana/releases/download` and checks its signature. With
  [updates only by hand](upgrade.md#updates-only-by-hand) nothing is downloaded until you run the installer, which
  downloads from the same place.
- **The installer** also downloads Nomad from `releases.hashicorp.com` and the CNI plugins from `github.com`, installs
  packages with `apt` from your system's own repositories, and, without `--address`, asks
  `checkip.amazonaws.com` for the server's public address.

`CARAVANA_RELEASE_URL` replaces the address of the release check's first request. It is meant for development and tests:
see [Settings](../reference/settings.md#for-development-and-tests).

## The template catalog

About a minute after it starts and then once a day, Caravana asks the release page of the templates repository
(`github.com/Cosmic-Chimps/caravana-templates`) for a checksum file, and downloads the catalog when it changed. Turn it
off on the templates page with **Stop checking for new templates**: Caravana then makes no request about templates and
keeps the catalog it has (the one built in, at first). See [Templates](../deploy/templates.md#keeping-the-catalog-up-to-date).

`CARAVANA_TEMPLATES_URL` replaces the address, for development and tests.

## The certificate issuer

Traefik asks the ACME issuer for a certificate when a domain needs one and renews it before it ends: Let's Encrypt
(`acme-v02.api.letsencrypt.org`, or its staging server) unless you chose another issuer. The issuer, in turn, connects
to your server on port 80 to check the domain is yours.

Choose another issuer, or upload your own certificates, in **Settings › Certificates**: see
[Certificates](../../certificates.md). An installation made with `--acme none` asks no issuer, and Traefik serves its
own certificate.

## DNS resolvers

The domain checks (the DNS and certificate facts of an app's domains, checked regularly and when you press **Check
again**, and the checks of **Operator › Console address**) ask the server's own system resolver and, to avoid a stale answer in its cache, two public resolvers directly:
`1.1.1.1` and `8.8.8.8`, on port 53 over UDP (and TCP for long answers). Each has 2 seconds.

`CARAVANA_DNS_RESOLVERS` (or `-dns-resolvers`) changes which resolvers the checks ask besides the system one:

| Value | The checks ask |
| --- | --- |
| empty (the default) | The system resolver, `1.1.1.1` and `8.8.8.8`. |
| `system` | The system resolver only: nothing but what the server's own DNS configuration names. |
| A comma list, such as `10.0.0.53,10.0.0.54:5353` | The system resolver and those. Each is an IP address, with a port when it isn't 53. An IPv6 address with a port is written in brackets: `[2001:db8::53]:53`. |

A value that is not one of these stops Caravana at start with an error that names the setting. The installer doesn't
write this setting, and rewrites `caravana.env` every time it runs, so put it in a second environment file that a
systemd drop-in adds (see [On an installed host](../reference/settings.md#on-an-installed-host)). Once, add the drop-in:

```ini
# sudo systemctl edit caravana
[Service]
EnvironmentFile=/etc/caravana/extra.env
```

Then write the setting in `/etc/caravana/extra.env`:

```text
CARAVANA_DNS_RESOLVERS=system
```

and run `sudo systemctl restart caravana`. With only the system resolver, a check answers what your server sees, which
can be a cached or an internal answer; a domain whose resolvers don't answer at all shows **couldn't check**.

## Backup destinations

Backups, copies of backups and restores run as jobs on your servers, and connect to the S3 address of the destination
they use. Caravana's own backup goes to a destination too. The destinations are yours: add, change or remove them in
**Settings › Backup storage**. See [Backup destinations](../../backup-destinations.md) and
[Backing up Caravana](../../self-backup.md).

## Secret providers

With a secret provider, Caravana reads the secrets apps use from its address (the **Bella URL** you gave it) when
you press **Test**, and on each deploy, rollback and **Refresh secrets** of an app that uses one. Without a provider nothing is asked. See [Secrets from
a secret provider](../../secret-providers.md).

## DNS providers

With a zone connected in **Settings › DNS providers**, Caravana calls Cloudflare's API (`api.cloudflare.com`) to make
and remove the records of the domains you add and remove. Without one nothing is asked. See [DNS records made for
you](../../dns-providers.md).

## Notification channels

Each message goes from Caravana to the channel's own address: the URL you entered (ntfy, Slack, Discord, Microsoft
Teams, Mattermost, a webhook), the server you entered (Gotify, your mail server), `api.telegram.org` for Telegram
unless you gave your own **Bot API server**, and `api.pushover.net` for Pushover, which has no other address. A paused
or removed channel is sent nothing. See [Notifications](../operate/notifications.md).

## The image scanner's database

While the image scanner is installed, its job downloads Grype's vulnerability database each day from Anchore's
listing (`grype.anchore.io`), or from your mirror: set **Database address** on **Operator › Security**. It reads the
images it scans from their own registries. Without the scanner nothing is downloaded. See [Image
scanning](../../image-scanning.md#what-is-sent-and-where).

## Git hosts

An app that builds from a Git repository clones it from the repository's host (over HTTPS, or over SSH for
`ssh://` and `git@host:path` addresses) in a build job, on each build. The build reads the base images its Dockerfile
names from their registries, and pushes the image it made to yours. Apps whose image CI builds don't need this. See
[Building from a Git repository](../../building-from-git.md).

## Next

- [Settings](../reference/settings.md)
- [Troubleshooting](troubleshooting.md)
