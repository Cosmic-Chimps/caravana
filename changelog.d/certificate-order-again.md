### Added
- **A domain that stays on "waiting for Let's Encrypt" now says why, and has Try again.** Traefik orders a
  certificate when a route appears and not again until its configuration changes, so an order that failed while DNS still pointed at an
  old server left the domain on Traefik's own certificate for good, with nothing said. Caravana now reads the failed
  orders from Traefik's log and keeps only the kind of problem, its status, the address the issuer reached and the
  time (never the issuer's text). The row says **certificate refused** ("refused 14:20 UTC"), its banner and detail say the reason and what to check, and **Try again** makes Traefik order again
  without a restart or a deploy (for a person who may deploy the app). It makes Traefik retry every certificate it
  lacks, each failed order counts against its own domain's limit of 5 failed checks an hour (shown, with the time to try
  again), and orders are at least five minutes apart.
  Caravana also orders again by itself, at most once an hour for a domain, when its DNS starts pointing here, and the
  Add domain panel says "ordered once DNS points here" for a domain whose DNS isn't. The needs-you list and the
  notification channels get a new item, `domain_cert_refused`. API 0.80.0: `orderCertificate`
  (`POST /v1/domains/{host}/certificate/order`, 202), `certificate.lastError`, `orderedAt` and `orderedBy` on a domain,
  the codes `no_certificate_issuer`, `domain_not_served`, `certificate_present`, `domain_dns_not_here`,
  `certificate_rate_limited` and `certificate_order_too_soon`.

### Changed
- **The advice for a domain behind Cloudflare's proxy that "already is set" now says press Try again**, where it said to
  remove the domain and add it back (docs and the row's detail).
