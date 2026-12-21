### Fixed
- **A deploy whose register Nomad answered too late is followed, not called failed.** When Nomad took the job but
  answered after Caravana's time limit, the deploy said "Nomad didn't answer in time" and put the old secret values
  back while the new version rolled out. Caravana now checks whether Nomad has the job. If it does, the deploy goes on
  as usual. If Nomad can't say yet, the Deployments tab says "Nomad didn't answer in time. Caravana keeps checking
  whether it took this deploy." until it can. API 0.92.1: a pending deployment may hold that error meanwhile.
