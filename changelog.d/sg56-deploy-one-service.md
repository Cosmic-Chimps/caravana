### Changed
- **A deploy replaces only the copies of the services it changes.** Before, every deploy restarted every service of the
  app, so saving one service of a three-service app stopped and started a database that had nothing to do with it. Now a
  service is replaced when its definition (image, settings, health check, domains, files…) or the values of its secrets
  change, and the others keep running untouched. Adding a service starts that service alone and removing one stops it
  alone, except when an app goes between one service with a port and two (the service that had the port is replaced too,
  since it stops or starts answering to the app's name across its environment), and removing a service also replaces the
  app's services that have a volume, which stop and start again with a short gap (a limit of Nomad's scheduler with
  volumes). A deploy while no good version runs (the last one failed)
  replaces every service. Changing
  a number of copies adds or stops copies without replacing the others, except going between one copy and two, which
  replaces that service once.
- **A deploy that changes nothing restarts nothing** and makes no new Nomad job version: its entry in the history carries
  the live version's number and says no copy was replaced. That includes **Redeploy this version** of the live version and
  **Deploy** or an API or CI deploy with the same images: if you relied on one of those to restart an app's copies, use
  **Restart** (or the API's `restartApp`). The history says which services each deploy replaced, and the API's
  deployments have a new `replacedServices` list (API 0.74.0).

### Upgrade
- The first deploy of each app after the upgrade still replaces every service's copies once, since the jobs from before
  don't say what each service ran.
