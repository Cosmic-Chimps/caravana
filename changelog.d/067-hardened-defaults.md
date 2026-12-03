### Security
- **Apps run with a documented minimum** (GitHub issue #49). A new app's containers keep 8 Linux capabilities
  (chown, dac_override, fowner, fsetid, kill, setgid, setuid, net_bind_service) instead of Docker's 13, can't
  gain privileges through setuid programs, and may run at most 4096 processes. A service that needs more asks for
  it in its definition (Compose `cap_add`, `cap_drop`, `read_only`, `security_opt: [no-new-privileges:false]`,
  `pids_limit`, or the API's `security`); each deploy names what a service asks for beyond the default, and the
  app's Services page lists it. Caravana's own helper tasks (service names, volumes, backups, SQLite copies,
  sites, scans) run with their own smaller set.

### Upgrade
- Apps that exist when you upgrade keep running with Docker's defaults, also after their next deploy, until you
  turn hardening on in the app's Services page (or `PUT /v1/apps/{id}/hardening`). The deploy after that replaces
  every service; a service that fails its health check reverts as any failed deploy does, and you can add the
  capability it needs or turn hardening off again.
- The first deploy of each app after the upgrade replaces the services that have a helper task (most have the
  service-names one), once, because the helpers' settings changed. The apps' own containers run as before.
