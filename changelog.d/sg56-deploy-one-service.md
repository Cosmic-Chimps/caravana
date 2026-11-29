### Changed
- **A deploy replaces only the copies of the services it changes.** Before, every deploy restarted every service of the
  app, so saving one service of a three-service app stopped and started a database that had nothing to do with it. Now a
  service is replaced when its image, its settings or the values of its secrets change, and the others keep running
  untouched. A deploy that changes nothing restarts nothing and makes no new Nomad job version: its entry in the history
  says so, and **Restart** is the way to restart an app's copies. The history says which services each deploy replaced,
  and the API's deployments have a new `replacedServices` list (API 0.74.0).

### Upgrade
- The first deploy of each app after the upgrade still replaces every service's copies once, since the jobs from before
  don't say what each service ran.
