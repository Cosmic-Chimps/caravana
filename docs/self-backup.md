# Backing up Caravana itself, and restoring it

Your apps run in Nomad and keep running if Caravana goes away. What Caravana alone knows is *which apps exist*: their definitions, their deployment history, your people and tokens, your settings, and the values of every secret. That lives in one SQLite file on the first server, plus a set of Nomad Variables. If that server's disk dies, your apps' own backups are still safe in the bucket, but nothing would say what the apps were or how to reach those backups.

So once a day Caravana backs itself up to your default [backup destination](backup-destinations.md), as one encrypted file. This page says what is in it, what you must keep outside the server, and how to restore it on a new one.

## What is backed up

One backup holds:

- **Caravana's database**: apps and how each was made, the deployments recorded for rollback, projects and environments, people, roles, API and deploy tokens (as the hashes Caravana stores), passkeys' public keys, schedules, backup records, notification channels, DNS zones, audit log and every setting kept in the database.
- **The Nomad Variables Caravana owns**: each app's secret values and secret files, the credentials for registries, backup destinations (including the destination's own secret key), notification channels, DNS providers, secret providers and Git access, and uploaded certificates with their keys.

It does **not** hold:

- **Your apps' data.** Volumes and databases are backed up by each service's own backup policy ([Backups](guide/operate/backups.md)). After a restore the apps come back with empty volumes and fresh databases, and you restore each service's data (see below).
- **The cluster's own identity.** Nomad's certificate authority and gossip key belong to the cluster the installer makes, so a new server starts a new cluster. Servers other than the first have to be added again.
- **What Caravana writes again at each deploy**: the registry credentials copied for each app's jobs, the names an app's services reach each other by, a static site's download settings, volume requests, the helper jobs' variables and Traefik's own state. The redeploys after a restore write them again, and Traefik orders its Let's Encrypt certificates again.
- **The operating system, Docker and Nomad's own data.**

## The recovery key

Backups are encrypted so that nobody who gets at the bucket, or at the server, can read the secrets in them. Caravana encrypts with the **public** half of a key pair and keeps only that public half. The private half is the **recovery key**: it starts with `cvrk_`, and it is shown **once**, when you make it. Caravana cannot show it again, because it does not have it.

Until a key exists nothing is backed up. The **Caravana backup** page says what is missing, and once a backup destination exists the needs-you list says so too. Make one in **Operator › Caravana backup › Make a recovery key** (owners only). Then:

- **Keep it off the server.** In a password manager and, if you like, on paper. A recovery key kept only on the server it protects is lost with the server.
- **Without it, the backups cannot be read by anyone.** Not by Caravana and not by us.
- Making a **new** key replaces the public half. Backups made before still need the old key. The list of past backups marks each of those as "older key" with its fingerprint (the first 16 hex digits of the public key's hash), so you can tell which key opens which backup; the rows made for the current key carry no fingerprint, and the last backup's key is shown at the top of the page. A backup runs at once with the new key.

Keep, outside the server, everything you need to start from nothing:

1. The recovery key.
2. The backup destination's **endpoint, bucket, prefix, access key ID and secret access key**.
3. The console's **domain**, and control of its DNS.

## What happens every day

At 03:00 UTC by default (the hour is a setting), Caravana copies its database, reads its variables, writes them into one encrypted file and uploads it to the default backup destination, at `<prefix>/_caravana/<time>/caravana-<time>.cvbackup`. It keeps the newest 14 (a setting from 1 to 90) and deletes older ones. **Back up now** makes one when you ask.

The page shows the last backup and past ones. These appear on the needs-you list and reach your [notification channels](guide/operate/notifications.md): a failed backup, a missing recovery key (once a backup destination exists, since before that the page and the Overview's line say what is missing), and no good backup for 48 hours (while the daily backup is on).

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

`--restore latest` takes the newest backup. To take another, give its object key instead of `latest`; the key is what `caravana admin restore --list` prints (see below). `--restore-region` and `--restore-prefix` are optional. `--email` is the Let's Encrypt account email, as always.

The installer **asks for the destination's secret access key and the recovery key on the terminal, without echoing them**. Never write either on a command line, not even as `sudo env NAME=…`: a command line is kept in your shell's history and any user of the server sees it in `ps` while it runs. To run without a terminal, either:

- put each secret in a file only root can read, and name the files in `CARAVANA_RESTORE_SECRET_KEY_FILE` and `CARAVANA_RECOVERY_KEY_FILE`; delete the files afterwards;
- or read each one without echo and pass it through `sudo` by name: `read -rs K; export CARAVANA_RECOVERY_KEY="$K"`, the same for `CARAVANA_RESTORE_SECRET_KEY`, then `curl … | sudo --preserve-env=CARAVANA_RECOVERY_KEY,CARAVANA_RESTORE_SECRET_KEY bash -s -- …`.

It installs everything as for a first install, then restores the database and the variables before it starts Caravana, and does not ask you to make an admin: your people are in the database. It refuses a server that already runs Caravana.

### With `caravana admin restore`

On a server where Caravana is already installed, for example after its database was lost or damaged, stop Caravana and run it with `sudo caravana`, the wrapper the installer puts on the path:

```sh
sudo systemctl stop caravana
sudo caravana admin restore --latest --replace \
  --endpoint https://s3.example.com --bucket my-bucket --prefix caravana --access-key-id AKIAEXAMPLE
sudo systemctl start caravana
```

- `--list` shows the backups first: time, size, the Caravana version that made each, the recovery key's fingerprint, and the object key. It reads only each file's plain header, needs no recovery key, and changes nothing. It runs on any machine that has the `caravana` binary.
- `--latest` or `--object KEY` restores one.
- `--replace` is needed when the data folder already holds apps or people. The database that was there is kept beside it as `caravana.db.replaced-<time>`.
- It refuses while a Caravana answers on its address, or holds the data folder.
- It asks for the destination's secret access key and the recovery key on the terminal, or reads them from the same variables and files as the installer.

The command downloads the backup, checks that it is made for your key (naming both fingerprints if not), and reads **the whole file** before it writes anything: a backup that was damaged, cut short or changed writes nothing. Only then does it write the variables to Nomad and move the database into place. Deployments that were unfinished when the backup was made are marked failed.

### After Caravana starts

Caravana redeploys every app that isn't stopped and had a live deployment, **one at a time**, with the digests it ran before. **Operator › Caravana backup** shows each app as waiting, running, done, failed or skipped, with the reason. A stopped app is skipped: **Start** deploys its last version again. Each app comes back as its newest deployment that went healthy: a change saved after it that never deployed healthy is not restored. Your people, roles, tokens, settings and secrets are as they were.

Then, by hand:

- **Volumes and databases.** They come up empty. For each service with a backup policy, restore its newest backup from its **Backups** tab, or press **Restore every service's newest backup** on the restore panel of Operator › Caravana backup, which does it one service at a time once the app is back. Check first: a service that has already started writing new data is restored over.
- **DNS.** Your apps' and the console's records must point at the new server. Records Caravana made in a connected zone ([DNS providers](dns-providers.md)) still hold the old address: update them there, or remove the zone and add it again.
- **Other servers.** They don't know the new cluster. They show as down: remove each in **Operator › Servers** and add it again.
- **A different console domain.** Passkeys belong to the domain they were made at, so with a new domain sign in with your password (still on while no passkey exists for the new domain) and add passkeys again. Anything that trusts the workload identity issuer needs the new one ([Workload identity](workload-identity.md)).
- **Check a backup works before you need it.** Restoring on a throwaway server is the only real test.

## What is never printed or stored

The recovery key, the destination's secret key and the variables' values never appear in a log line, an error, a page, an audit entry or a notification. The restore prints counts and names, never values. The private key is never written anywhere by Caravana.
