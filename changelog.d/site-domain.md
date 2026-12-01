### Added
- **A static site gets its address from CI.** The API's site upload takes `?domain=<host>`, and `caravana deploy --site`
  takes `--domain`: a new site is made with that domain, and a site that doesn't have it yet gains it, so a site made from
  CI is served at its address without a visit to the console. Adding a domain needs maintain on the app's environment,
  as it does anywhere else; a host another app has is `409 domain_taken`.
