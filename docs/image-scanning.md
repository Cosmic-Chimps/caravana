# Image scanning: known vulnerabilities in the images your apps run

Caravana deploys images by digest, so it knows exactly what runs. With the image scanner installed it also looks
inside them: every image an app runs is checked against a database of known vulnerabilities (CVEs and the
advisories of each Linux distribution and language ecosystem), when it is deployed and again every day, since new
advisories are published for old images all the time.

The scanner is [Grype](https://github.com/anchore/grype), open source (Apache-2.0), pinned by digest. It is an
add-on: nothing of it exists on your servers until you install it.

## Install it, or remove it

Operator › Security › **Install the image scanner**, or `PUT /v1/addons/image-scanner`.

What it costs:

- **Disk:** about 3.5 GB on one server, for the vulnerability database, plus a small SBOM per scanned image. For a
  moment, while a new database replaces the old one, about twice that. Scans are skipped while that server has less
  than 4 GB free.
- **Download:** about 204 MB a day, once for the whole installation (not once per server).
- **Memory:** 512 MB reserved while a scan runs (up to 2 GB for a large image), nothing in between. Scans are
  skipped while the server hasn't that much memory left unreserved.

Installing makes a Nomad host volume `caravana-scanner` on one server (Nomad picks it), downloads the database
there, then scans every image your apps run. Every scan runs on that server, one at a time, as a short Nomad batch
job `_scan-<id>` that is purged when it ends.

**Remove** (Operator › Security › Remove…, or `DELETE /v1/addons/image-scanner`) stops the queue and any running
scan, deletes the volume with the database and the SBOMs, and forgets every result. The needs-you items about
vulnerabilities go away without "resolved" notifications. To move the scanner to another server, remove it and
install it again.

## What is sent, and where

Nothing about your servers or your apps. The scanner's update check is turned off and it has no telemetry. It
downloads two things:

- its database, from Anchore's public listing (`https://grype.anchore.io/databases/v6/latest.json`), or from your
  mirror: set **Database address** on Operator › Security (`databaseUrl` in `PUT /v1/scans/settings`) to the
  `latest.json` of a mirror of Grype's database;
- the layers of the image it scans, from the image's own registry, the same way your server's Docker pulls them.

Without network, scans keep using the database they have for up to 5 days; after that they fail with "the
vulnerability database is more than 5 days old" and the pages keep showing the last results with their date.

## When images are scanned

- **After a deploy:** each image a healthy deployment brought that has no result from the last 24 hours.
- **Every day** at 04:00 UTC (Operator › Security › Daily scan): every image a running app uses. This rescan
  reads the SBOM kept from the image's first scan, so it pulls nothing and needs no registry credentials. The pass then looks for newer images (see [Keeping images current](#keeping-images-current)), and those scans read the registry.
- **When you ask:** Scan now on an app, Scan all now on Operator › Security, or `POST /v1/scans` (`{"app": "<id>"}`,
  or no body for every app). These read the image from its registry.
- **Before a deploy**, with the gate on (below).

A private image is scanned with the credentials you stored in Settings › Registries. They reach the scan only
through the scan job's own Nomad Variable, which is deleted with the job; no page, log, job or answer holds them.

## What you see

- **The app's Security tab**, the last tab of an app (after **Backups**), exists only while the image scanner is
  installed. It opens with one line, "Known vulnerabilities in the images the live version runs, checked again every
  day against a new database.", then a panel for each service of the live version: the counts by severity, when it was
  scanned and the database's date, the findings with a fix first (advisory with its link, package, the installed
  version, the version that fixes it, "known exploited" when the advisory is on CISA's KEV list), then every finding in
  a table behind a button, **All 3 findings** and so on (**1 finding** for one). A clean image says "no known
  vulnerabilities"; an image the scanner hasn't read yet says "Not scanned yet", and one being read says "Scanning now"
  or "Queued to scan". **Scan now**, for owners
  and admins, is at the end, with **Check now** for people who can deploy (not on a static site). Under a service's image, a newer image that fixes
  its findings is offered with **Update**, a quiet line says when a newer version of a pinned version tag is out while its newer
  versions are off, and below the services the **Image updates** section holds the app's automatic
  updates: see [Keeping images current](#keeping-images-current). Without the scanner the tab is not there, and its address
  answers "Not found". The tab carries the same count as the tag below, with its mark (■ for critical, ◆ for high) only when there is
  something to act on. Medium and low findings add nothing to it, and neither do findings in
  [Caravana's own images](#caravanas-own-images). On the **Deployments** tab, each history entry says "1 critical · 9 high" for its
  images, and that line is a link to the Security tab.
- **Operator › Security** lists every image the installation runs, with who runs it (each app is a link to its Security tab), the apps a
  **Newer image** is offered to, its counts and its last scan, and the recent scan runs. **Check for newer images** (admin) is beside
  **Scan all now**.
- **The needs-you list** ends with one row for the image findings you can act on, after every other item. It is closed. A
  finding is raised only when an update is offered for its service (a newer image that fixes at least one of the service's critical or high findings, see
  [Keeping images current](#keeping-images-current)) or when it is known exploited (once a service has an update, every fixable package of it at or above the notify level is raised, whether or not the update fixes that package); the rest stay counted on the Security tab and
  Operator › Security. It counts packages with a fix at or above the notify level (critical by default; critical and high is a
  setting), in the apps you haven't stopped, and says ■ "`uptime-kuma` has an update that fixes 6 critical packages." (or "3 apps
  have updates that fix 14 critical and 2 high packages."), and, for known exploited findings no update fixes, ■ "`blog` has a known
  exploited vulnerability and no update." (or "2 apps have known exploited vulnerabilities and no update."). The mark is ◆ when
  the updates fix only high packages. Open the row for one line per app, with its counts and **See the update** (the app's Security
  tab) or, for a known exploited finding with no update, **Open findings**; owners and admins also get a link to Operator ›
  Security. The row is on the Apps home, the Operator Overview and the side panel of a project's page. It goes when a deploy brings an image without the findings, and also, with a "resolved" message, when the update stops being offered while the finding is still there (the tag points back, or a rescan changes the verdict). Findings in [Caravana's own images](#caravanas-own-images) aren't in this row's counts;
  admins get them as a last line of the row.
- **A tag under an app's status** in the apps table of the Apps home, the project's page and the Operator
  Overview. It counts the packages with a fixable finding in the app's live images, at the worst level: "191 critical", or
  "12 high" when none is critical. When a scanned update exists it adds what the update fixes: "191 critical · update fixes
  120". The mark (■ critical, ◆ high) is drawn only when there is something to act on at or above the notify level, an update
  or a known exploited finding; without either the tag is a plain count, and nothing is raised for it. High findings always count: the notify level set on
  **Operator › Security** decides only what is marked and raised. With the default, critical, an app whose fixable findings
  are all high reads a plain "12 high", or "12 high · update fixes 4" when an update exists, with no mark and no row. The tag links to the Security tab, except on the project's page, where the whole row is a
  link.
- **The Apps page's top sentence** counts outages, not findings: an app whose only items are findings counts as
  healthy. A last sentence says how many apps have updates that fix them, judging each app by its worst level: "Updates fix
  critical vulnerabilities in 3 apps.", or, when the apps differ, "Updates fix vulnerabilities in 6 apps: critical in 5, high in
  1.", and "A known exploited vulnerability in 1 app." for those no update fixes.
- **The Operator Overview's Live activity** has one line per app: when its first findings that can be acted on appear
  ("`uptime-kuma`: 9 fixable critical vulnerabilities found.") and when the last of them is gone ("Resolved: `uptime-kuma` has
  no fixable vulnerabilities left."). A package that comes or goes while the app still has findings adds no line.
- **Your notification channels** get one message for each app, service and package the needs-you list raises (a fixable
  vulnerability at or above the notify level with an update offered, or known exploited), like every other item: it names the package, its version, the advisory and the fixed
  version. `GET /v1/attention` lists them the same way, one item each. A finding in one of
  [Caravana's own images](#caravanas-own-images) is one message for the image, not one for each app and package.

The needs-you list with its row for image findings opened, an update for `api` and a known exploited finding in `web`:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/apps-home-security-dark.png">
  <img alt="Part of the Apps page: the needs-you list with a failed schedule run, then the row for image findings, opened: api has an update that fixes 2 critical packages and web has a known exploited vulnerability and no update, a link to Operator, Security, and one line per app with its counts and a See the update or Open findings button." src="images/apps-home-security-light.png" width="760">
</picture>

An app's **Security** tab:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/app-security-dark.png">
  <img alt="The Security tab of the web app, the last of its tabs, marked with a high-level diamond and the count 1, the one package that is known exploited: the scanned image, the badges 3 high, 3 fixable and 1 known exploited, when it was scanned and the database's date, the three fixable findings with their advisory, severity, package, installed version and the version that fixes it, then the opened table of all 3 findings, the Scan now and Check now buttons, and the start of the Image updates section." src="images/app-security-light.png" width="760">
</picture>

And Operator › Security, with the add-on installed:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/ops-security-dark.png">
  <img alt="Operator, Security: the installed image scanner with its version and database date, its Scan all now, Check for newer images and Remove buttons, its settings (Tell me about, Deploy check, Daily scan, Database address), and the Images table with each image, who uses it, the apps a newer image is offered to, its findings, and when it was scanned." src="images/ops-security-light.png" width="760">
</picture>

Severities are one scale: critical, high, medium, low, info (Grype's "negligible" and "unknown" are info). Each
finding has an ID that stays the same across scans, with the first and the last time a scan saw it, its EPSS score
when the database has one, and a remediation sentence. Read them all with `GET /v1/apps/{id}/scan`,
`GET /v1/apps/{id}/deployments/{deploymentId}/scan` and `GET /v1/scans`; agents can use the MCP tool
`get_app_scan`.

## Keeping images current

The scanner also looks for the fix. Every day, in the daily pass, and when you press **Check now** on an app's Security tab or
**Check for newer images** on Operator › Security, Caravana looks for a newer image of each running service (the tag points to a
new digest, or, when you turn it on per service, a newer patch or minor version), scans it before anything runs, and offers
it as **Update** when it fixes critical or high findings and adds no critical one. Apps can update on their own, in an hour you
choose, and an image you build yourself is rebuilt instead. [Keep images current](guide/operate/image-updates.md) has the rules,
the settings and the recipe for rebuilding in CI.

The API:

- `GET /v1/apps/{id}/image-updates` (`getImageUpdates`): the app's settings and the newer image of each service. View level.
  A service whose newer versions are off (no `versions` entry) and whose tag is a version has `newerVersion` when a newer one
  is out: `patch`, `minor` or both. It is a hint, never scanned and never an `update`; `GET /v1/apps/{id}/scan` (`getAppScan`)
  has the same field on each service.
- `PUT /v1/apps/{id}/image-updates/settings` (`putImageUpdateSettings`): `auto`, `hour` and `versions`. Maintain level.
- `POST /v1/apps/{id}/image-updates/check` (`checkAppImageUpdates`, 202): look for newer images of one app. Deploy level.
- `POST /v1/image-updates/check` (`checkImageUpdates`, 202): the same for every app. Admin.
- `POST /v1/apps/{id}/image-updates` (`updateImages`): deploy the newer image of the named services, or of every service that
  has one. Deploy level; a deploy token may call it for an app in its scope. `If-Match` is optional.

## Caravana's own images

Some images you did not choose: Caravana pins them by digest and runs them for you. Today the one that can appear in
this scanner is the **Caddy that serves a [static site](guide/deploy/static-sites.md)**. You can't rebuild it, so a
finding in it is not yours to fix, and Caravana treats it differently from a finding in your own image.

**Which images count as Caravana's own.** An image is matched by its digest alone: the one Caravana pins now for each of
these, or one an earlier release pinned.

| Image | What it does |
| --- | --- |
| Caddy for static sites | Serves a static site. |
| rclone for backups and sites | Uploads and downloads backups, and fetches a site's files. |
| BusyBox for service names | Lets the services of an app reach each other by name. |
| BusyBox for short runs' output | Starts the command of a schedule's run, so a command that ends at once keeps its output. |
| SQLite for SQLite file backups | Makes copies of a SQLite database. |
| Grype for image scanning | The scanner itself. |
| BuildKit for builds from Git | Builds an image from a Git repository. |
| Git for builds from Git | Clones the repository for a build. |

Only the Caddy for static sites is the image of an app's service, and the scanner reads the images of your apps'
services. The others run as helper tasks and jobs, so they never appear on an app's **Security** tab or in **Operator ›
Security**; they are checked in Caravana's own repository instead (see below). An image you set yourself, with a
`CARAVANA_*_IMAGE` [setting](guide/reference/settings.md#helper-images) or in a definition, is yours, whatever it is based on: it
is scanned and marked like any other image, unless its digest is one of Caravana's.

**What changes for a finding in one of these images:**

- The app's **Security** tab names the image above its counts: *Caravana's own image (Caddy for static sites): you can't
  change it here. Its fixes come with Caravana updates, and the site moves to the fixed image by itself.* The counts and the
  fixable list stay, so you can see what is in it, but the findings don't say to rebuild the image. The note is drawn
  only when the image has a finding; a clean image has none.
- **Nothing on the app is raised.** The tag under the app's status, its line in the needs-you list, the Security tab's mark
  and count, and the Apps page's last sentence leave these findings out. So does the history on the **Deployments** tab: an entry's count line ("1 critical · 9 high")
  counts your images only, and an entry that ran only Caravana's image has no count line.
- **Owners and admins get one needs-you item for each such image**, instead of one for every app and package. It is a
  warning whatever the severity, because the remedy is an update and not an emergency. It counts the apps that run the
  image and its fixable packages at or above the notify level, and names the worst one, and its button is **Open
  Updates**:

  > Caravana's own image `caddy@003a97808e78` (Caddy for static sites), used by 2 apps, has 11 fixable packages, the worst
  > `zlib` `1.3.2-r1` (`CVE-2022-37434`, critical). It clears when a Caravana update pins a fixed image.

  It is the last line of the closed Security row, after the app lines. When it is the only kind in the row, the row says
  *Caravana's own images have known vulnerabilities, fixed by Caravana updates.* instead of a count. Only apps that are
  running count (a stopped app doesn't), and the item goes when no running app uses the image or the image has no such
  finding left. People who aren't admins never see it, because it belongs to no app. Your notification channels get it as
  one "opened" message, and one "resolved" when it goes.
- **Operator › Security** says "Caravana's own: Caddy for static sites" under such an image in the table, and shows the same
  sentence as a banner with **Open Updates**.
- **The deploy check never refuses** an image of Caravana's own, even with **Refuse to deploy an image with a fixable
  critical finding** on, because you can't change it and refusing would block every upload of a site. The deploy goes on
  with a warning: *web's image is Caravana's own (Caddy for static sites) and has a fixable critical vulnerability. A
  Caravana update brings the fix.*

An app's Security tab for a static site, whose Caddy is Caravana's own image:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/app-security-own-image-dark.png">
  <img alt="The Security tab of the docs static site: the Caddy image, the note that it is Caravana's own image and that its fixes come with Caravana updates, two medium findings with a fix, and the All 2 findings and Scan now buttons." src="images/app-security-own-image-light.png" width="760">
</picture>

**What you do about it: update Caravana** (see [Keeping Caravana and the host up to date](guide/host/upgrade.md)). A release
that pins a fixed image brings the fix, and a static site on Caravana's image follows it: see
[Static sites](guide/deploy/static-sites.md#the-image-that-serves-it). Until then the item stays; it asks nothing of you
except to keep Caravana current. A site whose service you pointed at an image of your own is yours to rebuild.

**How Caravana watches its own pins.** Every Monday Caravana's repository scans each image above, helper images included, and
keeps one open issue that lists any fixable high or critical finding and whether the upstream image has already
moved to a fixed one. It also builds the Caddy image that serves static sites, `ghcr.io/cosmic-chimps/caravana-static`,
with only the Caddy program and a MIME types file in it, so no operating system package can have a vulnerability. Each build
is scanned before it is published, and a release that adopts a newer build moves the pin.

## Refuse to deploy a fixable critical

Operator › Security › **Refuse to deploy an image with a fixable critical finding** (`refuseFixableCritical`),
off by default. With it on, a deploy, a redeploy, a rollback, a promotion and a webhook call scan each image they
bring that has no result from the last 24 hours before Nomad gets the job, and an image with a critical finding that
has a fix fails the deploy with 422 `image_vulnerable` on `services[i].image`, unless it is one of
[Caravana's own images](#caravanas-own-images), which only warn:

```
web's image has CVE-2022-37434 (critical) in zlib 1.2.11-r3, fixed in 1.2.12-r2
```

A scan that can't be made (the database can't be downloaded, the server is short of room, the scan takes too long)
doesn't block: the deploy goes on with a warning saying the image wasn't checked.

## Security here, Updates there

Operator › Updates counts the operating system updates of your servers and names no vulnerability: those packages
belong to the server and are fixed by `apt`. Operator › Security is about what you deploy: the fix is to rebuild the image, bump its base, or press **Update** when a newer image is offered, and the advisory ID is what lets you judge whether a finding matters to your app. The
exception is [Caravana's own images](#caravanas-own-images), where the fix is a Caravana update.
