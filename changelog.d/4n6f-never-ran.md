### Changed
- **A command Nomad never delivered, which Caravana stopped and proved never ran, now says so.** When Nomad answered
  a command early or dropped it and the command never started, Caravana waited about 15 seconds and said it "may still
  start", leaving whatever waited for it in the copy. It now stops what waited for it and, when it finds nothing of it
  left, says "not started": "It never ran: Nomad didn't deliver it to its copy within 15 s, and Caravana made sure it
  won't start later. You can run it again." The copy's action row says "not started" with the cause. A command that
  waited that way until its time limit says the same, instead of "stopped at the limit". A schedule run in a copy in
  that state is `could_not_start`, not `failed`. When Caravana can't prove that nothing is left, the old words stay.
  API 0.91.0 adds `CommandResult.neverRan`.
