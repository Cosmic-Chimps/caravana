### Added
- **Where Caravana connects** (GitHub issue #54): a new page of the guide lists every address Caravana, its jobs and
  Traefik connect to on their own, why and when, and how to turn each off or point it elsewhere, for a firewall's
  allow list or a restricted network.
- **`CARAVANA_DNS_RESOLVERS`** (`-dns-resolvers`) chooses the DNS resolvers the domain checks ask besides the
  server's system resolver: `system` for the system resolver only, or a comma list such as `10.0.0.53,10.0.0.54:5353`.
  Empty keeps `1.1.1.1` and `8.8.8.8`. Set it in a second environment file, since the installer rewrites
  `caravana.env`.
