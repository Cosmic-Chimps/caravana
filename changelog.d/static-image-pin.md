### Security
- **Sites are served by Caravana's own image.** A static site now runs on `ghcr.io/cosmic-chimps/caravana-static`, Caddy
  built by Caravana's repository with only the Caddy program and a MIME types file in it, published with an SBOM and a
  build attestation. Caddy's official image it replaces had 11 fixable high or critical vulnerabilities and no fixed
  release yet; the new one has none.

### Upgrade
- Nothing to do: a minute after the updated Caravana starts, it redeploys each running site that is on Caravana's earlier
  image (the history says "by Caravana"), and every later deploy of a site takes the new image too. A site made with your
  own `CARAVANA_STATIC_IMAGE` keeps it.
