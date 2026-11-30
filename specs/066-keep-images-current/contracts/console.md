# 066 Console contract (draft for the designer)

The words below are drafts; the designer rules them. Existing parts only (DESIGN.md), no new colour, forms work without JavaScript.

## 1. The app's Security tab (`/apps/{id}/security`)

Per service panel, under the image line and above the findings:

- **An update exists (Better)**: one line and a button.
  "`louislam/uptime-kuma:1` has a newer image (`sha256:4f1c…`, found Nov 30): it fixes 6 of 8 critical and 2 high, adds none."
  Button **Update** (a form posting to `POST /apps/{id}/image-updates` with `service` and the page's `revision`); a deployer sees it,
  a viewer reads the line. For a version candidate: "`hollo` `0.6.7` is out (same patch line as `0.6.5`): it fixes …". A `minor`
  candidate says "minor line".
- **A candidate that isn't better**: muted line "A newer image exists (`sha256:…`) but it fixes none of these." or "…but it adds 1
  critical." No button.
- **A candidate being checked**: "Checking the newer image `sha256:…`…" (the scan is queued or running).
- **A failed update**: "Updating to `sha256:…` failed on Nov 30; it isn't tried again on its own." (the Update button stays for a
  manual retry).
- **Rebuild (git)**: "This image is built from `main` of `github.com/acme/web`: build it again to take the newest base image."
  Button **Build again** (the existing Deploy of a built app).
- **Rebuild (ci)**: "This image comes from CI (`acme/web`): rebuild it there with a fresh base. How" (link to the guide's recipe).
- **No candidate, no rebuild**: nothing new (the findings as today).

Above the panels, the **Image updates** settings (maintain level; read-only for others):
- "Update images on their own": Off / When the tag moves / When the tag moves or a newer patch version is out.
- "Only during" hour select (Any hour, 00:00–23:00 UTC).
- Per service with a version tag: "Look for newer versions of `0.6.5`": Off / Patch versions (0.6.x) / Minor versions (0.x).
- **Check now** (posts `POST /apps/{id}/image-updates/check`, 303 back).

## 2. Needs-you's Security group (2npj)

The group lists only what can be acted on (plan D11). Headline drafts:
- updates only: "3 apps can be updated to fix 14 critical and 2 high."
- with known exploited and no update: "… 1 app has a known exploited vulnerability with no newer image."
- one app: "`uptime-kuma` can be updated to fix 6 critical."
Each app row's action is **Open findings** (as today). The headline's old form ("have fixable vulnerabilities") is gone: an app with
findings and no update isn't in the group.

## 3. Operator › Security (`/ops/security`)

The images table gains a column "Update": "newer image for 2 apps" linking to the first app's Security tab, or "—". A **Check for
newer images** button (admin) next to Scan now (`POST /ops/security/image-updates/check`).

## 4. Deployments history

An entry with `imageUpdate`: "Updated the image of `web`: fixes 6 critical and 2 high." Who-words for trigger `autoupdate`:
"on its own" (as task v5n2 asks; 065's `update` stays "by Caravana").
