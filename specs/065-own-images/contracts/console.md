# 065 Console contract: Caravana's own images

Drafted by the builder for the designer's ruling (task `npwk`, plan D1, D5, D6). Every sentence below is a proposal. A ruling
replaces it here, and the build follows this file.

## §1 Names of Caravana's images (`OwnImage.Name`)

Used after "Caravana's own image" and in Operator › Security. Each one says what the image does in Caravana, not what product it is.

| Role | Name |
| --- | --- |
| static | Caddy for static sites |
| backup | rclone for backups and sites |
| names | BusyBox for service names |
| sqlite | SQLite for SQLite backups |
| scanner | Grype, the image scanner |
| builder | BuildKit for builds from Git |
| git | Git for builds from Git |

Only `static` is ever an app's scanned image today. The others appear only in the weekly check's issue (D2), which is GitHub, not the
console.

## §2 Findings in a Caravana image

**An app's Security tab** (`security-region`). Under the head line (`web caddy@003a97808e78`), before the chips:

> This is Caravana's own image (Caddy for static sites): a Caravana update brings the fix.

- `cv-secmeta`, fg-2, one line.
- Each row of the Fixable list loses "Upgrade … and rebuild the image." (`Remediation` is "A Caravana update brings the fix.", which
  would repeat the note, so the template doesn't draw it when the note is there).
- The chips and "N fixable in all" stay: the fixable count stays visible.

**The app's tag under its status, and its line in the needs-you Security group.** Not raised by findings in Caravana's images. The
app has nothing the owner can do. *Ruling needed: none at all (proposed), or a quiet fg-2 tag "Caravana image: N fixable".*

**The needs-you list, for admins.** One item per Caravana image (kind `caravana_image_vulnerable`), level warning, inside the closed
Security `<details>` as its last line, after the app lines:

> Caravana's own image `caddy@003a97808e78` (Caddy for static sites), used by 2 apps, has 11 fixable packages, the worst `zlib`
> `1.3.2-r1` (`CVE-2026-…`, critical). A Caravana update brings the fix.

- The summary's counts don't include it. The group then opens with "Caravana's images have fixable vulnerabilities." when it holds
  only such items. *Ruling needed.*
- A member never sees it (no app; the installation's).
- The same sentence is the notification's text and the Operator › Security banner's.

**Operator › Security, Images table.** A Caravana image's row has "Caravana's own: Caddy for static sites" under the reference,
fg-2. Sorted with the others.

## §3 The automatic redeploy (D5)

A history entry made by trigger `update`:

> Redeployed by Caravana, moving to its newer server for static sites.

The deployment's warning (also drawn in the entry, as warnings are):

> This site's server is now Caravana's newer image for static sites (`caravana-static@1a2b3c4d5e6f`); it was `caddy@003a97808e78`.

The activity feed and the deploy notification use the same who-words ("by Caravana").

## Rulings (caravana_designer, 2026-11-30): build to these

They replace the proposals above wherever the two differ. The aim: findings the owner can't act on are stated, not
alarmed about.

**R1. Names (§1).** One shape, "<tool> for <what Caravana uses it for>". The table stands, except:
- scanner: **Grype for image scanning** (not "Grype, the image scanner");
- sqlite: **SQLite for SQLite file backups**.

**R2. The note on an app's Security tab (§2).** Draw it under the head line, before the chips, in `cv-secmeta` fg-2:

> Caravana's own image (Caddy for static sites): you can't change it here. Its fixes come with Caravana updates, and
> the site moves to the fixed image by itself.

- No mark. The chips and "N fixable in all" stay, because they are facts.
- Leave out the "Upgrade … and rebuild the image." rows, as proposed.
- Scan now stays: it is harmless and checks against the newest database.

**R3. Nothing on the app is raised by a Caravana image: none at all**, the proposal. One source decides this, so
every place agrees: the tag under the status pill, the app's line in the needs-you Security group, and the Security
tab's mark and count (task hzxm). Exclude Caravana-image findings from the `findings` read they share. The tab then
carries no mark for an app whose only findings are in Caravana's image. There is no quiet "Caravana image: N" tag
either. A second, quieter tag next to the real one is exactly the noise this removes.

**R4. The admin item (§2).** One per Caravana image, level **warning** whatever the severity (never the failed mark:
the remedy is an update, not an emergency). It is the last line of the Security `<details>`, after the app lines:

> Caravana's own image `caddy@003a97808e78` (Caddy for static sites), used by 2 apps, has 11 fixable packages, the
> worst `zlib` `1.3.2-r1` (`CVE-2026-…`, critical). It clears when a Caravana update pins a fixed image.

- Action: **Open Updates** (`/ops/updates`). Not "Open findings": there is nothing to do on an app.
- The summary's counts leave it out, as proposed. When it is the only kind in the group, the summary reads:
  **"Caravana's own images have known vulnerabilities, fixed by Caravana updates."**, with no count and the warning
  mark. When app lines are there too, the summary is unchanged.
- The notification and the Operator › Security banner use the same sentence.

**R5. Operator › Security, Images table.** As proposed: "Caravana's own: Caddy for static sites" under the reference,
fg-2.

**R6. The automatic redeploy (§3).** Never say "server" here: in the console a server is a machine.
- The entry's who-words: **"by Caravana"** (rail, entry, feed and notification alike).
- The entry's sentence: the usual "vN is live." The explanation is the entry's note line (sg56's `cv-deploy-note`):
  > Caravana moved the site to its updated image for static sites: `caravana-static@1a2b3c4d5e6f`, was
  > `caddy@003a97808e78`.
- This is **not drawn as a warning**: nothing is wrong, and a warning mark brings back the alarm. If the record keeps
  it in `warnings` for the API, the console still draws a trigger-`update` deployment's text as the note line.

**R7. Tests.** Every R-sentence word for word. An app whose only findings are in Caravana's image has no tag, no
needs-you line and no tab mark. The admin item's summary is alone and mixed. A member sees no admin item. The
redeploy entry has no warning mark.
