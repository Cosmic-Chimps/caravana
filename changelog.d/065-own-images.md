### Added
- **A weekly check of the images Caravana pins.** Every image Caravana runs for you (Caddy for static sites, rclone, BusyBox, SQLite,
  Grype, BuildKit, Git) is scanned each week, and an issue in Caravana's repository lists any fixable vulnerability and whether
  upstream already has a fixed image. Caravana's own build of Caddy for static sites (`ghcr.io/cosmic-chimps/caravana-static`, no
  operating system packages, published with an SBOM and a build attestation) is made by the same repository every week.

### Changed
- **A site follows Caravana's image.** A site on an image Caravana pinned takes the newer one at its next deploy, and after an update
  Caravana redeploys each running site on it by itself (the history says "by Caravana"). A site made with your own
  `CARAVANA_STATIC_IMAGE` keeps it.
- **Findings in Caravana's own images say so.** On an app's Security tab they read "Caravana's own image (Caddy for static sites)",
  with no "rebuild the image" advice, and they no longer mark the app. Admins see one needs-you item per image instead of one per
  app and package. A deploy is never refused for a fixable critical in Caravana's own image: it warns instead.
