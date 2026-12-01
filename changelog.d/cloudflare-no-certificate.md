### Changed
- **A domain behind Cloudflare's proxy with no certificate yet says how to get one.** It used to read "DNS points
  elsewhere … change the record", which would have meant turning the proxy off. Its row now says **no certificate
  behind Cloudflare**, a warning (visitors reach the app through Cloudflare in its Full mode), and gives two ways
  through: let Let's Encrypt reach the server (SSL/TLS mode Full, no HTTPS redirect for
  `/.well-known/acme-challenge/`), or upload a Cloudflare origin certificate with Full (strict). The needs-you item
  and the notification say the same, and the API's `domain_dns_elsewhere` item has `level` (`warning` behind
  Cloudflare's proxy, else `failed`). API 0.79.0.
