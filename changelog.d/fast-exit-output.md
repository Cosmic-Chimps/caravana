### Fixed
- **A task that ends at once no longer loses its output now and then.** Nomad's Docker driver sometimes drops what a
  container printed when it exits within milliseconds, so a schedule run, a build, a backup or a backup check that
  ended at once could show no output, or no reason for its failure. Caravana now keeps such a task alive for two seconds
  after its command ended, with the command's own exit code, so its output is kept. A schedule run adds a small helper
  task that copies a busybox into the run (`CARAVANA_LINGER_IMAGE` pins another one by digest), and a run whose program
  isn't in the image still says "Couldn't start: no `x` in the image".

### Upgrade
- Schedule runs now pull BusyBox 1.37 (musl) from Docker Hub on their first run. A host that keeps Caravana's own
  images in a registry of its own sets `CARAVANA_LINGER_IMAGE` to its copy, pinned by digest. Backup jobs take the
  change at each app's next deploy.
