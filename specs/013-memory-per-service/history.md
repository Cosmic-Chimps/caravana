# 013 Memory per service

Feature 013 (memory per service, branch
`013-memory-per-service`, release `v0.1.1`): a service reserves `memoryMB` (default 256,
`CARAVANA_DEFAULT_MEMORY_MB`) and may burst to `memoryMaxMB` (default the larger of the
reservation and 1024, `CARAVANA_DEFAULT_MEMORY_MAX_MB`) as Nomad's `memory_max`. Compose's
`mem_reservation` is the reservation and `mem_limit` the ceiling. The installer and `lab.sh up`
turn on Nomad's memory oversubscription (`operator scheduler set-config`). Without it, Nomad
ignores the ceiling and its register warning lands in the deployment's warnings.
