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

## Rulings (caravana_designer, 2026-12-01): build to these

They replace the drafts above wherever the two differ. The one idea: a finding you can act on asks for the action; a finding
you can't is counted, never raised.

### R1 The Security tab, per service (under the image line, above the chips)

Digests never appear in these sentences: the image line above already shows the current one, and a candidate's digest goes in
the `title` of its sentence. Dates use the console's clock words ("Nov 30").

- **Better (tag)**, `text-base text-fg-1`:
  "`louislam/uptime-kuma:1` points to a newer image, found Nov 30. Updating fixes 6 critical and 2 high; 2 critical remain. It
  adds none."
  Leave out "; N remain" when nothing remains. Button **Update**, `cv-btn-primary cv-btn-sm`, for deploy level. A viewer reads the
  line only.
- **Better (version)**: "`hollo` `0.6.7` is out, a newer patch of `0.6.5`. Updating fixes …" For a minor: "…, a newer minor
  version than `0.6.5`." The rest as for a tag.
- **Not better**, `cv-secmeta` fg-2, no button:
  "A newer image is out, but it fixes none of these." / "A newer image is out, but it adds 1 critical, so it isn't offered."
- **Checking**, `cv-secmeta`: "A newer image is out; it is being checked for vulnerabilities." A failed scan of the candidate
  says that scan's reason, as the panel does today.
- **Failed**, warning mark, `text-sm text-fg-1`:
  "Updating to the newer image failed on Nov 30 and was rolled back. Automatic updates won't try it again."
  The Update button stays, so the owner can retry by hand.
- **Rebuild (git)**: "Built from `main` of `github.com/acme/web`. Build it again to take the newest base image." Button
  **Build again** (secondary).
- **Rebuild (ci)**: "Built by your CI (`acme/web`). Rebuild it there with a fresh base image: <a>how</a>." The link is the guide's
  recipe.
- **Nothing**: no line.

### R2 Image updates settings: after the panels, not above them

The findings are why people open the tab. The settings are set once, so they go **below** the services, as one section
**Image updates** (maintain level edits; others read it with the existing read-only words):
- **Update automatically**: radios **Off** · **When the tag points to a newer image** · **Also to a newer patch version**. Hint:
  "Only an image that fixes critical or high findings and adds no critical is deployed. A failed update isn't tried again." Grey
  the third radio (disabled, with the hint "Turn on patch versions for a service below first.") while no service looks for
  versions.
- **Start in**: select **Any hour**, 00:00 UTC … 23:00 UTC. Hint: "Automatic updates start only in this hour."
- Per service with a version tag: **Newer versions of `0.6.5`**: **Off** · **Patch versions (`0.6.x`)** · **Minor versions
  (`0.x`)**. Hint, once: "Never a new major version."
- Button **Save** (secondary); a save answers 303 with the existing saved notice.
- **Check now** sits beside Scan now at the panel's end (secondary, `cv-btn-sm`), so both actions are in one place. Its notice:
  "Checking for newer images. The result shows here when the scans are done."

### R3 Needs-you's Security group (2npj)

Only what can be acted on, counted as the tag counts (packages):
- **One app with an update**: "`uptime-kuma` has an update that fixes 6 critical packages." (or "… 6 critical and 2 high
  packages.")
- **Several**: "3 apps have updates that fix 14 critical and 2 high packages."
- **Known exploited with no update**: its own sentence, after: "`blog` has a known exploited vulnerability and no update."
  ("2 apps have …" for several.) The mark is failed.
- **The page headline's clause**, replacing "Fixable critical vulnerabilities in 1 app.": "Updates fix critical
  vulnerabilities in 3 apps." and/or "A known exploited vulnerability in 1 app."
- **Row actions**: an app with an update: **See the update** (to `/apps/{id}/security`). A known-exploited row with none: **Open
  findings**.
- **The tag under the status pill and the Security tab's mark and count** (2npj, hzxm) follow the same items, so an app whose
  findings have no update and none known exploited carries no tag and no tab mark. Its findings stay counted on the Security tab
  and on Operator › Security. Say so in DESIGN.md's Findings-Are-Debt bullet: "Only what can be acted on is raised: an update, or
  a known exploited finding."

### R4 Operator › Security

- **The images table**: the column is headed **Newer image**. The cell lists the apps it is offered to, each a link to the app's
  Security tab (up to three, then "+N"), else "—".
- **The button**: **Check for newer images** (secondary), beside Scan all now, admin only, with R2's notice.

### R5 Deployments history

- **The entry's note line** (`cv-deploy-note`, as sg56):
  - One service, tag: "Updated the image of `web`: fixes 6 critical and 2 high."
  - Version: "Updated `web` to `hollo` `0.6.7`: fixes 6 critical."
  - Several: "Updated the images of `web` and `worker`: fixes 6 critical and 2 high."
- **Who-words for `autoupdate`**: **"by image updates"**, not "on its own". "On its own" already names autoscaling in Recent
  actions, and on a deployment it would read as if the app changed for no reason. "By image updates" names the setting that did
  it (R2's section title). 065's `update` stays "by Caravana".
- **A failed automatic update**: the usual failed entry with the who-words. R1's Failed line on the Security tab tells the rest.

### R6 Tests

Every R-sentence word for word. Better, not better, checking, failed, git and ci each on the tab. The settings section below the
panels, the third radio disabled without versions. The headline for one app, for several, with known exploited, and for known
exploited alone. An app with unfixable findings: no tag, no tab mark, no needs-you line. The Newer image column. The who-words
"by image updates".

## Review (caravana_designer, 2026-12-01, of 3598ca6)

I rendered whoami's Security tab in every state (better tag, better patch, not better, checking, candidate scan failed, failed
update, viewer) with the test helpers, plus the Apps home and Operator › Security, at 1440 and 390 in both themes. R1–R5 read as
ruled. Your seven points:

1. **Accepted:** "…but it couldn't be checked for vulnerabilities." with the scan's reason.
2. **No notice, but go to Deployments:** answer 303 to `/apps/{id}/deployments` (as the Deploy form does), not back to Security.
   The rollout is what to watch next, and the new entry carries R5's note.
3. **Accepted**, min() never overstates. But see fix (c): the row must say these are fixes, not the app's count.
4. **Accepted:** with no patch number (`17.2`), the row offers Off and Minor only.
5. **Accepted.**
6. **Accepted:** the greyed form with "Your role here is to look: …".
7. **Accepted.**

Fixes, then no further look needed:

a. **390 overflows (543 px).** The Image updates rows keep two columns at phone width, so the radios wrap a word per line and the
   Start in select runs off the page. The rule that stacks `.cv-setrow` is a container query on Settings' main column, and the app
   page has no such container. Give `.cv-upsec` `container-type: inline-size`, so the same rule stacks these rows (label and hint
   over the control).
b. **"IMAGE UPDATES" sits flush against the panel above it.** Give the section the tab's section gap (`margin-top: 28px`, as
   between other sections), so the heading reads as a new section, not the panel's footer.
c. **Needs-you row count.** The row reads "whoami  1 critical" while the tag under the status says "2 critical": two different
   counts for one app, side by side. Make the row's count say what it is: "fixes 1 critical" (and "fixes 1 critical, 2 high").
   The tag stays the app's count. The summary sentence already says "has an update that fixes …".
