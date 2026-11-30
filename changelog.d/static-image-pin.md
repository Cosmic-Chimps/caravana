### Security
- **Sites are served by Caravana's own image.** A static site now runs on `ghcr.io/cosmic-chimps/caravana-static`, Caddy
  built by Caravana's repository with only the Caddy program and a MIME types file in it, published with an SBOM and a
  build attestation. Caddy's official image it replaces had 11 fixable high or critical vulnerabilities and no fixed
  release yet; the new one has none.

### Upgrade
- Nothing to do: a minute after the updated Caravana starts, it redeploys each running site that is on Caravana's earlier
  image (the history says "by Caravana"), and every later deploy of a site takes the new image too. A site made with your
  own `CARAVANA_STATIC_IMAGE` keeps it.
- Sites now pull their image from `ghcr.io`, not Docker Hub. A host whose firewall or proxy lets only Docker Hub through
  needs `ghcr.io` allowed too, or `CARAVANA_STATIC_IMAGE` set to an image it can reach.
- A site's copy has no shell any more (the image holds only Caddy): Terminal says "no shell found in this image" and
  Run a command fails to start.
- If Settings › Registries has an entry for the whole of `ghcr.io` with credentials, sites pull with them. The image is
  public, so any valid token works, but an expired or revoked one makes the pull fail. The entry's **Test** shows that;
  renew the token, or limit the entry to your own path (`ghcr.io/<your org>`) so the site image pulls without credentials.
