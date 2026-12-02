# Keep images current

Images collect known vulnerabilities after you deploy them, and the fix is usually a newer image that its authors already
published. Caravana looks for that newer image every day, scans it before anything runs, and offers it on the app's
**Security** tab when it fixes critical or high findings and adds no critical one. You press **Update**, or you let Caravana
do it on its own. Images you build yourself are not updated this way: they are rebuilt, and this page shows how.

You need the [image scanner](../../image-scanning.md) installed. It is what scans the newer image, so without it nothing here
exists: there is no **Security** tab and the check is refused.

## What counts as a newer image

Caravana looks at each service of an app's live version and finds one of two kinds of newer image.

- **The tag moved.** Your image is `ghcr.io/acme/web:1.8`, `postgres:17-alpine` or `latest`, and the registry now answers a
  different digest for that tag than the one you run. This is on for every service.
- **A newer version.** Your tag is a version, such as `2.4.0`, and the registry has `2.4.1`. This is off until you turn it on
  for a service (see [Automatic updates](#automatic-updates-and-settings)). It wins over a moved tag. While it is off,
  Caravana still tells you that a newer version is out (see
  [A newer version while newer versions are off](#a-newer-version-while-newer-versions-are-off)).

A tag is a version when it is `MAJOR`, `MAJOR.MINOR` or `MAJOR.MINOR.PATCH`, with an optional `v` in front and an optional suffix
after a dash (`8.3.2-trixie`, `v26.9.4`). `latest`, `main`, a date written as one number (`20261130`) and a tag with four numbers
or with a leading zero in a number (`24.04`, `2026.01.05`) are not; a dotted date without leading zeros, such as `2026.11.28`,
reads as a version. The newer tag keeps the shape: the same `v`, the same number of numbers and the very same suffix, so
`2.4.0-alpine` is offered `2.4.1-alpine`, never `2.4.1`. **Patch versions** (`2.4.x`) need three numbers; **minor versions**
(`2.x`) take a higher minor or patch. A tag with one number, such as `17`, only moves. Never a new major version, and never a
pre-release (`rc`, `beta`, `alpha`, `pre`, `dev`, `snapshot`, `preview`, `nightly` or `canary` in the suffix).

Caravana reads the tag list (up to 20,000 tags) from the image's own registry, Docker Hub, `ghcr.io` or any that answers the
standard list, with the credentials in **Settings › Registries** for a private one (see [Private registries](../deploy/registries.md)).

There is no newer image for a service whose image is pinned by a digest, that is built from Git or by your CI (below), or that
is one of [Caravana's own images](../../image-scanning.md#caravanas-own-images), such as the Caddy of a static site. Caravana
skips an app that is stopped or has no healthy version, and leaves an app alone while a deploy is running or failed after the
live version.

## When it looks

Once a day, in the scanner's daily pass (**Operator › Security › Daily scan**, 04:00 UTC unless you changed it), and when you
ask: **Check now** at the end of the services' panel on the app's **Security** tab, beside **Scan now** (deploy level; a
[static site](../deploy/static-sites.md) has neither it nor the **Image updates** section, since Caravana moves its image), or **Check for newer images** on **Operator › Security** for every app (admin). Either says
"Checking for newer images. The result shows here when the scans are done." One check runs at a time; asking while one runs
changes nothing.

## How a newer image is judged

The newer image is scanned from its registry first, so a candidate can take a few minutes. Its findings are compared with the
live image's, advisory by advisory and package by package, and it is **offered** when it fixes at least one critical or high
finding that has a fix, and adds no critical finding the live image doesn't have. New high findings don't stop it; the sentence
counts them. The judgement is made again on every read, so a rescan of either image moves it.

## Where you see it, and Update

On the app's **Security** tab, under a service's image, one line is about its newer image. When it is offered, **Update** is
under it:

> `ghcr.io/acme/web:1.8` points to a newer image, found Nov 30. Updating fixes 6 critical and 2 high; 2 critical remain. It adds none.

> `api` `2.4.1` is out, a newer patch of `2.4.0`. Updating fixes 2 critical. It adds none.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-security-update-dark.png">
  <img alt="The Security tab of the api service: a line saying api 2.4.1 is out, a newer patch of 2.4.0, and that updating fixes 2 critical and adds none, the Update button, the two critical findings with their fixes, and the Scan now and Check now buttons." src="../../images/app-security-update-light.png" width="760">
</picture>

The other lines don't offer an update: "A newer image is out; it is being checked for vulnerabilities." (or "…, but it couldn't be checked
for vulnerabilities." with the reason), "A newer image is out, but it fixes none of these.", "A newer image is out, but it adds 1
critical, so it isn't offered.", and ◆ "Updating to the newer image failed on Nov 30 and was rolled back. Automatic updates won't
try it again." (**Update** stays on that one, to try it again by hand.)

**Update** needs the deploy level on the app (see [People and roles](../../people.md)). It deploys exactly the digest that was
scanned, not whatever the tag points at now, and replaces only that service's copies; the other services keep their digests. With
a version, the service's image in the app becomes the newer tag; with a moved tag, it stays as you wrote it. The rollout is the
usual health-checked one and reverts on failure (see [How a deploy works](../deploy/rollback.md)). The history says "Updated the
image of `web`: fixes 6 critical and 2 high.". Pressing **Update** takes you to the app's **Deployments** tab, where the rollout
shows. **Update** is refused while another deployment of the app is pending or running, or while its newest deployment failed
and wasn't an image update (deploy the app healthy first). If the app keeps a
[Compose file](../deploy/compose.md), the `image:` line is rewritten and the file is kept; when the file can't take the new image
(a variable, an alias), **Update** says so and changes nothing. With
[Refuse to deploy an image with a fixable critical finding](../../image-scanning.md#refuse-to-deploy-a-fixable-critical) on, an
update is refused when any image of the app, not only the updated one, has a fixable critical finding.

## A newer version while newer versions are off

A tag such as `2.19.1` never moves, so with **Newer versions of** `2.19.1` set to **Off** there is no newer image to offer, however
old the image gets. So that you still hear about it, every check also reads the tag list of each such service and notes the
newest patch of your version and the newest higher minor version of the same major. When there is one, the **Security** tab
says so in one quiet line under the service's image, after any line about a newer image and its **Update** button. For a `search`
service that runs `opensearchproject/opensearch:2.19.1`:

> `opensearch` `2.19.2` is out, a newer patch of `2.19.1`, but it isn't scanned or offered while newer versions are off. Turn on patch versions.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-security-newer-version-dark.png">
  <img alt="The Security tab of the search service: under its image, a line saying opensearch 2.19.2 is out, a newer patch of 2.19.1, but it isn't scanned or offered while newer versions are off, with a Turn on patch versions link, then its one critical finding and the Scan now and Check now buttons." src="../../images/app-security-newer-version-light.png" width="760">
</picture>

When only a higher minor version is out (say a service on `2.17.0` when `2.18.0` is out), the line reads "`opensearch` `2.18.0` is
out, a newer minor version than `2.17.0`, but it isn't scanned or offered while newer versions are off. Turn on minor
versions." When both are out, it names both: "`opensearch` `2.17.1` is out, a newer patch of `2.17.0`, and `2.18.0`, a newer
minor version; neither is scanned or offered while newer versions are off. Turn on patch versions."

**Turn on patch versions** (or **Turn on minor versions**) jumps to that service's **Newer versions of** row in the
**Image updates** section of the same tab, where you choose **Patch versions** or **Minor versions** and press **Save**. The
link is there for people who maintain the app; everyone else reads the line without it. The line goes as soon as the
versions are on, and the next check scans the newer version and judges it like any newer image.

The line is only a hint. The newer version is not scanned, so Caravana doesn't know whether it fixes anything, and it is
not offered: there is no **Update** button, no mark on the Apps page or on the tab, no needs-you item and no notification.

The rules for what counts are those of [What counts as a newer image](#what-counts-as-a-newer-image): the newer tag keeps
your tag's shape, and it is never a new major version or a pre-release. A tag with two numbers (`16.4`) can only get the
minor line. There is no line for a tag with one number (`17`), for a tag that isn't a version (`latest`, `main`), for an image
pinned by a digest, for an image built from Git or by your CI, for one of Caravana's own images, or for an app that is
stopped or has no healthy version. The line goes away when you change the service's image or tag, and a check removes it
once you run the newest version.

## Automatic updates and settings

Below the services, the **Image updates** section holds the app's choices. People who maintain the app change them; others see
them greyed.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-security-image-updates-dark.png">
  <img alt="The Image updates section of the api app: Update automatically set to When the tag points to a newer image, Start in 03:00 UTC, Newer versions of 2.4.0 set to Patch versions (2.4.x), and a Save button." src="../../images/app-security-image-updates-light.png" width="760">
</picture>

- **Update automatically**: **Off** (the default), **When the tag points to a newer image**, or **Also to a newer patch version**
  (greyed until a service looks for newer versions).
- **Start in**: **Any hour**, or one hour from **00:00 UTC** to **23:00 UTC**. Automatic updates start only in that hour.
- **Newer versions of** `2.4.0` (with "in `api`" added when the app has several services), for each service whose tag is a
  version: **Off**, **Patch versions** (`2.4.x`) or **Minor versions** (`2.x`).

The options combine like this:

- A minor version is offered on the tab and never applied automatically. A service on **Minor versions** gets a minor candidate
  even when the newest tag is only a higher patch.
- A newer version wins over a moved tag. With **When the tag points to a newer image** and a service on **Patch versions**, a
  newer patch version is offered but not applied automatically, and while it exists the moved tag is not a candidate for that
  service.
- A tag with two numbers (`16.4`) has no **Patch versions** choice. A tag with one number (`17`) has only **Off** and **Minor
  versions**, which finds nothing. A pre-release tag has no row.
- A service left on **Off** is still watched for a newer version, which the tab tells you about without scanning or offering
  it (see [A newer version while newer versions are off](#a-newer-version-while-newer-versions-are-off)).

Caravana updates on its own only an offered image, in an app that isn't stopped and has no other deployment in the way (one
pending or running, or a failed deploy that wasn't an image update), one app at a time and at most once an hour per app. With
the deploy check on, it leaves the app alone while any image the update would deploy, the newer one or one a service keeps,
has a fixable critical finding; press **Update** and the Security tab says why. The history says **by image updates**, and the
successful or failed deploy notification ends "started by image updates" (see [Notifications](notifications.md)). A failed
update is reverted like any deploy, and Caravana never applies that image again on its own. It goes on looking for a newer
one, and you may press **Update** to try the failed one again.

## What needs you

An image with a fix is raised on the [needs-you list](monitoring.md#image-findings) only when you can act on it: an update is offered
for the service, or a finding in the package is known to be exploited. Every other finding stays counted on the **Security** tab
and on **Operator › Security**, and in the tag under the app's status, which then has no mark; it opens no item and no
notification. Neither does a
[newer version found while newer versions are off](#a-newer-version-while-newer-versions-are-off).

- ■ "`api` has an update that fixes 2 critical packages." (or "3 apps have updates that fix 14 critical and 2 high packages."),
  with **See the update**. It is ◆ when the update fixes only high packages.
- ■ "`web` has a known exploited vulnerability and no update.", with **Open findings**.

Only packages at or above **Operator › Security › Tell me about** (critical by default) count. That page also has a **Newer
image** column linking to the apps an image is offered to.

## Apps built from Git

An image you build is not "updated": it is rebuilt, which is how it takes a new base image. For a service built from a
[Git repository](../../building-from-git.md) the Security tab says "Built from `main` of `github.com/acme/web`. Build it again to
take the newest base image." and offers **Build again**, which deploys the app as stored and builds the branch's newest
commit. Every build looks every `FROM` up in its registry again, as `docker build --pull` does, so a base image that moved
is taken even when your commit did not.

## Rebuild in CI

**What a rebuild is, and why you need one.** An image you build yourself (`ghcr.io/acme/web`) has nobody upstream publishing a
newer version of it, so there is no newer image for Caravana to offer and no **Update** button. Yet most of what the scanner
finds in it is not your code. It comes from the image your Dockerfile starts from, the `FROM` line: the operating system's
packages and the language runtime (.NET, Node, Go). Whoever publishes that base image patches it all the time, but your image
holds the copy it took on the day it was built. It gets the fixes only when it is built again.

So "rebuild in CI" means: run your build once more, so it starts from today's base image, then deploy the result. Nothing in
your code has to change. Three things make it work:

- **Pull the base image.** Build with `docker build --pull`, or `pull: true` in `docker/build-push-action`. Without it the
  runner may reuse a base image it already has, and the rebuild fixes nothing.
- **Do it on a timer.** A weekly `schedule:` in the workflow rebuilds without anyone having to remember.
- **Deploy what you built**, by its digest, as the recipe below does.

An example. The `web` app of `shop` shows 4 critical and 11 high findings, all in the operating system's packages. Its
weekly rebuild runs, takes a fresh base, deploys, and the next scan shows none. The same project's `db` runs the official
`postgres` image and still shows 2 critical, in a small helper program that ships inside that image. You can't rebuild
someone else's image: those findings go when its publishers build it again, which is when Caravana finds a newer image and
offers **Update**. Until then there is no button, and nothing for you to do but wait or choose another tag.

When your CI builds and pushes the image (see [From CI](../deploy/ci.md)), Caravana can't see its base image move, which is why
the rebuild is yours to schedule. The Security tab says "Built by your CI (`acme/web`). Rebuild it there with a fresh base image:" with a link to
this section. Caravana knows a service is built by CI when its live deployment came from a CI run that named a repository and
the image's name ends like the repository's (`ghcr.io/acme/web` for `acme/web`).

This GitHub Actions workflow rebuilds every Monday, pulls the newest base image, pushes to `ghcr.io` and deploys the digest it
pushed. It needs a deploy token for the app in a repository secret named `CARAVANA_TOKEN` (see
[Deploy tokens](../deploy/ci.md#deploy-tokens)). *As of writing, not checked live.*

```yaml
name: Rebuild
on:
  schedule:
    - cron: '17 4 * * 1'   # Mondays, 04:17 UTC
  workflow_dispatch:
jobs:
  rebuild:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      packages: write
    steps:
      - uses: actions/checkout@v7
      - uses: docker/login-action@v4
        with:
          registry: ghcr.io
          username: ${{ github.actor }}
          password: ${{ secrets.GITHUB_TOKEN }}
      - id: build
        uses: docker/build-push-action@v7
        with:
          context: .
          pull: true          # the newest base image, as docker build --pull
          push: true
          tags: ghcr.io/${{ github.repository }}:latest
      - uses: Cosmic-Chimps/caravana-action@v1
        with:
          url: https://caravana.example.com
          token: ${{ secrets.CARAVANA_TOKEN }}
          project: shop
          environment: production
          name: web
          image: ghcr.io/${{ github.repository }}@${{ steps.build.outputs.digest }}
```

For GitLab CI and Bitbucket Pipelines, [The remote CLI](../../cli.md) has a pipeline for each to start from (build, push, then
`caravana deploy`); add `--pull` to its `docker build` and run it on a schedule.

Caravana doesn't start your CI itself: that would need a token with write access to your repository, which it doesn't hold and
shouldn't, and a scheduled rebuild covers the need.

## What it doesn't do

It never changes a major version, never deploys an image that wasn't scanned, never starts your CI, and does nothing while the
scanner isn't installed. A newer release that fixes none of your findings isn't offered, and a newer version found while a
service's newer versions are off is only told, never scanned or offered. The API is listed in
[Image scanning](../../image-scanning.md#keeping-images-current).

## See also

- [Image scanning](../../image-scanning.md): installing the scanner, what is scanned and when.
- [Monitoring](monitoring.md), [From CI](../deploy/ci.md) and [Build from a Git repository](../../building-from-git.md)
