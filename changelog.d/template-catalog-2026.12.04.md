### Changed
- **The template catalog built into Caravana is now catalog 2026.12.04.** Wazuh's `manager` service asks for
  `SYS_CHROOT` with `cap_add`, which hardened defaults leave out and without which Wazuh's daemons don't start, and
  its health check waits up to 10 minutes for the manager's API. Wazuh now needs Caravana 0.27.0. A Wazuh app
  installed from an earlier catalog needs `sys_chroot` added to its `manager` service before you turn hardening on
  for it. Weblate is built in.
