# Research: Server security (read-only)

## R1 Published ports have no socket (041)

- **Decision**: list an app's published ports from Caravana's own records (running copies on the node and the stored
  service's `Port.Published`), never from `/proc`.
- **Rationale**: Nomad's bridge networking publishes a static port with the CNI portmap plugin: a DNAT rule before
  ufw's input rules, no listening socket in the host's namespace (041 research R2). `/proc/net/tcp` never shows them,
  and ufw doesn't block them.
- **Alternatives**: reading iptables' nat table (needs `iptables-save`, and the rule names CNI's chains, not the app).

## R2 What listens on an installed server (lab, Ubuntu 26.04, 2026-12-12)

`ss -H -tulpn` on the lab VM: sshd on `0.0.0.0:22` and `[::]:22`, also held by `systemd` (pid 1: socket activation);
Traefik on `*:80`, `*:443` (and `*:8081` in the lab's own Traefik); Nomad on `*:4646-4648` (the lab's `nomad.hcl`; an
installed server binds Nomad to `127.0.0.1` and the mesh address, `nodeagent/nomadhcl.go`); `systemd-resolve` on
`0.0.0.0:5353/udp`, `systemd-network` on `192.168.5.15%eth0:68/udp` (the DHCP client, bound to the default route's
interface address). `ufw status`: inactive in the lab; the installer enables it with default deny incoming and 22, 80,
443 (first server) and 51820/udp allowed.

- **Decision**: read `/proc` rather than run `ss`: the format is the kernel's (same on every system), the fixtures are
  plain files, and the process walk needs nothing more. Prefer a holder that isn't `systemd`. Leave the DHCP client
  ports out of `server_port_open` (every cloud VM has one; ufw's `before.rules` handle DHCP).

## R3 Where sshd's logins are

- Ubuntu 26.04 (OpenSSH 10.2, systemd 259): sshd is socket-activated with a unit per connection
  (`sshd@3-4098-3:22-2:….service`), so `journalctl -u ssh.service` has only start and stop lines. The login lines are
  logged by `sshd-session` (OpenSSH 9.8+); OpenSSH 10 adds `sshd-auth`. Ubuntu 24.04 (OpenSSH 9.6) and Debian 12 (9.2)
  log them as `sshd`; Debian 13 (10.0) as `sshd-session`.
- Lab lines (real): `Accepted publickey for <user> from UNKNOWN port 65535 ssh2: ED25519 SHA256:…` (Lima's port forward
  is a vsock, so no address), `Invalid user baduser from 192.168.5.15 port 53198`, `Connection closed by invalid user
  baduser 192.168.5.15 port 53198 [preauth]`, `Connection closed by authenticating user root 192.168.5.15 port 53214
  [preauth]`. With key-only login a failed key logs no `Failed` line, only the `authenticating user … [preauth]` close.
- `/var/log/auth.log` exists on Ubuntu (rsyslog) but not on Debian 12/13 cloud images.
- **Decision**: read the journal by `SYSLOG_IDENTIFIER` (sshd, sshd-session, sshd-auth), newest first, capped at
  20,000 lines and 7 days, JSON with `MESSAGE` only. Count failures per connection (spec decision 4).
- **Alternatives**: `auth.log` (missing on Debian), `lastlog`/`wtmp` (successful logins only, and `lastlog` is gone
  from Debian 13), `-u ssh.service` (misses socket-activated logins).

## R4 sshd's effective settings

`sudo sshd -T` on the lab: `port 22`, `passwordauthentication no`, `kbdinteractiveauthentication no`, `usepam yes`,
`permitrootlogin prohibit-password`, `maxauthtries 6`, `pubkeyauthentication yes`. Password login through PAM happens
with keyboard-interactive on and PAM on, so both count as password login. `-T` without `-C` ignores `Match` blocks.

## R5 Fail2ban

Not installed by the installer nor on any supported image. `fail2ban-client ping` → `Server replied: pong`;
`status` → `|- Number of jail: 1` / `` `- Jail list: sshd``; `status sshd` → `Currently failed`, `Total failed`,
`Currently banned`, `Total banned`, `Banned IP list:`. Fixtures captured on install-test VMs with Fail2ban installed
by hand (quickstart §3).

## R6 Cost on a 2 GB VM

Every 5 minutes: `sshd -T` (~20 ms), `ufw` and `fail2ban-client` (Python, ~0.3 s each, per jail), a `/proc` walk
(milliseconds), one journal read (bounded by 20,000 lines). Every 30 s would be ten times that for facts that change
rarely.
