### Added
- **A page for each server that says what on it is open to the internet and who logs in over SSH.** Open a server in
  Operator › Servers and follow "SSH and open ports". It lists the ports that listen on a public address, whose each
  is (SSH, Caravana's own, Docker's, an app's published port, or neither Caravana's nor an app's) and whether the
  firewall lets it in; how SSH is set (password login, root login, key login, tries and port); what Fail2ban holds
  (its jails and the addresses it bans); and the last SSH logins, with the addresses that failed most in the last day.
  Caravana's agent on the server reads it every 5 minutes and nothing on the page changes the server: it shows the
  command to run when something should change. A server Caravana doesn't manage, or whose agent is older, says so;
  rerun the installer on a server to get an agent that reads it.
- **Two new needs-you items for a server.** "SSH on `hel-1` accepts password logins", and "Port `5432/tcp` on `hel-1` is
  open to the internet, and it isn't Caravana's or an app's". Each links to the page, and neither names an address. A
  port an app publishes is its owner's own choice: it is listed on the page and raised nowhere.
- **`GET /v1/servers/{name}/security`** answers the same for the API (owners and admins; deploy tokens are refused),
  and the two items are new kinds of `GET /v1/attention`. API 0.92.0.

### Upgrade
- **Rerun the installer on each server to get an agent that reads SSH and open ports.** On the first server, Update in
  Operator › Updates (or the installer command); on a joined server, its join command again. Until then its page says
  the agent is older. After the rerun, a server that accepts password logins over SSH, or has a port open to the
  internet that isn't Caravana's or an app's, shows the new needs-you items and notifies its channels at once.
- **Once the agents are updated, roll the console back only together with the installer of the same version on every
  server.** A console older than this one refuses the syncs of a newer agent, so its servers would read as not
  reporting.
