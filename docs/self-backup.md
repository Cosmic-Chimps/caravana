# Backing up Caravana itself, and restoring it

Your apps run in Nomad and keep running if Caravana goes away. What Caravana alone knows is *which apps exist*: their definitions, their deployment history, your people and tokens, your settings, and the values of every secret. That lives in one SQLite file on the first server, plus a set of Nomad Variables. If that server's disk dies, your apps' own backups are still safe in the bucket, but nothing would say what the apps were or how to reach those backups.

So once a day Caravana backs itself up to your default [backup destination](backup-destinations.md), as one encrypted file. This page says what is in it, what you must keep outside the server, and how to restore it on a new one.

## What is backed up

One backup holds:

- **Caravana's database**, the whole SQLite file: apps and how each was made, the deployments recorded for rollback, projects and environments, people, roles, API and deploy tokens (as the hashes Caravana stores), passkeys' public keys, sign-in sessions (people stay signed in, on the same domain), schedules, backup records, notification channels, DNS zones, the audit log, monitoring history, server records and every setting kept in the database.
- **The Nomad Variables Caravana owns**: each app's secret values and secret files, the credentials for registries, backup destinations (including the destination's own secret key), notification channels, DNS providers, secret providers and Git access, uploaded certificates with their keys, and the certificate issuer's settings with its EAB key.

It does **not** hold:

- **Your apps' data.** Volumes and databases are backed up by each service's own backup policy ([Backups](guide/operate/backups.md)). After a restore the apps come back with empty volumes and fresh databases, and you restore each service's data (see below).
- **The cluster's own identity.** Nomad's certificate authority and gossip key belong to the cluster the installer makes, so a new server starts a new cluster. Servers other than the first have to be added again.
- **What Caravana writes again at each deploy**: the registry credentials copied for each app's jobs, the names an app's services reach each other by, a static site's download settings, volume requests, the helper jobs' variables and Traefik's own state. The redeploys after a restore write them again, and Traefik orders its Let's Encrypt certificates again.
- **The operating system, Docker and Nomad's own data.**

## The recovery key

Backups are encrypted so that nobody who gets at the bucket, or at the server, can read the secrets in them. Caravana encrypts with the **public** half of a key pair and keeps only that public half. The private half is the **recovery key**: it starts with `cvrk_`, and it is shown **once**, when you make it. Caravana cannot show it again, because it does not have it.

Until a key exists nothing is backed up. The **Caravana backup** page says what is missing, and once a backup destination exists the needs-you list says so too. Make one in **Operator › Caravana backup › Make a recovery key** (owners only). Then:

- **Keep it off the server.** In a password manager and, if you like, on paper. A recovery key kept only on the server it protects is lost with the server.
- **Without it, the backups cannot be read by anyone**: not by Caravana, and not by anyone else.
- Making a **new** key replaces the public half. Backups made before still need the old key. The list of past backups marks each of those as "older key" with its fingerprint (the first 16 hex digits of the public key's hash), so you can tell which key opens which backup; the rows made for the current key carry no fingerprint, and the last backup's key is shown at the top of the page. A backup runs at once with the new key.
- **Owners** make the key and change the settings. Admins and owners see the page and can press **Back up now**. Members don't see it.

Keep, outside the server, everything you need to start from nothing:

1. The recovery key.
2. The backup destination's **endpoint, bucket, prefix, access key ID and secret access key**.
3. The console's **domain**, and control of its DNS.

## What happens every day

At 03:00 UTC by default (the hour is a setting), Caravana copies its database, reads its variables, writes them into one encrypted file and uploads it to the **default** backup destination, at `<prefix>/_caravana/<ts>/caravana-<ts>.cvbackup`, where `<ts>` is the Unix time in seconds when the backup started. It keeps the newest 14 (a setting from 1 to 90) and deletes older ones. **Back up now** makes one when you ask, whether the daily backup is on or off.

- A scheduled backup that fails is **not tried again that day**; the needs-you item says so, and **Back up now** still works.
- A Caravana that was down at the hour backs up when it starts: its first check comes a minute after it starts, and runs the day's backup if it hasn't run yet.
- With **no default backup destination**, nothing is backed up and no needs-you item is raised: add the destination first (**Settings › Backup storage**). The page and the Overview's line say what is missing.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/ops-self-backup-dark.png">
  <img alt="Operator, Caravana backup: the last backup (backed up yesterday at 03:01 UTC to main, 2.8 MB, on schedule, with the key's fingerprint) and the Back up now button, the settings (Back up every day, the time 03:00 UTC, keep 14), the recovery key's fingerprint with Make a new key, and the seven past backups." src="images/ops-self-backup-light.png" width="760">
</picture>

The page shows the last backup and past ones. Three things appear on the needs-you list and reach your [notification channels](guide/operate/notifications.md), once a backup destination exists:

- **No recovery key** is a warning.
- **A failed backup** is a failure, with the reason. It goes when a later backup succeeds.
- **No good backup for 48 hours** is a warning. It counts 48 hours from the last good backup, or from when the key was made if there has been none, and it is not raised while the daily backup is off.

## Restoring on a new server

You need a server that meets the installer's requirements (see [Install](guide/install.md)), the domain's DNS pointing at it, and the things listed above. The installer must be the release that made the backup, or a newer one: a database made by a newer Caravana is refused with a message that says so.

### With the installer

Run the installer with `--restore`, giving the destination's address (never its secret):

```sh
curl -fsSL https://github.com/Cosmic-Chimps/caravana/releases/latest/download/install.sh |
  sudo bash -s -- --email you@example.com --domain caravana.example.com \
    --restore latest \
    --restore-endpoint https://s3.example.com --restore-bucket my-bucket \
    --restore-prefix caravana --restore-access-key-id AKIAEXAMPLE
```

`--restore latest` takes the newest backup. To take another, give its object key instead of `latest`; the key is what `caravana admin restore --list` prints (see below). `--restore-region` and `--restore-prefix` are optional. `--email` is the Let's Encrypt account email, as always. **Give the same `--domain` as before**: without it the console gets an `<ip-with-dashes>.sslip.io` name, which is a new domain, and passkeys belong to the domain they were made at (see the passkey bullet below).

The installer **asks for the destination's secret access key and the recovery key on the terminal, without echoing them**. Never write either on a command line, not even as `sudo env NAME=…`: a command line is kept in your shell's history and any user of the server sees it in `ps` while it runs. To run without a terminal, either:

- put each secret in a file only root can read, and name the files in `CARAVANA_RESTORE_SECRET_KEY_FILE` and `CARAVANA_RECOVERY_KEY_FILE`; delete the files afterwards;
- or read each one without echo and pass it through `sudo` by name: `read -rs K; export CARAVANA_RECOVERY_KEY="$K"`, the same for `CARAVANA_RESTORE_SECRET_KEY`, then `curl … | sudo --preserve-env=CARAVANA_RECOVERY_KEY,CARAVANA_RESTORE_SECRET_KEY bash -s -- …`.

Everything is checked before anything changes: the flags, the recovery key's shape, and both secrets are asked first, so a typo costs a second and not an install. The installer then installs everything as for a first install, restores the database and the variables before it starts Caravana, and does not ask you to make an admin: your people are in the database.

- **If the restore step fails**, Caravana's database wasn't moved into place, so nothing is half restored, though Nomad may already hold some of the variables. Fix the cause and run the same command again: it finishes the restore.
- **On a server that already runs Caravana** the installer refuses and points to `caravana admin restore --replace`, below.
- **An installer older than the backup** fails at the restore step, after Docker and Nomad are installed, because it can't read a database made by a newer Caravana. Use the release that made the backup, or a newer one.

### With `caravana admin restore`

On a server where Caravana is already installed, for example after its database was lost or damaged, stop Caravana and run it with `sudo caravana`, the wrapper the installer puts on the path. The wrapper supplies Nomad's address and token from `/etc/caravana/caravana.env`, which the restore needs to write the variables; a bare binary anywhere else can only `--list`.

> [!WARNING]
> On a live server the restore writes the backup's variables **over what Nomad holds now**: every secret, registry password and key changed since the backup goes back to the backup's value.

```sh
sudo systemctl stop caravana
sudo caravana admin restore --latest --replace \
  --endpoint https://s3.example.com --bucket my-bucket --prefix caravana --access-key-id AKIAEXAMPLE
sudo systemctl start caravana
```

- `--list` shows the backups first: time, size, the Caravana version that made each, the database schema, the recovery key's fingerprint and the object key; a file whose header can't be read shows `?`. It reads only each file's plain header, asks for the destination's secret access key but not the recovery key, and changes nothing. It runs on any machine that has the `caravana` binary.
- `--latest` or `--object KEY` restores one.
- `--replace` is needed when the data folder already holds apps or people. The database that was there is kept beside it as `caravana.db.replaced-<time>`.
- It refuses while a Caravana answers on its address, or holds the data folder.
- It asks for the destination's secret access key and the recovery key on the terminal, or reads them from the same variables and files as the installer.

The command downloads the backup, checks that it is made for your key (naming both fingerprints if not), and reads **the whole file** before it writes anything: a backup that was damaged, cut short or changed writes nothing. Only then does it write the variables to Nomad and move the database into place. Deployments that were unfinished when the backup was made are marked failed.

### After Caravana starts

Caravana redeploys every app that isn't stopped and has a healthy deployment, **one at a time**, each with the digests it ran before. **Each app comes back as its last healthy version.** A newer definition you had saved that never went healthy is replaced by it; its entry stays in the history, where you can read it. An app with no healthy deployment is skipped and keeps its stored definition. The redeploys notify you as ordinary deploys do; each message ends "started after a restore".

**Operator › Caravana backup** draws a **Restore** panel while the restore runs and for 30 days after it ends. Its pill says **Restoring**, then **Restored**, or **Restored, with problems** when an app failed. Under the line "This installation was restored from the backup made … by Caravana …" it counts the apps handled, and each app has a row:

- `web redeployed.`
- `api redeploying`
- `db waiting`
- `search failed:` and the reason, such as the image having been deleted from its registry (the registry's own words) or no healthy rollout within 15 minutes.
- `blog skipped:` and the reason. For an app that was stopped when the backup was made: "it was stopped when the backup was made. Start deploys its last version." Others: "it has no definition yet, so there is nothing to deploy.", "it has no healthy deployment to bring back." and "its last deployment has no recorded definition."

Each app's name links to the app. Your people, roles, tokens, settings and secrets are as they were.

Then, by hand:

- **Volumes and databases.** They come up empty. Restore each service's newest backup from its **Backups** tab, or use the panel's **Data** section: its button **Restore every service's newest backup** restores each service that has a backup policy and a backup, one at a time. Admins and owners can press it, even while the redeploys run: each service waits until its app is back, and a service whose app failed or was skipped is skipped. A failed restore doesn't stop the others; it appears as the usual failed-restore item. Check first: a service that has already started writing new data is restored over. **It can be pressed again after it finishes**, and then restores each service's newest backup *at that time* over live data again, which may be a backup of the empty database it came up with. When no service has a backup to restore (none has a backup policy, or none has made a backup yet), the section says "No service has a backup to restore, so there is no data to bring back." and has no button.
- **DNS.** Your apps' and the console's records must point at the new server. Records Caravana made in a connected zone ([DNS providers](dns-providers.md)) still hold the old address: update them there, or remove the zone and add it again.
- **Other servers.** They don't know the new cluster. They show as down: remove each in **Operator › Servers** and add it again.
- **A different console domain.** Passkeys belong to the domain they were made at, so with a new domain sign in with your password (still on while no passkey exists for the new domain) and add passkeys again. Anything that trusts the workload identity issuer needs the new one ([Workload identity](workload-identity.md)).
- **Check a backup works before you need it.** Restoring on a throwaway server is the only real test.

For scripts, the API has `getSelfRestore` (`GET /v1/self-restores/latest`) and `restoreSelfRestoreData` (`POST /v1/self-restores/{id}/data`), since API 0.81.0.

## What is never printed or stored

The recovery key, the destination's secret key and the variables' values never appear in a log line, an error, a page, an audit entry or a notification. The restore prints counts and names, never values. The private key is never written anywhere by Caravana.
