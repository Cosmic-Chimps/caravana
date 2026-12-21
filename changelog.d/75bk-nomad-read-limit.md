### Fixed
- **A page no longer loads for as long as Nomad stalls.** Every page of the console and every read of the API that
  asks Nomad now waits at most 10 seconds for it, in total, and then answers. The page says "Nomad didn't answer in
  time, so …" where it used to say "Nomad can't be reached right now, so …" (the copies, the Deploying now card,
  Files in a copy, the Terminal page, Logs, Requests, the Operator overview and server pages, and the needs-you
  notice), and the API answers 502 `nomad_unavailable` with the same words. A Nomad that can't be reached at all
  keeps its words. Logs Live, a download and the terminal are not cut by the limit.
  API 0.93.2: the description says that a GET that asks Nomad waits at most 10 seconds for it.
