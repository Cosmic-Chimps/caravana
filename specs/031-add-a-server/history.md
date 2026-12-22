# 031 Add a server (branch `alta/genuine-skiff-rmbk`)

Feature 031 (`specs/031-add-a-server`, Phase 3's first feature, from a CodeAlta task) is implemented on the
worktree branch `alta/genuine-skiff-rmbk`: a server joins from a command made in the console, and three
servers survive the loss of one. The contracts are `contracts/node.md` (addresses, files, the agent, the
installer), `api.md` and `page-servers.md`; `research.md` holds what three Lima VMs showed (L1 to L18).
- Addresses (`internal/mesh`, pure): every server has an index N (1 to 63; the first is 1) and everything
  derives from it: mesh `10.98.0.N` on `caravana-mesh` (WireGuard, UDP 51820), app ports `10.99.0.N` on
  `caravana0`, containers `172.26.64.0/20` (N = 1, Nomad's default) or `10.97.(4N).0/22`. A peer's allowed
  addresses are those three, so Traefik reaches a copy on any server and service names resolve across
  servers. No address ever comes from the console.
- The agent: `caravana node init-first|join|up|sync|show|leave` (`internal/nodeagent`), root, the same
  binary copied to `/usr/local/libexec/caravana-node` (so a rolled-back Caravana never takes it away), run by
  `caravana-node.timer` every 30 s; `caravana-mesh.service` runs `node up` before Nomad at boot. It renders
  `nomad.hcl` (goldens; `deploy/install/nomad.hcl.tpl` is gone), keeps `state.json`, and applies the
  console's answer only after checking every value (`validate.go`): it takes no command, path or address
  from it. Files in `/etc/caravana-node` (0700) and `/etc/nomad.d/tls`.
- Nomad: TLS on RPC and raft only (`http = false`: the HTTP API stays on loopback), `verify_server_hostname`,
  gossip encryption. Caravana is the CA (`internal/clusterca`): the CA's key is in the Nomad Variable
  `caravana/cluster/ca`, the gossip key in `caravana/cluster/gossip`; a server sends a CSR and keeps its key.
  Certificates last 90 days and the agent renews them at 30 with `systemctl reload nomad` (no restart).
- Roles (`service/serverroles.go`): one Nomad server until three servers are ready, then the first and the
  two oldest others, promoted one at a time (a client gets a server certificate, the gossip key and one
  Nomad restart; its copies keep running). Every Nomad server has `failover_heartbeat_ttl = "1m"`: with
  Nomad's 5 minutes a lost leader's copies stayed registered for five minutes (L14). It also has
  `heartbeat_grace = "30s"`: with Nomad's 10 seconds a healthy server whose heartbeat was on its way to the
  lost one was called down and its copies moved (L18); a lost server is called down after about 45 seconds. A Nomad server's own
  client lists no servers (L15).
- Store and service: migration `0024_servers.sql` (`servers`: index, name, pool, state `waiting`, `joining`
  or `ready`, hashes of the join token and the node token, the agent's last report). `CreateJoin` (token
  `cvjn_…`, once, one hour, shown once), `Join` (a client certificate for the CSR, a node token `cvnd_…`),
  `NodeSync` (the four checks: connected, docker, network, ready; a down server doesn't hold up a join),
  `NodeCertificate`, `ListServers` (rows joined with Nomad's nodes by app address; a node without a row is
  `managed: false`), `RemoveServer` (a waiting join, or a server Nomad says is down), `AdoptFirst`
  (`caravana server adopt-first`, called by the installer). The names `new` and `joins` are reserved.
- What assumed one server: `nomadjob.Translate` spreads a multi-copy group over `${node.unique.id}`;
  `deploy.EnsureVolumes` puts all volumes of a service on one server; `deploy.HostStats` takes a node and the
  sampler writes rows per server; `Host(ctx, server)` and `HostCopies(ctx, server)`; the room for more apps
  is the cluster's sum; `disk_nearly_full` is per server (the key of the server Caravana runs on is
  unchanged); Traefik's job has a constraint on `meta.caravana_ingress`, so it runs on the first server
  only (one ingress: shared certificates and a proxy per server are later Phase 3 features).
- Needs-you kinds `server_down` and `server_certificate_expiring`; the OS items name their server once
  there is more than one.
- API 0.34.0: `listServers`, `getServer`, `addServer`, `getServerJoin`, `removeServer`, the node calls
  `joinServer`, `syncNode`, `renewNodeCertificate` (their own credentials, outside `authenticate`; a failed
  join counts against the address like a failed sign-in), `getHost?server=` with `server` and `osRead`,
  `AppVolume.server`. Deploy tokens are denied by the default deny.
- Console: Operator › Servers (`/ops/servers`, the list), Add a server (`/ops/servers/new`, then the
  command and the live checks; the token is in that one answer only), a page per server with Remove for a
  down one, and the per-server pieces on Overview, Running, Monitoring, Volumes and Updates.
- Two facts every Nomad restart depends on: the installer writes `/etc/systemd/network/10-caravana-veth.link`
  (`MACAddressPolicy=none`), because systemd rewrote a container veth's MAC after the CNI plugin recorded
  it and Nomad then replaced the copy at its next restart (L17; copies made before the file can still be
  replaced once); and every server has `leave_on_terminate = true`, with `caravana node leave` sending
  SIGTERM so a retiring Nomad server leaves raft (L16; a stop or restart sends SIGINT and leaves nothing).
- Installer: `--first` (the default), `--join TOKEN --url URL`, `--address`, `--insecure`, `--leave`. A host
  installed before this feature is converted by the next run: Nomad restarts twice, once only (the second
  moves its raft address with `peers.json`, L2), with the old config kept as
  `/var/lib/caravana-host/nomad.hcl.before-mesh`.
- Tests: `deploy/dev/install-test.sh` checks the first server's network, certificates and registration;
  `deploy/dev/cluster-test.sh` runs three Lima VMs on `lima:user-v2` (`vzNAT` isolates guests): the
  conversion of a host installed from `d13c37c`, two joins from API tokens, three raft voters, the spread,
  names across servers, volumes on one server, the loss of server 3 and of server 1, a renewal, a removal
  and `--leave`. It passed on 2026-11-10 (0 calls failed during the conversion, 11 while a server was lost);
  the five runs before it each failed one step and found a real problem (L14, L16, L17, L18). It takes 20
  to 40 minutes and keeps its VMs with `KEEP=1`. `TestConsoleLab` has a step `console-servers` (the lab is
  one node with no mesh: listed as unmanaged, and Add a server says to run the installer first). The whole
  `TestConsoleLab` passed on 2026-11-10 (33 steps, 26 minutes), after three steps that had been failing on
  `main` since 021's ruling 12, 029 and 030 were brought up to date; the lab stops at its first failure, so
  a stale step hides every step after it.
- Not in 031: moving work off a live server, a proxy on every server, shared certificates, updating joined
  servers from the console, reading their OS updates, SSH as a way to add a server, Caravana's own high
  availability (its data is one SQLite file on the first server).

## Follow-up: a hostname longer than the server's name (task vfp4, 2026-12-22, released as 0.28.1)

- **Cause.** The first server's `nomad.hcl` sets no `name` (only a joined server's does), so Nomad calls its node by the machine's whole
  hostname, while Caravana's stored name is the hostname's first label (`mesh.NameOfHost`). On a GCP host these differ
  (`web-1.us-central1-c.c.project.internal` and `web-1`). The server page took its head, links and lookups from the node's name, and
  `Service.Server`, `ServerSecurity`, the items and the activity rows know only the stored one.
- **Fix.** `loadOpsServer` turns either name of the server Caravana runs on into the stored name before it reads anything. The Operator
  overview's panel uses `HostView.Server`, and the Running tab's server link `Service.ServerNameOfNode` (a copy carries the node's name).
  Nomad's node keeps its name: renaming it would touch every install for no gain. The API's `node` fields still say Nomad's name.
- **Title** (designer R1-R7): the h1, the browser title and the breadcrumb are the stored name at both addresses, with no notice; the
  hostname isn't shown anywhere; Nomad's name stands in while no stored name is known.
- **Rare window, left.** For about a minute after Caravana starts, before the sampler's first reading, the hostname's address answers
  "Server not found" and a Running tab may show the hostname. No page links to that address any more, except such a Running tab.
- Tests: `TestServerPageWhenTheHostnameIsLonger`, `TestPagesNameTheServerWhenTheHostnameIsLonger`. No lab run (the maintainer needed the VM's ports).
