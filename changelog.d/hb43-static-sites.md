### Added
- **Static sites without an image.** Upload one HTML file, a `.zip` or a `.tar.gz` of a folder (a landing page, a mockup,
  an exported docs folder, a front end's `dist/`) and Caravana serves it with Caddy: New app › **Static site** in the
  console, `PUT /v1/apps/{id}/site` in the API (API 0.75.0), `caravana deploy <app> --site <file|folder>` from the CLI,
  and the input `site:` of caravana-action. A site app's Deployments tab has **Upload a new version**. The upload is
  checked first, and each refusal names the file at fault: a path that climbs out, a link, more than 50 MB uploaded or
  200 MB unpacked, more than 10 000 entries, a zip bomb.
- **Each upload is a deploy like an image's.** The same files always give the same archive, named by its SHA-256, so
  sending the same files again changes nothing, and a version can be rolled back to and promoted to another environment.
  Domains, Team only, previews, Requests, Logs and Monitoring work as for any app. A **single-page app** setting serves
  `/index.html` for every path the site has no file for.
- **The site is kept in one of your backup destinations**, under `_sites/<app>/`, not on the server: a copy that moves to
  another server, or starts while Caravana is down, fetches it from there with the destination's key, which only the
  site's download task can read. Give that destination a key limited to its bucket. The archives of the newest versions
  are kept (as many versions as the clean-up keeps images for), and deleting the app deletes them. A static site needs a
  backup destination. The setting `CARAVANA_STATIC_IMAGE` pins another Caddy image by digest; the default is Caddy 2.11.9.
