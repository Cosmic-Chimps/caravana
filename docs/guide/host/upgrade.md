# Keeping Caravana and the host up to date

Three things get old: Caravana, the host's operating system, and the pieces Caravana installs for you (Nomad and Traefik). Caravana updates itself and those two pieces when you ask. The operating system is yours to update: Caravana reads its state and tells you, but never applies anything to it.

Every release is signed, and nothing is installed unless the signature checks: see [Signed releases](#signed-releases). If you want Caravana updated only by someone with root on the server, never from the console, see [Updates only by hand](#updates-only-by-hand).

## The Updates page

Switch to the Operator view and open **Updates** (`/ops/updates`). The page says what is waiting for Caravana and for the server's OS.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/ops-updates-dark.png">
  <img alt="Operator, Updates: a new Caravana release available with an Update button, the server's waiting OS updates, and the settings for checking releases." src="../../images/ops-updates-light.png" width="760">
</picture>

Under **Available** you will see, when they apply:

- **caravana**: a newer release (`0.16.0 → 0.17.0`), when it was released, its notes (a link to the release on GitHub) and, if the release changes them, the Nomad and Traefik versions it installs ("Updates Nomad 2.0.7 → 2.1.0 and Traefik 3.7.13 → 3.8.0."). The button is **Update to X…**.
- **The OS's updates**: how many updates are waiting and how many are security updates. The package names are shown only after you choose **Check package names**, and only on a host that is Ubuntu with its `pro` tool; otherwise the page says plainly that names need it.
- **Reboot**: a reboot is needed (a new kernel is installed but an older one runs, or packages were updated that need one).

Under **How to apply** the page lists, in order, the commands to run on the server over SSH: `sudo apt update && sudo apt upgrade` for the OS, Caravana's installer command, and `sudo reboot` if one is needed. Beneath them it says: "caravana updates only itself from here. The OS's updates and the reboot stay on the server."

The same facts also appear on the needs-you list on the Apps home: **N updates are waiting, M of them security updates** and **This server needs a reboot…**, and are sent to your [notification channels](../operate/notifications.md). Security updates appear at once when the host's automatic updates are off, and otherwise after they have waited 24 hours. See [Monitoring and the needs-you list](../operate/monitoring.md).

**How this server updates** has the settings:

- **Check GitHub for new releases once a day**: on by default. Only the release and its files are fetched; nothing is sent about this server. Turn it off and Caravana makes no request at all; **Check now** asks once.
- **Install patch releases by themselves**, **at** an hour (UTC): see below.
- The host's own automatic updates and automatic reboot (unattended-upgrades) are shown read-only: "Set on the server, in unattended-upgrades."

**Past updates** lists what happened and when, in UTC.

When a new Caravana release comes out, every notification channel that isn't paused gets one message about it.

## Update from the console

Caravana can update itself without ever getting root.

1. On **Updates**, choose **Update to X…** on the caravana row. A page says what will happen: the console stops for about a minute while the new version starts, your apps keep running and answering, and which of Nomad and Traefik change. Choose **Update to X** to confirm.
2. The console writes a small request (a version and nothing else). A root-owned timer on the server, `caravana-update.timer`, looks for it every minute and starts the updater.
3. The updater, which runs as root, checks the request is plain and valid, refuses any version that isn't newer than the one running, and downloads that release's `SHA256SUMS`, its signature `SHA256SUMS.sig`, `install.sh` and tarball. It refuses to continue unless `SHA256SUMS` is signed by Caravana's release key and the installer and the tarball match the checksums (see [Signed releases](#signed-releases)). Then it runs that installer.
4. The installer copies Caravana's data aside, installs the new version, and waits up to a minute for it to answer its health check. If it doesn't, the installer puts the previous version and its data back.
5. A panel on the page follows the run: updated, rolled back, failed or refused. You can reload the page while Caravana restarts; it picks the run up again.

If a command is running in a copy when the update starts, for a schedule's run or a **Run a command**, Caravana stops it and records how it ended before it stops itself. The running version can then take up to about 130 seconds to stop, and the console is away that much longer. The schedule's run fails with "The run ended when Caravana stopped.": see [When Caravana stops or restarts](../operate/schedules.md#when-caravana-stops-or-restarts).

When a release changes the image that serves [static sites](../deploy/static-sites.md#the-image-that-serves-it), Caravana redeploys each running site on it by itself a minute after the new version starts. Those deploys show in each site's history as *by Caravana*; the sites keep serving while they roll.

A rolled-back, failed, refused or lost update puts an item on the needs-you list and sends a notification, and it stays there until a later update succeeds. The updater's status and the installer's output are kept on the server, readable only by root:

```bash
sudo cat /var/lib/caravana-update/status
sudo less /var/lib/caravana-update/logs/<id>.log
journalctl -u caravana-update
```

A host installed before the updater existed doesn't have it. The row then says to run the installer of that version once on the server, which adds the updater; later updates can start from the console.

### Automatic patch updates

Turn on **Install patch releases by themselves** and choose an hour. At that hour (UTC) Caravana asks for the newest patch release of the version it runs (for example `0.17.1` when `0.17.0` runs), the same way as a button press, and never a version that already had a run. Minor and major releases always wait for you. It is off by default.

On a server whose [updates are only by hand](#updates-only-by-hand), the box and the hour are disabled and nothing is installed by itself.

## Or rerun the installer

The installer is the same command you installed with, run again as root over SSH. The Updates page shows the exact command for the new release:

```bash
curl -fsSL https://github.com/Cosmic-Chimps/caravana/releases/download/vX.Y.Z/install.sh | sudo bash
```

- Give no options: it reuses the ones you gave the first time. Options given on a later run replace the recorded ones, for example a new `--domain`.
- A newer version replaces Caravana in place and keeps the data, the people and tokens, the certificates and every running app. Apps don't stop: Nomad runs them, not Caravana.
- If the new version doesn't answer its health check within a minute, the installer puts the previous version back, with its data as it was, and exits with an error.
- The same version changes nothing. An **older** version is refused.
- To see which version runs: `sudo caravana version`.

### When the installer needs to run

Updating from the console runs the installer for you, so it also brings the host's own pieces up to date. When you update by hand, or a release note says **Upgrade**, run it. Some releases add a host piece or a permission that only the installer can apply: for example, a new permission for Caravana's Nomad token, a new setting in Traefik's job (Traefik then restarts once, for a few seconds without HTTP) or the Nomad configuration for a new feature. Until you run it, the console shows a clear message (for instance that Nomad refused something and to run the installer again), and everything else keeps working. Read the **Upgrade** part of each release in [Release notes](../../../CHANGELOG.md) before updating.

## Apps that ran before hardened containers

A new app's services run with eight Linux capabilities, no new privileges and a process limit. An upgrade does not
change the apps you already run: each keeps Docker's defaults, also after its next deploy, until someone who
maintains it chooses **Turn on hardening** on its **Configure › Services** page. The deploy after that replaces every
service of the app, and a service that then fails its health check is reverted like any failed deploy. See
[Apps from before hardening](../configure/security.md#apps-from-before-hardening).

One thing does change by itself. Caravana's own small tasks beside your services now run with fewer rights, so the
first deploy of each app after the upgrade replaces the copies of the services that have such a task, which is most
of them, once. The apps' own containers run as before.

## Updates only by hand

By default an owner can start an update from the console. If you would rather have Caravana updated only by someone with root on the server, give the installer `--manual-updates`:

```bash
curl -fsSL https://github.com/Cosmic-Chimps/caravana/releases/latest/download/install.sh |
  sudo bash -s -- --email ana@example.com --domain caravana.example.com --manual-updates
```

On a server that already runs Caravana, add the option to the installer's command the next time you run it; the other options are remembered.

From then on, only the installer run on the server updates Caravana:

- On **Operator › Updates**, the caravana row has no **Update to X…** button. It says "Updates are manual on this server: run the installer of X on the server (How to apply)", and **How to apply** gives the command, without the line about caravana updating itself from here.
- Under **How this server updates**, **Install patch releases by themselves** and its hour are disabled, with "Updates are manual on this server: the installer was run with --manual-updates. Run it with --console-updates to update from here."
- The API refuses to start an update: `POST /v1/updates/runs` answers `409` with the code `update_unavailable`, and `GET /v1/updates` says `updater.manual` is `true`.
- The updater on the server refuses any request it finds, whoever wrote it.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/ops-updates-manual-dark.png">
  <img alt="Operator, Updates on a server with manual updates: the caravana row says updates are manual and gives the installer command, there is no Update button, and Install patch releases by themselves is disabled." src="../../images/ops-updates-manual-light.png" width="760">
</picture>

Caravana still checks GitHub for new releases, shows them on the page and tells your notification channels, so you know when to run the installer.

The choice is recorded as `CARAVANA_UPDATES=manual` in the installer's own file, `/var/lib/caravana-host/install.env`, which only root can read or change. The updater reads it from there, so nothing in the console or the API, and nobody without root, can turn it off. Like every option, it is kept on later runs of the installer.

To let the console start updates again, run the installer once with `--console-updates`. That is the default.

Both options are for the first server, which runs the console and the updater. On a server that joins a cluster the installer refuses them.

## Signed releases

Every release has a file of checksums, `SHA256SUMS`, and `SHA256SUMS.sig`, the signature of that file by Caravana's release key (an Ed25519 key). The installer and the updater carry the key's public half. Before they install anything they check that the signature is the key's and that what they downloaded matches the checksums. A release that fails either check is refused, with the reason, and nothing is installed.

They check with `openssl` (OpenSSL 3, which every supported system has). The installer adds the `openssl` package if it is missing.

A server that runs a version from before signed releases still updates from the console to a signed one: its updater doesn't check signatures, but the installer it runs for the new release fetches the signature and checks it. The updater that release installs checks every later one.

### Check a release yourself

You can check a release before you run its installer. Save the release key, [`release-key.pub`](https://github.com/Cosmic-Chimps/caravana/blob/main/deploy/install/release-key.pub) in Caravana's repository, next to the files you download:

```bash
v=X.Y.Z
for f in install.sh SHA256SUMS SHA256SUMS.sig; do
  curl -fsSLO "https://github.com/Cosmic-Chimps/caravana/releases/download/v$v/$f"
done
openssl pkeyutl -verify -pubin -inkey release-key.pub -rawin -in SHA256SUMS -sigfile SHA256SUMS.sig
sha256sum --check --ignore-missing SHA256SUMS
sudo bash install.sh --email ana@example.com   # the checked installer
```

`openssl` prints `Signature Verified Successfully` and `sha256sum` prints `install.sh: OK`.

Every file of a release also has a GitHub build provenance attestation, which says that the release workflow of Caravana's repository built it. With GitHub's `gh` tool:

```bash
gh attestation verify install.sh -R Cosmic-Chimps/caravana
```

The installer and the updater don't read the attestations: they check the signature.

A server installed from a build of your own, not a published release, trusts only the key that build was signed with. To move it to a release, run the release's installer on it once.

## The operating system

Caravana installs on Ubuntu 24.04 LTS, Ubuntu 26.04 LTS, Debian 12 and Debian 13 (amd64 or arm64), and refuses any other system before changing anything. It reads the state of the system's package manager; it never installs updates or reboots the machine.

On the server:

```bash
sudo apt update && sudo apt upgrade
sudo reboot        # only if the page says a reboot is needed
```

A reboot stops every app for about a minute; the console and the apps come back when the server does. Ubuntu's and Debian's own `unattended-upgrades` can apply security updates by themselves; Caravana shows whether it is on.

## Uninstall

To remove Caravana from the first server:

```bash
curl -fsSL https://github.com/Cosmic-Chimps/caravana/releases/latest/download/install.sh |
  sudo bash -s -- --uninstall
```

This removes Caravana's service and binary and the updater (its script, timer, status and logs), stops the agent's timer and deletes its `node.env`, and revokes Caravana's Nomad token. The agent's program and units stay, because Nomad and the private network need them. **Nomad, the private network, Docker, Traefik and every app keep running**, so your apps stay up. The console's domain answers 502 until Caravana is installed again. Export the apps' jobspecs first if you want to manage them with plain Nomad (**Configure › Integrations › Export jobspec**, see [How a deploy works](../deploy/rollback.md)).

Caravana's data stays in `/var/lib/caravana`, and installing again picks it up. Add `--purge` to delete it as well: `... | sudo bash -s -- --uninstall --purge`. On a server that joined a cluster, the command is `--leave`: see [More servers](servers.md).

Removing the rest (Nomad, Traefik, Docker) is up to you, because the apps depend on it. The installer's README lists the commands: [Installing Caravana](https://github.com/Cosmic-Chimps/caravana/blob/main/deploy/install/README.md#uninstall).

## See also

- [Install](../install.md)
- [More servers](servers.md)
- [Troubleshooting](troubleshooting.md)
