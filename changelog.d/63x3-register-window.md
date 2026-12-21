### Fixed
- **A deploy whose register Nomad answered too late gets 2 minutes before it is called failed.** Nomad can answer
  that it doesn't have a new version and still take it a moment later. Caravana used to believe the first answer: the
  deploy ended failed and the old secret values were put back while Nomad ran the new version. Now Caravana keeps
  checking until 2 minutes after the deploy started. If Nomad takes the version, the deploy goes on as usual; if not,
  it fails with "This deploy didn't start: Nomad didn't answer in time." Meanwhile the Deployments tab reads "Nomad
  didn't answer in time. Caravana keeps checking whether it took this deploy.", the deploy form shows no message and
  the API answers `202`. The failed-deploy notification comes up to 2 minutes later. API 0.93.1: the description of a
  deployment's `error` says how long it is held.
