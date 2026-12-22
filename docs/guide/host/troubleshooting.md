# Troubleshooting

Start from what you see. Each section says what to check and what fixes it. The first place to look is almost always the **needs-you list** on the Apps home: it names the app, says what is wrong in one sentence and has a button to the right page (see [Monitoring and the needs-you list](../operate/monitoring.md)).

On the host, the commands here need `sudo`.

## A deploy failed, or was reverted

A deploy is health-checked. Caravana starts the new copies beside the old ones, and the old ones keep serving until the new ones pass their checks. A copy has to stay healthy for 10 seconds. A copy that isn't healthy within 3 minutes is counted unhealthy, and a deploy in which no copy becomes healthy within 10 minutes fails and is reverted to the last good version, which was never stopped. So a failed deploy usually costs you nothing but the new version. The exception is a service with a volume or a published port: it runs one copy, which is stopped before the new one starts, so a deploy that changes it has a short gap. The needs-you item says which version keeps running.

To find out why:

1. Open the app's **Deployments** tab. The failed entry shows its stages (how far the deploy got) and an error line with the reason. Common reasons are below.
2. Open the app's **Logs**. A failed copy stays listed and readable for a while, so you can read what it printed before it died. See [Logs](../operate/logs.md).
3. Check the **health check** on **Configure › Services**. By default it is a TCP check of the port, every 10 seconds with a 2-second timeout. If the app serves HTTP and takes time to start, a path check that returns 200 only when the app is ready is better. See [Copies, memory and health checks](../configure/resources.md).

When a failed deploy's entry says "The app refused connections on port 8080: it may be listening only on localhost, or not listening yet" (an app with several services names the service), the check reached the copy's address and nothing was listening there. The usual cause is an app bound to `127.0.0.1`, as dev servers are by default (Vite, Astro, `next dev`, Flask): the check comes from outside the copy, and an app bound to `127.0.0.1` only answers from inside it. Make the app listen on `0.0.0.0`. How depends on the framework: a flag of its start command (`vite --host`, `astro dev --host`, `next dev -H 0.0.0.0`, `flask run --host=0.0.0.0`), in the image or in the service's `command` (the Compose file's, or the API's), or a variable some servers read (`HOST=0.0.0.0`), set on **Configure › Variables & secrets**. The other cause is an app still starting when the deploy gave up: its logs show how far it got. The Running tab marks such a copy "refused connections" and says the same under its table.

When the failed deploy is the first one of a new app whose Compose file or image was written for Docker's defaults,
the first one after you chose **Turn on hardening**, or the first with `read_only` or a dropped capability, look in the failed copy's output for "Operation not permitted" or "Read-only file system". The
service needs something the default no longer gives: a capability, new privileges, more processes or a place to
write. [Container security](../configure/security.md) says how a service asks for it. The old copies kept running, so
there is no hurry.

The reasons Caravana words for a deploy that never started:

| The entry says | What it means and what to do |
| --- | --- |
| the image wasn't found | See "Image not found" below. |
| the registry refused the stored credentials | See "Image not found" below. |
| the registry couldn't be reached | The registry didn't answer. Try again; check the host's outbound network and DNS. |
| Nomad couldn't be reached | Caravana couldn't connect to the host's Nomad, or Nomad answered with an error. Check `sudo systemctl status nomad` and `sudo caravana-nomad status`. |
| Nomad didn't answer in time | Caravana reached Nomad, but a call to it ran past the 25 seconds a deploy has, and Nomad didn't take the new version: either the call came before Caravana sent it, or Nomad still didn't have it 2 minutes after it didn't answer (see [When Nomad answers late](#when-nomad-answers-late)). Deploy again. If it happens again, check `sudo systemctl status nomad` and the server's memory and CPU on **Monitoring › This host**. |
| Nomad rejected the job | Nomad refused what Caravana registered. The message names the reason; if it names a limit (a memory or health-check value), change it on **Configure › Services**. |
| a job with this name already exists in Nomad and caravana didn't create it | Another job in Nomad has this app's ID. Give your app another name, or remove the other job yourself (`sudo caravana-nomad job status <name>` shows it). |
| the Nomad job changed while deploying | Two changes raced. Deploy again. |

A deploy to a stopped app is refused with "The app is stopped: start it first."

### When Nomad answers late

Nomad can be slow to take a new version: it may take it and answer only after the 25 seconds a deploy has. So when the
answer doesn't come in time, Caravana doesn't call the deploy anything yet. The entry stays **rolling out** and reads
"Nomad didn't answer in time. Caravana keeps checking whether it took this deploy." Caravana keeps asking Nomad for the
version until 2 minutes after Nomad didn't answer, also across a restart:

- **Nomad has it.** The deploy goes on as any other, with nothing to tell it apart. Its **Queued** stage includes the
  time Nomad took.
- **Nomad still doesn't have it after 2 minutes.** The entry ends **failed** with "This deploy didn't start: Nomad
  didn't answer in time." The version that was serving, if any, keeps serving. Deploy again.

If Nomad answers nothing at all, Caravana keeps asking after the 2 minutes, and its first answer decides.

Either way the deploy form shows no message, and the API answers `202`, as for any deploy that started; the outcome is
in the history. The form says "Nomad didn't answer in time, so the deploy didn't start." only when Nomad ran out of
time on a call before Caravana sent the new version (reading the app's job, for example). Then the entry fails at once.
While the entry waits, the app's schedule runs and its autoscaling wait for it, as they do for any deploy that is
rolling out. If this happens often, Nomad is struggling: check `sudo systemctl status nomad` and the server's memory
and CPU on **Monitoring › This host**.

## A slow first start (database migrations)

An app that runs database migrations when it starts may take longer than the 3 minutes a copy has to pass its first health check. When that happens the copy is counted unhealthy, the rollout makes no progress and fails at its progress deadline (10 minutes), and the entry in the history says so.

On the **first** deploy of an app there is no earlier version to go back to, so Nomad's message says *no stable job version to auto revert to*. Nomad leaves the copy running, and once its migrations finish it may well answer, but the deployment stays failed.

Deploying again then usually works, since the migrations already ran; set the start period first so the next slow start doesn't fail the same way. On a later deploy the last good version keeps serving, as for any failed deploy.

The fix is to give the copy longer, with the service's **start period**, the time it has to pass its first check:

- In the console: **Configure › Services**, in the service's **Health check**, **Start-up time**, in minutes. Its hint reads *How long a new copy has before its checks count. The default is 3 minutes; an app that migrates its database on start may need longer.* Empty is the default; the form takes whole minutes from 1 to 30, so a start-up time under a minute (from 30 seconds) can only be set through the API.
- In the API: `health.startPeriod` on the service, a duration from `"30s"` to `"30m"` (`"5m"`), or `health.startPeriod` in the overlay of a Compose deploy.
- In a Compose file: `healthcheck.start_period`. It is used when it is more than 3 minutes (up to 30); at or below that, the default already gives the copy as much time.

The rollout's progress deadline grows with it: the longer of 10 minutes and the start period plus 5 minutes. A service that doesn't set one is deployed as before. Nothing else about the deploy changes: the copy still has to pass its check and stay healthy for 10 seconds before it takes traffic.

A revert puts back the previous version of the **job**, not of the database. A migration that already ran stays run, so a revert after one leaves the old version of the app running against the new schema. Keep migrations compatible with the version before them (add a column before the code uses it, drop it a release later), or make the app handle a schema newer than itself. That is the app's business; Caravana can't undo a migration.

## Image not found, or a private registry

"image not found, or private: add credentials for ghcr.io in Settings › Registries" means the registry says the image doesn't exist, which a private registry also says to someone who isn't signed in.

- Check the image's name and tag for typos.
- For a private image, add credentials in **Settings › Registries** and use **Test**. See [Private registries](../deploy/registries.md). The failed deploy offers **Check the registry's credentials**.
- "the registry refused the stored credentials" means credentials are stored for that registry and the registry turned them down: they expired, were revoked or can't read that image. Update them in Settings › Registries.
- Credentials can be limited to a path on a host (`ghcr.io/acme`); an image outside that path uses the host's entry, or none.

## A domain has no certificate or HTTPS

Open the **Domains** page. Each domain says its state, and **Check now** checks it again.

| State | What to do |
| --- | --- |
| **no DNS record** | Make an A record (and AAAA, if the host has an IPv6 address) pointing at the server's public address. |
| **DNS points elsewhere** | The record leads to another host. Point it here. A domain behind Cloudflare's proxy is judged by its certificate instead, so it shows **live · HTTPS** once the certificate is issued; until it has one, see **proxied, no certificate** below. |
| **proxied, no certificate** | The domain is behind Cloudflare's proxy and has no certificate of its own yet. Set Cloudflare's SSL/TLS mode to Full and let `/.well-known/acme-challenge/` through without an HTTPS redirect, or upload a Cloudflare origin certificate. If both are already set, the first try may have failed before DNS pointed here and Traefik doesn't order again by itself ([why](../../certificates.md#when-the-certificate-doesnt-come)): press **Try again** on the row. See [Certificates](../../certificates.md#behind-cloudflares-proxy). |
| **certificate refused** | DNS points here, but the issuer refused the order. The row says when ("refused 14:20 UTC") and, opened, why: "Let's Encrypt refused: it couldn't connect to 203.0.113.7, the address DNS gave it" usually means the order was made while DNS still pointed at an old server, or port 80 is blocked. Fix what it says, then press **Try again** (Caravana also orders again on its own, at most once an hour, when DNS starts pointing here). The needs-you list shows it too. See [When the certificate doesn't come](../../certificates.md#when-the-certificate-doesnt-come). |
| **getting certificate** | Traefik is asking the certificate issuer (Let's Encrypt unless you changed it) for one. Wait a minute or two. If it stays, check that ports **80 and 443** reach the host from the internet, in your provider's firewall too, and that DNS is right. |
| **Traefik's own certificate** | Traefik is serving its default certificate: this installation was installed with `--acme none`, or no certificate has been issued. Browsers warn about it. |
| **certificate expiring** | A certificate is near its end and wasn't renewed. Check ports 80 and 443 and DNS. |
| **not served** | The app is stopped or has no healthy version. |
| **couldn't check** | The check couldn't be made; **Check now** again. |

See [Domains and HTTPS](../configure/domains.md) and [Certificates](../../certificates.md).

## Out of memory

The needs-you list says "1 copy of Shop › staging › web/web ran out of memory." Nomad killed a copy because it went past its memory ceiling. A service reserves 256 MB by default and may burst to the larger of its reservation and 1024 MB (the installer turns on Nomad's memory oversubscription for that).

Choose **Raise memory** on the item, or set **Memory** (the reservation) and **Ceiling** on the service's **Configure › Services** page, then deploy. If the app really needs more, check the host's room: **Monitoring › This host** says "Room for about N more apps". See [Copies, memory and health checks](../configure/resources.md).

## A copy keeps restarting

The list says "1 copy of Shop › staging › web/web keeps restarting." It appears when restarts and failed copies in the last hour reach 3. Open **View logs**: the last lines before each death are usually the cause (a bad setting, a missing variable or secret, a database that isn't reachable). If a copy restarts because of memory, you'll also see the out-of-memory item. A failing health check doesn't restart a copy by itself: during a deploy it fails the deploy, and later the list says "1 copy of Shop › staging › web/web is failing its health check." If the check is too strict for a slow app, lengthen **Every** or **Timeout** on **Configure › Services**.

## OpenSearch or Elasticsearch won't start

The copy exits and its logs say `max virtual memory areas vm.max_map_count [65530] is too low` (*as of writing, not checked live*). The server's limit is
under 262144. **Operator › Servers › the server** shows `vm.max_map_count` (in the warning colour when it is low; no row
at all on a server whose installer hasn't been rerun); rerun the installer
(it sets 262144 and needs no reboot), or run `sudo sysctl -w vm.max_map_count=262144` for now. If the logs complain about
open files or locked memory, set the service's `ulimits`. See [Limits, sysctls and files](../../opensearch-apps.md).

## "Nomad refused" and "run the installer again"

After an upgrade, a feature may need a new permission or host setting that only the installer can apply. Until then the console says so plainly and everything else keeps working. For example: "Nomad refused the command: Caravana's token can't run commands yet. Run the installer again on the host to update its policy." Files in a copy says "Nomad refused to read the copy's files." and "Caravana's policy needs the read-fs capability. Run the installer again to update it." Rerun the installer of the version you run. See [Keeping Caravana up to date](upgrade.md) and the **Upgrade** part of each release in [Release notes](../../../CHANGELOG.md).

## An update was refused

An update that the updater refuses shows on **Operator › Updates** with its reason, and on the needs-you list. The installer says its reason on the terminal. In each of these cases nothing was installed, and the version that ran still runs.

- **"Updates are manual on this server."** The installer was run with `--manual-updates`, so the console and the API (`409` with `update_unavailable`) start no update, and the updater refuses a request with "Updates are manual on this server: the installer was run with --manual-updates. Run the installer of caravana X on the server." Run the installer of that release on the server, or run it once with `--console-updates` to update from the console again. See [Updates only by hand](upgrade.md#updates-only-by-hand).
- **"caravana X's SHA256SUMS isn't signed by Caravana's release key; nothing was installed."** The release's checksums don't carry the signature of the key this server trusts. The installer's own words are "Caravana X's SHA256SUMS isn't signed by Caravana's release key (SHA256SUMS.sig); nothing was installed". Check the release by hand: [Check a release yourself](upgrade.md#check-a-release-yourself). A server installed from a build of your own trusts only that build's key: run a published release's installer on it once.
- **"The updater carries no release key to check a release with."** The updater on the server didn't come from a published release. Run the installer of that release on the server once; it installs an updater that carries the key.
- **"this installer carries no release key, so it can't check what it installs: use the install.sh a release publishes"**. You ran an `install.sh` from the source code. Download the one a release publishes, as in [Install](../install.md).
- **"The server has no openssl to check caravana X's signature with."** The `openssl` package is missing from the server. Run the installer of that release on the server: it adds the package.
- **"DIR has no SHA256SUMS.sig and it can't be downloaded from …"** With `--from DIR`, put the release's `SHA256SUMS.sig` in the folder beside `SHA256SUMS` and the tarball.
- **"--manual-updates and --console-updates are for the first server, which runs the console and the updater; this one joins"**. Leave both options out of a join command.

The whole output of a run is in `/var/lib/caravana-update/logs/<id>.log`: see [Where the logs are](#where-the-logs-are).

## When a page says Nomad didn't answer in time

A console page gives Nomad 10 seconds in all, however many things it reads from it; the time it spends on Caravana's
own records doesn't count. When Nomad is reached but stalls past that, the page still opens, and where it would say
"Nomad can't be reached right now, so …" it says "Nomad didn't answer in time, so …" instead: "Nomad didn't answer in
time, so copies can't be shown.", "Nomad didn't answer in time, so logs can't be read." and so on. The needs-you list
says "Copies couldn't be checked: Nomad didn't answer in time.", and Files in a copy and the Terminal page say "Nomad
didn't answer in time." An app whose state couldn't be read shows **unknown**. Nothing was changed: reload the page to
ask Nomad again. Following logs with **Live**, a download and a terminal session are not cut by the 10 seconds. The API
does the same for its reads (see [Errors](../reference/api.md#errors)). If it keeps happening, Nomad is struggling:
check `sudo systemctl status nomad` and the server's memory and CPU on **Monitoring › This host**.

### When an action says it

An action answers within a limit too: most buttons give Nomad the same 10 seconds in all, over what they read, what
they ask and the page they answer with. Where an action would say "Nomad couldn't …" or "Nomad can't be reached right
now, so …", it says "Nomad didn't answer in time, so …" in the same place. Unlike a page, an action may have reached
Nomad before its time ran out, so its sentence says what may have changed and what to do, usually the same action
again:

- Where the action had only read from Nomad, the sentence says nothing happened: "Nomad didn't answer in time, so the
  app wasn't restarted. Try again in a moment.", "Nomad didn't answer in time, so `<command>` wasn't run. Try again
  in a moment.", "Nomad didn't answer in time, so the join command can't be made. Try again in a moment.", "Nomad
  didn't answer in time, so the provider wasn't tested. Test it again in a moment."
- Where Nomad may have taken the change, the sentence says "may" and names the action that finishes it: "Nomad didn't
  answer in time, so the delete didn't finish. Its copies may already be gone. Delete it again to finish.", "Nomad
  didn't answer in time, so the credentials may not have been saved. Save them again.", "Nomad didn't answer in time,
  so the backup may not have started. Try again in a moment."
- Where the change was saved and only what follows it was cut short, the sentence starts with "Saved, but" or
  "Removed, but": "Saved, but Nomad didn't answer in time, so apps already deployed may still have the old
  credentials. Save them again to finish."

A call whose connection to Nomad broke after Caravana sent it may have arrived all the same, so the actions on a
server, a leftover volume, a backup or a restore word it as one that Nomad didn't answer, not as "can't be reached".

The actions on a server and its volumes say what state they may have left behind:

- **Move work off**: "Nomad didn't answer in time, so no work was moved, but `<name>` may have stopped taking new
  work. Try again, or accept work again on its page." When Caravana could see that the server still takes work, it
  says "Nomad didn't answer in time, so no work was moved. Try again in a moment."
- **Accept work again**: "Nomad didn't answer in time, so `<name>` may still not take new work. Try again in a
  moment."
- Deleting a leftover volume: "Nomad didn't answer in time, so the delete didn't finish. The volume's data may already
  be gone. Delete it again to finish." Deleting it again finishes it, also when Nomad had already removed it (see
  [Orphan volumes](../../reclaim-space.md#orphan-volumes)).
- A server's labels are saved at once and applied when Nomad answers. Until then the server's page says "Nomad
  hasn't taken them yet", and Caravana keeps trying: there is nothing to do again.

A restore is the one action not to repeat straight away: "Nomad didn't answer in time, so the restore may have
started. Check the list below before you restore again." Look under **Restores** on the Backups tab first (see
[Restore](../operate/backups.md#5-restore)).

When Caravana reached Nomad and Nomad answered with an error, some actions say so instead of calling Nomad
unreachable: "Nomad answered with an error, so …:" and then what Nomad answered, without "Try again in a moment". For
example "Nomad answered with an error, so the app wasn't restarted: …". Adding or removing a server, cancelling a
join, changing the console's address, a DNS zone's **Test**, a domain's **Try again**, Git access and **Restart** say
it this way, and so do **Move work off**, **Accept work again**, deleting a leftover volume, a backup destination's
**Test**, **Back up now**, **Restore**, **Pin** and **Unpin**. Saving a server's labels says "Saved, but Nomad
answered with an error, so the server may not have the labels yet:" and the cause. Removing a registry, a DNS zone, a
secret provider or a notification channel says "Nomad couldn't remove …, so … is still listed:" and the cause,
whether Nomad was out of reach or answered with an error; other actions keep their "Nomad couldn't …" sentence for
both.

A deploy, Stop, Start and a schedule's **Run now** go on to their end with a time of their own, less what the button
already waited (a deploy's is described in [When Nomad answers late](#when-nomad-answers-late)). Only two actions take
longer than that, because they run a check on a server and wait for it: a backup destination's **Test**, up to about
two minutes, and a restore with **Restore from** set to **Automatic: the first that has it** when the backup is in
more than one place, up to about two and a half minutes. If actions keep saying it, check
`sudo systemctl status nomad` and the server's memory and CPU on **Monitoring › This host**.

## The console doesn't answer

1. Is Caravana running? On the server:

   ```bash
   sudo systemctl status caravana
   sudo journalctl -u caravana -n 100 --no-pager
   curl -s http://127.0.0.1:7070/v1/health
   ```

   `/v1/health` answers without credentials, with the version, when Caravana is up. If the service isn't running, the journal says why. Caravana restarts itself on failure.
2. If health answers on `127.0.0.1:7070` but not at your domain, the problem is between: Traefik, DNS or the firewall. Traefik runs as a Nomad job: `sudo caravana-nomad status`, and Traefik's own log with `sudo caravana-nomad alloc logs -stderr -job traefik` (without `-stderr` it prints the access log, one JSON line per request). Ports 80 and 443 must be open.
3. During an update from the console, the console is down for about a minute. Reload; the Updates page follows the run.
4. If you removed Caravana with `--uninstall`, the domain answers 502 until you install it again. Your apps keep running.

Your apps don't depend on the console: Nomad runs them. A console that is down doesn't stop an app.

## Locked out

- **Wrong password, locked out for a while**: after 5 failures in 15 minutes from an address, sign-in from it is refused for 15 minutes ("Too many failed sign-ins from this address. Try again in N minutes."). Wait, or sign in from another address.
- **Forgot the password, or lost every passkey**: `sudo caravana admin reset-password` on the host. See [Sign-in, passkeys and tokens](sign-in.md).
- **No one can sign in at all**: `sudo caravana admin status` lists the people; `sudo caravana admin init --email ana@example.com` makes the first owner if none exists.

## The disk is nearly full

The needs-you list opens an item at 85 % full on the disk that holds Nomad's data or Docker's images ("The disk at /opt/nomad is 87% full: 12 GB left."), and it turns red at 95 %. Old Docker images and volumes nobody uses are the usual cause. Open the server's page (**Free up space** on the item), look at **Space**, and choose **Clean up now…**. Caravana also removes unused images every day. See [Reclaim space](../../reclaim-space.md).

## Where the logs are

- **Your apps**: **Logs** in the console. See [Logs](../operate/logs.md).
- **Caravana itself**: `sudo journalctl -u caravana`. Add `-f` to follow it.
- **The updater**: `sudo journalctl -u caravana-update`, and for the last run `sudo cat /var/lib/caravana-update/status` and `/var/lib/caravana-update/logs/<id>.log`.
- **The server agent**: `sudo journalctl -u caravana-node`.
- **Nomad**: `sudo journalctl -u nomad`.
- **The proxy**: `sudo caravana-nomad alloc logs -stderr -job traefik` for Traefik's own log; without `-stderr` it prints one JSON line per request. Requests have their own page, see [Requests](../../requests.md).

Caravana never logs secret values or tokens.

## Looking at Nomad directly

Caravana runs your apps as Nomad jobs, and you can look at them. On the host, `caravana-nomad` is Nomad's own command-line tool with the right address and token already set:

```bash
sudo caravana-nomad status                 # every job
sudo caravana-nomad job status web         # one app; the job is named like the app's ID
sudo caravana-nomad alloc status <id>      # one copy
sudo caravana-nomad alloc logs <id>
```

Looking is safe. Changes made directly to a job in Nomad aren't recorded by Caravana and the next deploy replaces them. To manage an app with plain Nomad, export its job (**Configure › Integrations › Export jobspec**) and see [How a deploy works](../deploy/rollback.md).

## Report a bug

Open an issue at [github.com/Cosmic-Chimps/caravana/issues](https://github.com/Cosmic-Chimps/caravana/issues). Say what you did, what you expected and what happened. Include the output of `sudo caravana version`, the needs-you sentence or the deployment's reason, and the relevant lines of `sudo journalctl -u caravana`. Read what you paste first: remove anything private such as tokens, passwords and secret values.

## See also

- [Monitoring and the needs-you list](../operate/monitoring.md)
- [Keeping Caravana up to date](upgrade.md)
- [Install](../install.md)
