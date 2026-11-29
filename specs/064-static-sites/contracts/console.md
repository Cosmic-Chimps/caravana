# Console contract: static sites (064, task hb43)

Designer's contract, 2026-11-29, for plan.md D12. It covers New app's Static site tab, a site app's Deployments tab,
Configure › Source and Services. Existing parts and DESIGN.md's rules apply; the one new CSS rule is for the file input
(§5). Every form works without JavaScript.

## 1. New app › Static site

**The tab.** Label **Static site**, the fifth of six, after Build from Git and before From a template. The row then
reads: Image, Compose file, From a GitHub repository, Build from Git, Static site, From a template. The first five are
ways to bring your own app, ordered from the simplest input to the most built. From a template is the catalog, and it
stays last. Address `/apps/new?from=site`, `aria-current` like the others.

**The form** (`POST /apps/new/site`, `enctype="multipart/form-data"`), in this order, with the existing `cv-fld`,
`cv-label` and `cv-hint` parts:

1. **Name**: the image form's field, rule and hint as they are.
2. **Place**: the existing select, only when there is more than one environment.
3. **Site** (the file, `name="site"`, required). Use `accept=".html,.htm,.zip,.tar.gz,.tgz"`; the server decides by the
   bytes anyway. Hint: "One HTML file, or a .zip or .tar.gz of the folder your build makes (`dist`, `public`, `build`).
   Up to 50 MB. The `index.html` at its top is the home page."
4. **Domain** (required). Hint: "HTTPS is set up for it." This field is required here, unlike on the image form: a
   site has no other way to be reached. Field rule and refusals as on the image form.
5. **Single-page app**: a checkbox, off by default. Hint: "Every path the site doesn't have serves `/index.html`, for
   apps that route in the browser. Off, an unknown path answers 404, with your `404.html` if the site has one."
6. **Kept in**: only when there is more than one backup destination. A select of the destinations, preselected by
   D2's order (the project's, else the default), with "(default)" after the default's name. Hint: "The site is stored
   in this destination's bucket and read from there on every start." With one destination, draw nothing: the
   Configure › Source panel says where it is kept.

**Button.** One primary button, **Upload and deploy**. There is no "Create without deploying": a site app is its
file. Under the button, in `cv-hint`: "A large upload takes a while: keep this page open until the app's page loads."

**No backup destination.** Draw no form. In its place, one `cv-panel p-4` with:
- `text-base text-fg-1`: "A static site is kept in a backup destination's bucket, and there is none yet."
- For an admin, `text-sm text-fg-2`: "Add one in <a href="/settings/backup-storage">Settings › Backup storage</a>,
  then come back to this tab."
- For anyone else: "Ask an admin to add a backup destination."

The tab itself stays in the row, so people find it.

**Refusals.** A refusal draws the form again (422) with the error at its field (`field-error`, `aria-invalid`,
`autofocus`), as the other New app forms do.
- A `site.Error` is drawn at the Site field as one sentence with the entry in mono: "`assets/../../etc`: a path may not
  climb out of the site." Without an entry: "The upload is 61 MB: the limit is 50 MB."
- A browser can't keep a chosen file, so when the form comes back for any other field (name, domain, place), the Site
  field shows `cv-hint`: "Choose the file again: the browser doesn't keep it." The other fields keep their values.
- `no_backup_destination` from a race (removed between the page and the post) draws the no-destination panel.

**Missing index.html.** This is a deploy warning, worded: "The site has no `index.html` at its top, so `/` answers 404."
The health check path change is plumbing: don't mention it.

## 2. A site app's Deployments tab

**Deploy section.** The `DEPLOY` label stays (one name for the section on every app). Its panel holds, in place of
the image fields:
- A first line (`text-base text-fg-1`): "Live: site `a1b2c3d4` · 176 KB · 12 files." While nothing is live: "Not
  deployed yet."
- The **Site** file field (`name="site"`, required). Hint: "One HTML file, or a .zip or .tar.gz of the folder. Up to
  50 MB."
- The **Single-page app** checkbox, set from the live definition (changing it is a deploy, so it belongs here), with
  §1's hint.
- A hidden revision. A 412 draws the tab again with the console's existing "changed since this page was drawn" refusal.
- Button **Upload and deploy** (primary), with §1's "keep this page open" hint.

Refusals come back at the Site field, as in §1.

**History entry.** For a site deploy, the site line takes the place of the image digest line, in the same style
(`cv-data-muted`, mono): "site `a1b2c3d4` · 176 KB · 12 files". The Caddy digest is plumbing: the export and the API
carry it. Use "1 file" for one. Use 8 hex digits, with the full SHA-256 in `title`. Sizes go through the console's
`humanBytes`. "Redeploy this version" and "Export jobspec" stay: the archive is pinned in the recorded definition.

## 3. Configure

**Overview, Source panel.** The strong line is "Static site". The line under it reads "Site `a1b2c3d4` · 176 KB · 12
files, kept in `main`." The button is **Upload a new version**, a link to `/apps/{id}/deployments#deploy`.

**Source section.** This is read-only (no form). It is one panel of `cv-def-line` rows:
- Site: `a1b2c3d4` (full SHA-256 in `title`)
- Size: 176 KB · 12 files
- Kept in: `main` (a link to Settings › Backup storage for admins, plain otherwise)
- Unknown paths: "serve `/index.html` (single-page app)" or "answer 404"

Under it, the **Upload a new version** link, with no other action.

**Services.** The image cell reads "Served by Caddy" (sans, fg-2), not an image reference. The service's image
input isn't drawn. Copies, size and the health check show as for any service and stay editable as they are today.

**A site with no domain.** The API and the CLI may make a site app with no domain (the console's tab requires one). On such
an app, Overview's Domains panel says "No domain yet: add one to reach the site." in place of the generic "No domains.
Copies are reachable only inside the app.", which is wrong for a site. Add Domain stays as it is.

## 4. Elsewhere

- **The Apps home and the project page.** A site app's kind word, where the console shows one, is "site".
- **The DESIGN.md "App pages" bullet** gains one sentence: "A static site app's Deployments tab uploads a file in
  place of the image fields, and its history names the site, not the image."

## 5. The one new CSS rule

There is no file input in the console yet. Style the native control, with no wrapper or script. Add the class `cv-file`
to the input: full width, `font: 400 13px/1.4 var(--font-sans)`, `color: var(--color-fg-2)`. Its `::file-selector-button`
takes the secondary small button's look (`cv-btn cv-btn-secondary cv-btn-sm`'s padding, border, radius, background and
colour, from the same tokens) with `margin-right: 12px`. Focus uses the console's focus ring. The rule goes in
`input.css` beside `.cv-field`, and covers both themes through the tokens.

## 6. Tests

- The tab row order, and `aria-current` on `?from=site`.
- With no destination: the admin and member sentences, no `<form>`, and the link for admins only.
- One destination draws no Kept in field. Two destinations draw it with the right one preselected.
- A `site.Error` is drawn at the Site field with the entry in mono. A name refusal keeps the name and domain and shows
  the "Choose the file again" hint.
- A site app's Deployments tab has the file form and no image input, plus the Live line. The history entry has the
  site line and no image digest line.
- Configure › Source is read-only with the four rows. Services says "Served by Caddy" and has no image input.
- A site app with no domain: Overview's Domains panel says "No domain yet: add one to reach the site."
- Both default-deny walks and the parity table list `POST /apps/new/site` and `POST /apps/{id}/site`.

## 7. Last look

When Phase C is built, send the commit. I'll render New app › Static site (one destination, two, none as an admin and
as a member, a refusal) and a site app's Deployments, Overview and Source at 1440 and 390 in both themes.
