# A static site

A landing page, an exported docs folder or the `dist/` of a front-end build needs no image. Upload one HTML file, a
`.zip` or a `.tar.gz`, and Caravana serves it with Caddy at a domain of your choice, with HTTPS.

The site is kept in one of your **backup destinations**, so you need one first: see
[Backups and restore](../operate/backups.md) and [Backup destinations and copies](../../backup-destinations.md). Without
one, the **Static site** tab says so and draws no form.

## Make the site

Open **New app** and choose the **Static site** tab. It is the fifth of six, after **Build from Git**.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/new-app-static-dark.png">
  <img alt="The New app page on the Static site tab: name, project and environment, a file chooser for the site, domain, a Single-page app checkbox and the Upload and deploy button." src="../../images/new-app-static-light.png" width="760">
</picture>

1. Type a **Name**: lowercase letters, digits and dashes, at most 31 characters.
2. Choose the **Project and environment**. It is drawn only when you have more than one environment.
3. Under **Site**, choose the file.
4. Type the **Domain**. It is required here, because a site has no other way to be reached. Caravana sets up HTTPS for it.
5. Tick **Single-page app** if the site routes in the browser (see [How it is served](#how-it-is-served)).
6. With more than one backup destination, a **Kept in** select appears. It starts on the project's destination, or else the
   default one, which says **(default)** after its name.
7. Press **Upload and deploy**, and keep the page open: a large upload takes a while.

You land on the app's **Deployments** tab and watch the rollout. A refusal of the file comes back at the **Site** field; any
other comes at its own field or at the top of the form. Either way the browser does not keep a chosen file, so choose it again. With no backup destination the tab shows *A static site is kept
in a backup destination's bucket, and there is none yet*, and an admin gets a link to **Settings › Backup storage**.

## What you can upload

Three kinds of file. A zip and a tar.gz are told apart by their first bytes, not by their name:

- **One HTML file.** It becomes `index.html`.
- **A `.zip`.**
- **A `.tar.gz`** (a `.tgz` is the same).

If every file is inside one top-level folder, as in a zip of `dist/`, the folder is unwrapped, so the site serves as if you
had zipped its content. A macOS `__MACOSX` folder is left out, with a warning.

| Limit | Value |
| --- | --- |
| Uploaded | 50 MB, and the packed site 50 MB too |
| Unpacked | 200 MB |
| Entries (files and folders) | 10 000 |
| One entry | over 1 MB it may not unpack to more than 100 times its packed size (in a `.tar.gz`, 100 times the archive read so far) |

An upload that breaks a rule is refused before anything is stored, and the message names the entry:

- a path that climbs out (`"../x" climbs out of the site's folder.`), an absolute path, a backslash in a name;
- a symbolic link, a hard link or anything that is not a regular file or a folder (*is a symbolic link: a site holds files and
  folders only.*);
- *The upload is more than 50 MB.*, *makes the site more than 200 MB once unpacked.*, *The archive has more than 10000
  entries.* and *unpacks to more than 100 times its size in the archive.*;
- an encrypted zip, two entries at one path, and an upload that is not an HTML file, a zip or a tar.gz.

A site with no `index.html` at its top is deployed with a warning: *The site has no index.html at its root: its address
answers 404 until it has one.*

## How it is served

Caddy listens inside the app and Traefik puts HTTPS in front of it, as for any app. What it does:

- `/` opens `index.html`, and so does a folder's own `index.html`. No directory listing is configured.
- A path with no file answers 404, with the site's `404.html` when it has one.
- With **Single-page app**, a path with no file serves `/index.html` instead, so the browser's router takes over. Files and
  folders that exist still serve themselves.
- Responses are compressed (gzip or zstd) when the browser asks.

The Caddyfile has nothing else: no redirect rules of yours, no custom headers, and nothing that would open `about.html` for
`/about`. The app's health
check is `/.well-known/caravana-health`, which Caddy answers itself, so a site with no `index.html` still passes it. One copy runs by
default, with 100 MHz and 64 MB reserved and a burst up to 256 MB. The helper that fetches the site reserves another 50 MHz and
64 MB for as long as the copy lives, so a copy takes 150 MHz and 128 MB of the server's room. Change copies and memory on **Configure › Services**; each
copy fetches the site for itself.

## Upload a new version

Open the app's **Deployments** tab. The **Deploy** panel says *Live: site a1b2c3d4 · 176 KB · 12 files.* and has the **Site**
file, the **Single-page app** checkbox and **Upload and deploy**. Each upload is a deploy: it is health checked, the old
version keeps serving until the new copy passes, and a failure goes back.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-static-deployments-dark.png">
  <img alt="The Deployments tab of the docs site: the Deploy panel with the live site and the upload form, and a history of three deployments, each with Redeploy this version and a line such as site a1b2c3d4 · 176 KB · 12 files." src="../../images/app-static-deployments-light.png" width="760">
</picture>

A history entry names the site instead of an image: `site a1b2c3d4 · 176 KB · 12 files`, the first eight digits of the
archive's SHA-256. The same files always make the same archive, so uploading them again restarts nothing and
makes no new version: the history gets one more entry, which ends healthy at once.

**Redeploy this version** goes back to an earlier upload, as in [How a deploy works](rollback.md). It only works while that
version's files are still kept (see below); otherwise the deploy is refused: the entry opens with *This version's site was
removed from main: only the newest 3 versions are kept.* (the number is the one the clean-up keeps; the API answers `409`
`site_archive_missing` with the same sentence). If the bucket cannot be asked, nothing is deployed and the entry says *Caravana
couldn't check the site in the backup destination "main" (it didn't answer).* (`502` `site_store_unavailable` in the API).

**Configure › Source** shows the site read-only: **Site**, **Size**, **Kept in** and **Unknown paths**, with an **Upload a new
version** link to the Deployments tab.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-static-source-dark.png">
  <img alt="Configure › Source of the docs site: the site's version, its size and file count, the destination it is kept in, and what an unknown path does, with Upload a new version below." src="../../images/app-static-source-light.png" width="760">
</picture>

## Where the site is kept

Caravana stores the site as one archive in the backup destination's bucket, at `<prefix>/_sites/<app ID>/<sha256>.tar.gz`, and
keeps no copy of its own. Every time a copy starts, a small helper task downloads the archive, checks it against the SHA-256 the
app's definition holds, and unpacks it for Caddy. So a copy that starts on another server, or restarts while Caravana is down,
still serves the site, provided the bucket answers. If the object is gone or damaged the copy does not start (the helper prints one line, such as
*the downloaded site does not match its checksum*), so a restart fails; a deploy whose copies cannot fetch the site never becomes ● healthy.

The helper holds the destination's key in a variable only it can read, on whichever server the copy runs. Caddy cannot read it,
and it is in no job, export or page. Because every copy holds a key that can read and write the bucket, give a destination you
use for sites a key limited to that one bucket. When you save the destination with another key, Caravana gives it to every
site at once, without a deploy: a copy that is running already has its files, and uses the key the next time it starts. The servers that run a site must be able to reach the bucket, and they pull the
Caddy image the first time (see [The image that serves it](#the-image-that-serves-it)).

Which destination: for a new site, the one you choose under **Kept in**, else the project's, else the default. A site that
exists stays where it is, unless `--destination` (or the API's `destination`) names another. A destination that holds a site cannot be removed.

The newest versions keep their files: the live one, any deploy still running, and the newest healthy deployments, as many as the
image clean-up keeps (**Keep the images of the last N deployments of each app** on a server's page, 3 by default; see
[Reclaim space](../../reclaim-space.md)). Older archives are deleted when a deployment ends, once they are more than 10 minutes old. **Delete app…** deletes all of the
app's archives, in the background once the app is deleted. An archive that can't be deleted then stays in the bucket,
and Caravana's log says so.

## The image that serves it

The Caddy image is Caravana's choice, not yours. Caravana pins it by digest, and its findings are treated as Caravana's own,
not as yours to fix: see [Caravana's own images](../../image-scanning.md#caravanas-own-images). A site on that image follows
it:

- **Every deploy takes the current image.** An upload, an edit, a redeploy, a rollback (it brings back the version's files,
  not its old image), a promotion and **Copy to** all put the site on the image Caravana serves sites with at that moment.
  The deployment's warnings say so when the image changed: *Caravana moved the site to its updated image for static sites:
  `<new image>`, was `<old image>`.* (when the image is one you set with `CARAVANA_STATIC_IMAGE`: *Caravana moved the site to the
  image this installation sets for static sites: …*)
- **After an update, Caravana redeploys the sites itself.** A minute after it starts, Caravana redeploys each running site
  that is still on an earlier image of its own, one after the other. The history entry says *by Caravana*, and the note
  under it is the sentence above. Your files, domains and settings stay; only the image under them changes. Like any
  upload, it is a rollout that keeps the old copy serving until the new one passes its health check, so the site
  doesn't go down. A site that is stopped, one whose newest deploy didn't end healthy and one made with an image of your own
  are left alone. If the redeploy fails it goes back like any deploy, shows on the needs-you list, and is tried again the
  next time Caravana starts. Your notification channels get the usual deploy message, "started by Caravana".
- **The stored site changes with it**, so its revision moves: a deploy from CI that holds the earlier revision with
  `If-Match` is answered once with `412` (`app_changed`) and reads the app again (see
  [The HTTP API](../reference/api.md)).

`CARAVANA_STATIC_IMAGE` (see [Settings](../reference/settings.md#helper-images)) changes the image Caravana serves sites
with. A new site is made with it, and a site that is on Caravana's own image moves to it, at its next deploy or by
itself a minute after Caravana starts with the setting; a site that already runs an image of yours keeps it, whatever the
setting says later.

## Domains, Team only, previews, promotion

A site is an ordinary app: its domain is on **Configure › Domains** (see [Domains and HTTPS](../configure/domains.md)),
where **Team only** and the other options work as for any app. **Copy to** and **Promote to** take the site along, and
Caravana copies its archive into the target app's own folder (see [Projects and environments](../operate/projects.md)).
[Previews](../../previews.md) copy an app, so they take the site too, but the GitHub Action's `preview` mode does not
accept `site`. Uploading a new version needs the deploy right on the app's environment;
making the app, adding a domain, or changing **Single-page app**, needs maintain (see [People](../../people.md)).

## From the command line and CI

```bash
caravana deploy shop--production--docs --site dist --domain docs.example.com --single-page --wait
caravana deploy shop--staging--landing --site hotel-landing.html
```

`--site` takes a file or a folder (the command packs a folder, and refuses a symbolic link). `--domain <host>` is the
address a new site is served at; on a site that exists it adds the domain beside the ones the site has, and never replaces or
removes one. A domain the site already has changes nothing, so the same command can run on every push: only the run that
makes the app or adds the domain needs maintain. `--single-page`
turns the setting on and `--single-page=false` off; left out, a stored site keeps its choice. `--destination <name>` picks the
backup destination. See [The remote CLI](../../cli.md#static-sites).

The API takes the file itself, not JSON. A new ID makes the app, served at `domain` when you send it:

```bash
curl -fsS -X PUT -H "Authorization: Bearer $CARAVANA_TOKEN" \
  -H "Content-Type: application/zip" -H 'If-None-Match: *' \
  --data-binary @site.zip \
  "$CARAVANA_URL/v1/apps/shop--production--docs/site?domain=docs.example.com&singlePage=true"
```

Send `If-Match` with the app's revision to replace a stored site (see [The HTTP API](../reference/api.md)). The content type is
`text/html`, `application/zip`, `application/gzip` (or `application/x-gzip`, `application/x-tar+gzip`) or
`application/octet-stream`; any other is `415 unsupported_media_type`. A refused site is `422 site_refused`, an upload
over 50 MB `413 site_too_large`, no destination `409 no_backup_destination`, and an app that is not a site `409 not_a_site`.
The `domain` is lowercased (`Docs.Example.com` is taken as `docs.example.com`). Every refusal about it is on the field
`domain`: no value, two values or one that isn't a host name is `400 invalid_field`, a host another app has is
`409 domain_taken`, a host under a [connected DNS zone](../../dns-providers.md) whose record points elsewhere is
`409 dns_record_exists`, and adding a domain without maintain is `403 not_allowed`. Under a connected zone with no record,
Caravana makes the record, so the site is reachable with no step of yours. A deploy token can upload for an app in its scope, and
make it with a domain when the person who made the token has maintain there. A domain sent to a site that has it changes
nothing; to change or remove domains, use **Configure › Domains**, or send the app to `deployApp` with `domains` set.

The GitHub Action has two inputs for it, `site` (a file or a folder, packed for you) and `single-page`, which cannot be
combined with `image`, `definition` or `preview`. They are in a release of the action after v1.2.0, so check its README for the
first release that has the `site` input:

```yaml
- uses: Cosmic-Chimps/caravana-action@v1
  with:
    url: https://caravana.example.com
    token: ${{ secrets.CARAVANA_TOKEN }}
    project: shop
    environment: staging
    name: docs
    site: dist
    single-page: true
```

## What it does not do

- No server-side code, no `_redirects` or `_headers` file, and you cannot edit the Caddyfile.
- No build: build `dist/` yourself, in CI or on your machine, then upload it.
- One site per app. A Compose app cannot take an upload (`not_a_site`), and a site cannot sit in a Compose app.
- No way to serve without a bucket.

## Next

- [Domains and HTTPS](../configure/domains.md): put the site at its address.
- [From CI](ci.md): upload on every push.
- [How a deploy works](rollback.md): history and rollback.
