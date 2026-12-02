### Fixed
- **A service reaches any other service of its app by name, even one that declares no port**
  (GitHub issue #51). A Compose file whose `db` or `redis` has no `ports` or `expose` used to leave
  that service without a name, so `db:5432` didn't resolve, unlike in Docker Compose. Every service
  now answers to its name inside its app and to `<app>-<service>` across its project and
  environment, and you write the port the container listens on. An app with no service that
  declares a port now claims its own name too, when it has a single service. An app gets this at its next
  deploy, which replaces the copies of its services that declare no port once.

### Upgrade
- The first deploy of each app after upgrading replaces, once, the copies of its services that declare
  no port (workers, a database without `expose`), even when nothing else changed. A port-less service
  with a volume stops and starts again then, so deploy such apps at a quiet moment.
