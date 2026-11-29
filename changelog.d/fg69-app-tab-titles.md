### Fixed
- **A browser tab names the app, not its ID.** Every page of an app titles its tab with the app's name and the page:
  "web · Deployments", or "web (Shop › staging) · Deployments" for an app outside Default › production, where the
  tab used to read "shop--staging--web deployments". Configure's sections, the build log, Stop ("Stop the app"),
  Promote ("Promote to production"), Files and Terminal read the same way.
