# Monitoring and the needs-you list

Caravana answers two questions without you looking at graphs: is anything wrong that needs me, and are my apps behaving like they usually do. The first is the **needs-you list** on the Apps home. The second is the **Monitoring** page.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/apps-home-dark.png">
  <img alt="The Apps page: a needs-you list of three rows, Caravana's own backup without a recovery key, a failed schedule run and a closed row for image findings, above the shop project's apps, all healthy." src="../../images/apps-home-light.png" width="760">
</picture>

## The Monitoring page

Open **Monitoring** in the sidebar. It shows one project and environment at a time, over a time range you choose: **1 h**, **6 h** (the default), **24 h** or **7 d**.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/monitoring-dark.png">
  <img alt="The Monitoring page: no unusual services, four charts for requests, errors, the slowest 5 percent and memory, each with a shaded band, and the apps table below." src="../../images/monitoring-light.png" width="760">
</picture>

### What it measures

There are four charts for the place you chose:

- **Requests**, in requests per second.
- **Errors**, the percentage of requests that returned a 5xx status.
- **Slowest 5%**: the time within which 95 % of requests finish. The slowest 5 % of requests take longer than this number.
- **Memory**, what the copies use.

Requests, errors and the slowest 5 % come from Traefik's metrics. Memory and CPU come from Nomad. Request numbers exist only for services that Traefik routes, that is, services with a domain. A number Caravana couldn't read shows as a gap or "—", never as 0.

Below the charts, the apps table lists each service with its state, **Requests**, **Errors**, **Slowest 5%**, CPU, **Memory** and **Restarts**, and links to its Logs and Requests. Sort it by **unusual first** (the default), **most traffic** or **most memory**.

### The shaded band

Each chart has a shaded band. It shows what that number was at the same time of day over the last 7 days: the lowest to the highest, with the typical value inside. A line inside the band is normal for your app; a line outside it is not.

- In the first day after you install Caravana there is no band. The page says "Building the baseline: started <date>. The usual range appears after a full day." and "The usual range is still being learned".
- From one to six full days the band is drawn from the days there are. After seven days it uses the full week.
- On the **7 d** range the band thins to the left, because older hours have fewer earlier days kept.

### Unusual first

Above the charts, a service that is behaving unusually gets a sentence and a button to the logs or requests that explain it. When nothing is unusual the page says "Every app is within its usual range." The rules are fixed and not configurable:

- **Slower**: the slowest 5 % over the last 10 minutes is well above its usual range and at least 100 ms over it (with at least 20 requests).
- **More errors**: more than 1 % of requests (and at least 5 errors) over the last 10 minutes, above the band.
- **Quieter**: under half of the lowest usual traffic.
- **Memory**: a copy is using over 90 % of its memory limit.
- **Restarting**: a copy restarted 2 or more times in the last hour.

A service that is mid-deploy is not judged for requests, and a stopped app isn't judged at all. When an unusual stretch began shortly after a deploy, the sentence says so.

### Deploy markers

Each time a deploy finishes rolling out, a marker appears on the charts, labelled with the app and version (for example `web v24`). It lets you see whether a change in a number lines up with a deploy. A deploy that replaced no copy has no marker.

### The host

Under the charts, **This host** shows the server's capacity: memory, CPU and each watched disk as meters. Each meter has a used part and a **reserved** part (hatched). Reserved is what Nomad has set aside for the apps' reservations; used is what they actually use right now. The two watched disks are the one that holds Nomad's data and the one that holds Docker's images (one row when they are the same disk). A seven-day chart shows memory used and reserved.

**Room for about N more apps like web**: how many more apps of the size of your typical app fit in what is left, going by reservations. If memory in use is already at 85 % or more, the sentence adds that. "No room for another app like web: memory is fully reserved." means a new app with that size would not be placed. This counts what Nomad has reserved only. Caravana's own and the host's processes aren't reserved, so leave yourself some headroom.

With more than one server, a **Server** selector shows each in turn; network and disk throughput per server are described in [Host I/O](../../host-io.md).

### What is not counted

- Long-lived connections such as streams are not part of the **Slowest 5%**, as the page says in its footer.
- Only apps routed through the proxy have request numbers.

### How long it is kept

Samples are taken every minute. Minute-by-minute numbers are kept for 48 hours; after that they are kept in 10-minute slots, for 8 days in all. That is what builds the 7-day band. If you restart Caravana, the first minute after it has memory and CPU but no request numbers.

## The needs-you list

The Apps home opens with the needs-you list. When all is well it says "Nothing needs you." Otherwise each item is one sentence, how long ago it began, and one button that takes you to where you fix it. The list is worked out fresh every time you look; nothing is stored, so when the cause goes, the item goes. The same items are what [notifications](notifications.md) send, as "opened" when one appears and "resolved" when it goes.

A failed (red) mark means something is broken; a warning (amber) mark means it needs attention soon.

| What it says | What it means | What to do |
| --- | --- | --- |
| **Shop › staging › web: v7 failed during its rollout.** (or **failed its health checks.**, or **didn't start.**), then which version keeps running. (Button **View deployment**) | The latest deploy failed or was reverted. The sentence says which version keeps running, if any. | Open the deployment entry on the Deployments tab for the reason, then Logs. See [Troubleshooting](../host/troubleshooting.md). |
| **1 copy of Shop › staging › web/web ran out of memory.** (**Raise memory**) | Nomad killed a copy for passing its memory ceiling. | Raise the service's memory on **Configure › Services**. See [Copies, memory and health checks](../configure/resources.md). |
| **1 copy of Shop › staging › web/web keeps restarting.** (**View logs**) | Restarts plus failed copies in the last hour reached 3. | Read the logs. Usually the app crashes at start. |
| **1 copy of Shop › staging › web/web is failing its health check.** (**View logs**) | A copy fails its check outside a rollout. | Read the logs and check the health path. |
| **The latest backup of Shop › production › db/db to main failed.** (**Open backups**) | The newest backup run failed. | Open Backups; the run says why. See [Backups](backups.md). |
| **The copy of Shop › production › db/db's backup to offsite failed.** (**Open backups**) | A second-destination copy failed (a warning). | Test that destination in Settings › Backup storage. |
| **The latest restore of Shop › production › db/db failed.** (**Open backups**) | The newest restore failed. | Open Backups for the message; a PostgreSQL restore leaves the database as it was. |
| **Backups are set up, but no backup destination is.** (**Set destination**) | A service has a backup policy and there is nowhere to put the backups (a warning). | Add one in Settings › Backup storage. |
| **Shop › production › web: the last run of rates-sync failed. Stopped at the 5 min limit.** (**Open schedule**) | A schedule's newest run failed, stopped at its limit, or couldn't start. | Open the schedule and read the run. See [Schedules](schedules.md). |
| **Shop › production › web: …** (the sentence says the schedule skipped its last runs) (**Open schedule**) | A schedule skipped its last 3 slots (a warning). | Open the schedule; see why they were skipped. |
| **Shop › production › web: shop.example.com points at another host.** (or **points at 203.0.113.9, which isn't this host.**) (**Open domain**) | The domain's DNS doesn't lead here, and there is no valid certificate (shown as failed). | Fix the DNS record. See [Domains and HTTPS](../configure/domains.md). |
| **Shop › production › web: shop.example.com has no certificate: Let's Encrypt couldn't connect to 203.0.113.7, the address DNS gave it.** (**Open domain**) | The issuer refused the domain's certificate and its DNS points here, so Traefik won't order again on its own (the API's kind `domain_cert_refused`). | Fix what the sentence says, then press **Try again** on the domain's row. See [When the certificate doesn't come](../../certificates.md#when-the-certificate-doesnt-come). |
| **Shop › production › web: the certificate for shop.example.com expires in 6 days and hasn't been renewed.** (**Open domain**) | A domain's certificate is near its end (a warning). | Check the domain's state and that ports 80 and 443 reach the host. |
| **The uploaded certificate for *.example.com expires in 5 days…** (**Open certificates**) | A certificate you uploaded is near its end (a warning; it turns red once it has ended). | Upload its replacement in Settings › Certificates. See [Certificates](../../certificates.md). |
| **The disk at /opt/nomad is 87% full: 12 GB left.** (**Free up space** or **Open monitoring**) | A watched disk of a server is 85 % full (red from 95 %). It closes below 83 %. | Free space. See [Reclaim space](../../reclaim-space.md). |
| **The server's CPU has been at 94% for 12 minutes (limit 90%).** (or **The memory on server-two has been at …**) (**Open server**, or **Open monitoring** when the server has no name to link to) | A server's CPU or memory has stayed at or above your limit for 10 minutes (a warning). It closes when the reading falls 5 points under the limit. | Look at what uses it on the server's page, move work off it or add a server. Change the limits in [Settings › Notifications](notifications.md#server-load). |
| **This server needs a reboot…** (**Open updates**) | An OS update wants a reboot (a kernel, or packages). | Reboot when it suits you. See [Upgrade](../host/upgrade.md). |
| **14 updates are waiting, 9 of them security updates.** (**Open updates**) | Security updates are pending (a warning). It appears at once when automatic updates are off, else after they have waited 24 hours. | Apply them on the host. See [Upgrade](../host/upgrade.md). |
| **caravana 0.17.0 didn't start, so 0.16.0 runs again.** / **The update to caravana … failed: …** (**Open updates**) | A Caravana update from the console was rolled back, failed, was refused or didn't finish. It stays until a later update succeeds. | Read the run on Operator › Updates. See [Upgrade](../host/upgrade.md). |
| **Caravana can't back itself up until you make a recovery key.** (**Open Caravana backup**) | A backup destination exists and Caravana's own backup has no recovery key yet (a warning). | Make the recovery key on Operator › Caravana backup. |
| **The latest backup of Caravana itself failed: …** (**Open Caravana backup**) | The newest run of Caravana's own backup failed; the sentence says why. | Read the run on Operator › Caravana backup and fix the cause. |
| **The last backup of Caravana itself was 3 days ago.** (**Open Caravana backup**) | The daily backup of Caravana is on and no run succeeded in the last 48 hours (a warning). | Check the runs on Operator › Caravana backup. |
| **server-two is down. Its copies are being replaced on other servers; what has a volume there waits for it.** (**Open server**) | Nomad says a server is down. | Check the server. See [More servers](../host/servers.md). |
| **server-two's Nomad certificate ends Nov 29. Its agent couldn't renew it; run the installer on it again.** (**Open server**) | A server's certificate is within 14 days of its end (a warning). | Run the installer on that server again. |
| **SSH on server-two accepts password logins.** (**Open SSH and ports**) | sshd on a server lets a person log in with a password (a warning). | Turn password login off on the server; the page shows how. See [SSH and open ports](../host/ssh-and-ports.md#ssh). |
| **Port 5432/tcp (postgres) on server-two is open to the internet, and it isn't Caravana's or an app's.** (or **3 ports on server-two are open to the internet, and none of them is Caravana's or an app's: 5432/tcp, 6379/tcp and 8080/tcp.**) (**Open SSH and ports**) | A program that is neither Caravana's nor an app's listens on a public address of a server and the firewall doesn't block it (a warning). A port an app publishes never raises it. | Stop the program, have it listen on `127.0.0.1` only, or block the port in the firewall. See [SSH and open ports](../host/ssh-and-ports.md#the-two-needs-you-items). |
| **server-two: the move-off passed its deadline; 2 copies still run there.** (**Open server**) | "Move work off" didn't finish in time (a warning). | Open the server; see [Placement and moving work](../../placement-and-drain.md). |
| **Shop › production › web/web: 2 copies can't be placed: no server that accepts work matches its placement rules, or none has room.** (**Open placement**) | A service with placement rules has copies waiting. | Loosen the rules, free memory or add a server. |
| **Shop › production › web/web: at its maximum of 3 copies and still over its target. Raise the maximum, give it more CPU, or add a server.** (**Open scaling**) | Autoscaling can't add more (a warning). | See [Autoscaling](../../autoscaling.md). |

An app in Default › production is named by its ID alone (`web/web`); every other app is named with its project and environment, as above. The items about OS updates, a server's load and a disk name the server once you have more than one.

### Image findings

If you installed the [image scanner](../../image-scanning.md), its findings are debt with a known fix, not something happening now, so they don't get a row each. The ones you can act on are **one row at the end of the list**, after every other item, closed. A finding is raised only when an update is offered for its service (a newer image that fixes at least one of the service's critical or high findings: see [Keep images current](image-updates.md)) or when it is known exploited. Once a service has an update, every fixable package of it at or above the level you chose is raised, whether or not the update fixes that package. Every other finding stays counted on the app's **Security** tab, on **Operator › Security** and in the tag under the app's status (without a mark), and opens no row and no notification.

> ■ **api** has an update that fixes 2 critical packages. **web** has a known exploited vulnerability and no update.

With several apps it reads "**3 apps** have updates that fix 14 critical and 2 high packages." and "**2 apps** have known exploited vulnerabilities and no update." The row is ■ red when an update fixes critical packages or a known exploited finding has no update, and ◆ amber when the updates fix only high packages. It counts the packages that have a vulnerability with a fix, at or above the level you chose in **Operator › Security** (critical by default; critical and high is a setting), in the apps you haven't stopped. Open the row for one line per app, apps with a known exploited vulnerability first, then those with critical packages, then high: the app, its counts ("fixes 2 critical", followed by ", 1 known exploited" when the app also has one, or just "1 known exploited" for an app with no update), and **See the update** (the app's **Security** tab, where **Update** is) or, for a known exploited finding with no update, **Open findings**. Owners and admins also get a link to **Operator › Security** in the row. A list that has only this row doesn't say "Nothing needs you.": it shows the row.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/apps-home-security-dark.png">
  <img alt="Part of the Apps page: the needs-you list with a failed schedule run, then the row for image findings, opened: api has an update that fixes 2 critical packages and web has a known exploited vulnerability and no update, a link to Operator, Security, and one line per app with its counts and a See the update or Open findings button." src="../../images/apps-home-security-light.png" width="760">
</picture>

An image that Caravana pins itself, such as the Caddy that serves a static site, isn't yours to fix, so its findings don't count in that row or put a tag on the app. Owners and admins get a line for each such image at the end of the row instead, always amber: **Caravana's own image `caddy@003a97808e78` (Caddy for static sites), used by 2 apps, has 11 fixable packages, the worst `zlib` `1.3.2-r1` (`CVE-2022-37434`, critical). It clears when a Caravana update pins a fixed image.** (**Open Updates**). When that is all the row holds, it says "Caravana's own images have known vulnerabilities, fixed by Caravana updates." See [Caravana's own images](../../image-scanning.md#caravanas-own-images).

The same row closes the needs-you list on the Operator **Overview** and in the side panel of the [project's page](projects.md). Each app with fixable findings also has a small tag under its status, such as "■ 2 critical · update fixes 2", "◆ 3 high" or a plain "1 critical" when there is nothing to act on yet: see [Image scanning](../../image-scanning.md#what-you-see).

[Notifications](notifications.md) are not grouped: a channel that has Problems ticked gets one message for each app, service and package, such as "zlib 1.2.11-r3 in Shop › production › api/api has CVE-2022-37434 (critical), fixed in 1.2.12-r0.".

## Related pages

- [Logs](logs.md) and [Requests](../../requests.md) are where the buttons lead.
- [Notifications](notifications.md) send the same items to you.
