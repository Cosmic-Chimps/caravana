# Certificate refusals and Try again (branch `alta/airy-badger-c8q8`)

Certificate refusals and Try again (CodeAlta task `42f9`, worktree branch `alta/airy-badger-c8q8`): a domain left on Traefik's
own certificate says why, and orders again without a restart. Migration 0054, API 0.80.0, no new module, no policy change.
- Traefik 3.7.13 (source and lab): every change of its merged dynamic configuration makes the ACME resolver order each
  router's certificate it lacks; nothing else does, short of a restart. `deploy.OrderCertificates` writes a new bcrypt
  htpasswd line into the item `caravana_order-auth` of `nomad/jobs/traefik` (023's Team-only variable): the team.yml
  template renders it as an unused basicAuth middleware, so Traefik orders again within seconds, with no restart, no job
  change and no installer rerun. `SyncTeamPasswords` keeps the item. It makes Traefik retry every missing certificate.
- `internal/acmelog` (pure) reads Traefik's stderr lines "Unable to obtain ACME certificate for domain(s)" (common and JSON
  formats, ANSI stripped; lego v5 writes `one or more domains had a problem: [host: err] [host2: err]` on one line) and
  keeps only the problem type, HTTP status, a leading IP of the detail, a rate limit's retry time, the time and the
  domains: the detail holds the challenge token, which is never kept. `Explain` (after "<Issuer> refused: ", the banner, detail and API)
  and `Clause` (joined to the issuer's name, the needs-you item and notification) are the one wording.
- `domain_checks` gains the last error, `ordered_at`/`ordered_by` and `dns_here_since` (`edge.DNS.PointsHere`: ok, or every
  foreign address Cloudflare's; `Fronted` is not this). The watcher reads Traefik's stderr (`walkProxyOutput` takes the
  stream) when a probed host is pending, and orders again by itself (`autoOrderDue`, at most once an hour per host) when
  DNS starts pointing here or a refusal predates DNS pointing here. `Service.OrderCertificate` is Try again (deploy level;
  refusals `certificate_present`, `domain_dns_not_here`, `certificate_rate_limited`, `domain_not_served`,
  `no_certificate_issuer`, `certificate_order_too_soon`); `OrdersCertificates` says whether a resolver is set (the console
  promises nothing without one). Since every order retries every missing certificate, `orderNow` records the order on every
  waiting host (each host's hourly spacing then counts the real attempts) and keeps orders `nudgeGap` (5 minutes) apart; an
  owner's press inside it answers the order already made, or is refused once a refusal came since.
- Needs-you `domain_cert_refused` (a cert_pending domain whose last order was refused while DNS points here). API:
  `orderCertificate` (`POST /v1/domains/{host}/certificate/order`, 202), `certificate.lastError`, `orderedAt`, `orderedBy`.
  Console: the pill "certificate refused", the cell ("refused 13:28 UTC", muted), banner and detail with Try again
  (`POST /domains/{host}/order`), the Cloudflare row's "already set" fact, DNS-problem notes and the Add panel's "ordered once
  DNS points here". Traefik orders when a route appears, not on the first request, so the pending row's "Open it once" is gone.
- Lab: gate step `certificate-order-again` (`gate_order_again_test.go`: Pebble validating for real with a
  pebble-challtestsrv DNS, whose `add-a` appends so `clear-a` comes first; the host first at 192.0.2.1 is refused with
  `connection`, Try again after the fix gets Pebble's certificate with no Traefik restart, then `certificate_present`; no
  challenge token in any answer, log or data file) passed on 2026-12-01 (54 s; after the review fixes 334 s, since an
  automatic order made Try again wait out the five-minute gap), and `TestConsoleLab`'s domain and certificate steps passed.
  Pebble forgets its accounts when it restarts and this issuer's store file has the same name every run, so the step first
  deletes the issuers' store files (`acme-*.json`) in the lab's Traefik, or Pebble answers `accountDoesNotExist`.
