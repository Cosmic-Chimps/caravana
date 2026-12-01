### Added
- **Newer images that fix the findings.** With the image scanner installed, Caravana looks every day (and on Check now) for a newer
  image of each running service: the tag now points to another image, or, when you turn it on for a service, a newer patch or minor
  version is out (never a new major version). It scans the newer image before anything runs, and when it fixes critical or high
  findings and adds no critical one, the app's Security tab offers **Update**, which deploys exactly the image it scanned and
  replaces only that service's copies.
- **Automatic image updates, per app.** Image updates on an app's Security tab can update on their own when the tag points to a
  newer image, or also to a newer patch version, optionally only in one UTC hour. A failed update is rolled back as any deploy and
  isn't tried again until the tag points elsewhere; the history says "by image updates", and notifications go out as for any deploy.
- **Rebuilds for your own images.** A service built from Git offers **Build again**, and every build now takes the newest base image
  (`FROM` is always looked up). A service your CI builds links to the guide's recipe for a weekly rebuild in CI.
- **API 0.77.0**: `getImageUpdates`, `putImageUpdateSettings`, `checkAppImageUpdates`, `checkImageUpdates` and `updateImages` (a
  deploy token may update its own app); the newer image on scans, needs-you items and deployments.

### Changed
- **Needs-you raises only what can be acted on.** A vulnerability is listed when an update fixes it or when it is known exploited.
  Every other finding stays counted on the app's Security tab and on Operator › Security, and no longer opens a notification or
  marks the app.
