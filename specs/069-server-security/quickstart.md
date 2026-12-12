# Quickstart: Server security (read-only)

## 1. Unit tests

```bash
go test ./internal/nodeagent -run 'Security|Sshd|Fail2ban|Sockets|Ufw|Logins' -v
go test ./internal/service -run 'Security|PortOpen|PasswordLogin|EveryKind' -v
go test ./internal/api -run 'ServerSecurity|Access|Scope|EveryWrite' -v
go test ./internal/ui -run 'Security' -v -timeout 40m
```

## 2. Lab (the console on the lab's unmanaged node)

From the main checkout: `eval "$(deploy/dev/lab.sh env)"`, take the lab lock (CLAUDE.md "Lab runs"), then
`CARAVANA_LAB=1 go test ./cmd/caravana -run 'TestConsoleLab/^console-(sign-in|ops-security)$' -v -count=1`.
Expected: the page says the node has no agent, and an app with a published port deployed by the step is listed as
published by it.

## 3. A managed server (install-test)

`ONLY=security IMAGE=debian-12 deploy/dev/install-test.sh` and `ONLY=security IMAGE=ubuntu-24.04 …` (about 10 minutes
each). The check: after a failed SSH attempt inside the VM and the agent's next read (it runs `caravana-node.service` to
read at once after removing `security.json`), `GET /v1/servers/<first>/security` has `ssh.known`, SSH and Traefik
listed as Caravana's own and allowed, WireGuard's 51820/udp, the firewall active, `fail2ban.state` `not_installed`,
and `logins.failed ≥ 1`. Fixtures: with `KEEP=1`, install Fail2ban in the VM and copy `sshd -T`, `fail2ban-client`
(`ping`, `status`, `status sshd`), `ufw status verbose`, `/proc/net/*` and the journal's JSON into
`internal/nodeagent/testdata/security/<image>/`.
