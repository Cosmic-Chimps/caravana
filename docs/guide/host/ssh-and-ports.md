# SSH and open ports

Each server has a page that says what on it is open to the internet and who logs in over SSH: the ports that listen
on a public address and whose each one is, what the firewall does about each, how SSH is set, what Fail2ban holds,
and the last logins. Look at it after you install or change something on a server, and when the needs-you list says
that SSH accepts passwords or that a port is open.

The page only reads. Nothing on it changes the server. Where something should change, it shows the command to run on
the server over SSH.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/ops-server-ssh-ports-dark.png">
  <img alt="SSH and open ports of the server hel-1, last read 2 min ago. Open ports: SSH on 22, web traffic on 80 and 443 and the network between servers on 51820 are let in by the firewall, and 5353/udp of systemd-resolve is blocked. SSH: password login off, root login with a key only, key login on, 6 tries, port 22. Fail2ban runs with the jail sshd, which bans two addresses. Three logins with a key, and 143 failed attempts in the last 24 hours with the three addresses that tried most." src="../../images/ops-server-ssh-ports-light.png" width="760">
</picture>

## Open the page

In the Operator view, open **Servers** and choose a server. Under its facts a line says "SSH and open ports are read
by this server's agent every 5 minutes." Follow **SSH and open ports** in it. The two needs-you items below lead to the
same page with **Open SSH and ports**.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/ops-server-facts-dark.png">
  <img alt="The lower part of the page of the server hel-1: its facts (pool, addresses, labels, up since, agent, OS and CPU) with a line under them that links to SSH and open ports and says they are read by this server's agent every 5 minutes, beside what happened recently on the server." src="../../images/ops-server-facts-light.png" width="760">
</picture>

Owners and admins see the page. Members don't: the Operator view is for admins (see
[People and roles](../../people.md)).

## Where the facts come from

Every server Caravana manages runs its agent, as root. The agent reads the server at most every 5 minutes, keeps its
last reading on the server, and sends it with each of its reports, which it makes every 30 seconds. The line under
the title says when the facts were read: "Last read 2 min ago."

Caravana keeps each server's last reading in memory only. The addresses and user names in it are shown on this page and
in the API's answer for owners and admins. They are not written to Caravana's database, its log, the audit log, a
notification or Caravana's own backup. After Caravana restarts, the page says "The agent on `hel-1` hasn't sent its first
reading yet. It comes with the agent's next report." until that report, about 30 seconds later.

The agent reads:

- how SSH is set, from `sshd -T`, which prints the settings sshd applies and not what its files say;
- Fail2ban, from `fail2ban-client`;
- the sockets that listen, and the program that holds each, from `/proc`;
- the firewall, from `ufw status verbose` (`ufw` is the firewall the installer sets up);
- the logins, from sshd's messages in the system journal.

## Open ports

The table lists every TCP port that listens and every UDP port that is bound on a public address of the server: on
all addresses (`0.0.0.0`, and `[::]` for IPv6), or on an address of the network interface of the server's default
route, which is where traffic from the internet arrives. On a server behind your provider's NAT that interface has a
private address, and it still counts. The loopback address, the private network between servers and the networks of
Docker and Nomad are not public, so what listens only there isn't listed.

A port and protocol is one row: **Port** (`22/tcp`), **Listens on** (the addresses), **Program** (the program that
holds it, or a dash when no program does or the agent couldn't tell), **What it is** and **Firewall**. The agent reads
at most 64 sockets. When a server has more, a line above the table says "The server has more open ports than the agent
reads, so some aren't listed."

When the agent couldn't read part of the open ports, a line above the table says "The agent couldn't read every open
port on its last reading, so some may not be listed." Under it the page gives the agent's own words, such as "The
agent's error: `can't read /proc/net/tcp6`". The table still lists the ports the agent did read, and the ports apps
publish. The line says "may" because the part the agent couldn't read may have held no open port. When the agent read
no port at all the line is the same, and its error says what failed.

**What it is** says whose the port is:

| What it is | The port |
| --- | --- |
| **SSH** | One of sshd's own ports. |
| **Caravana: web traffic** | Ports 80 and 443 of the proxy that serves your domains, on the first server. |
| **Caravana: network between servers** | 51820/udp, the private network between the servers of a cluster (WireGuard). |
| **Caravana: Nomad** | A port Nomad holds. |
| **Caravana: console** | A port Caravana or its agent holds. |
| **Published by** the app and service, such as **Published by Shop › production › db/db** | A port an app publishes (see [Published ports](../../published-ports.md)), listed while a copy of that service runs on the server. |
| **Docker, outside Caravana** | A port Docker publishes for a container Caravana didn't start, such as one run by hand with `docker run -p`. |
| **Not Caravana's or an app's** | Anything else. |

**Firewall** says what the server's firewall does about the port:

| Firewall | What it means |
| --- | --- |
| **lets it in** | The firewall is on and allows the port from anywhere: its default for incoming traffic is allow, or one of its `ALLOW` or `LIMIT` rules covers the port. A rule counts when it is for no interface in particular or for the interface of the default route. A rule that names a source address, or another interface, doesn't open the port to the internet. |
| **blocks it** | The firewall is on and no such rule covers the port. |
| **goes around it** | The port is published by an app or by Docker. Its mapping comes before the firewall's rules, so the firewall doesn't block it. |
| **off** | The firewall is off or isn't installed. A line above the table says so: "The firewall (`ufw`) is off, so every port here is open to the internet." or "There is no firewall (`ufw` isn't installed), so every port here is open to the internet." |
| **unknown** | The agent couldn't tell. Either it couldn't read the firewall ("The agent couldn't read the firewall (`ufw`), so what it lets in isn't known."), or the firewall has rules the agent doesn't read, and none of the rules it read covers the port. |

The rules the agent doesn't read are the ones after the first 64 and the ones it can't put in its own words, such as
a rule that names a destination address. The line above the table then says "The firewall (`ufw`) has rules the agent
doesn't read, so for a port marked unknown, one of them may let it in."

The rows come in this order: the ports that need you, with a ◆ before the port; the ports apps publish; SSH and
Caravana's own ports that are open; then the rest, such as the ports the firewall blocks. A published port whose
container port is a database's (5432, 3306, 6379 or 27017) has a second line: "Anyone can reach this database and try
its password."

Under the table the page says what "open to the internet" means here: "Open to the internet means listening on a
public address of the server with its firewall letting it in. A firewall at your hosting provider isn't seen from
here." So a port this page calls open may still be closed by your provider's firewall, and this page can't tell.

The ports apps publish are listed even for a server that has no reading, because Caravana knows them from its own
apps. When Nomad can't be read the page says "Nomad can't be read right now, so the ports apps publish aren't
listed."

## SSH

The section shows how sshd is set, with sshd's own setting beside each value:

| Row | What it says |
| --- | --- |
| **Password login** | "on" when a person can log in with a password: `PasswordAuthentication yes`, or `KbdInteractiveAuthentication yes` together with `UsePAM yes`. Otherwise "off". |
| **Root login** | "allowed", "with a key only", "only for set commands, with a key" or "off", from `PermitRootLogin`. |
| **Key login** | "on" or "off", from `PubkeyAuthentication`. |
| **Tries per connection** | The number of `MaxAuthTries`. |
| **Port** or **Ports** | The ports sshd listens on. |

When password login is on, the row has a ◆ and the section ends with what to do: "To turn it off, create
`/etc/ssh/sshd_config.d/00-caravana.conf` with the line `PasswordAuthentication no`, check from a second terminal that
your key still logs in, then run:" and the command `sudo systemctl reload ssh`, with a **Copy** button. The sentence
names the settings that are on, so it may also name `KbdInteractiveAuthentication no`. The name starts with `00-` so
that sshd reads it before the other files there, such as `50-cloud-init.conf`, which on some images turns passwords
on: sshd keeps the first value it reads for a setting. Keep your first terminal open until the second one has logged
in with your key.

The settings are read without a connection, so "Settings inside a `Match` block of sshd's configuration aren't seen
here." A `Match` block that turns passwords on for some users or addresses doesn't show, and raises no needs-you item.

## Fail2ban

Fail2ban bans addresses that keep failing to log in. Caravana doesn't install it. The section starts with its state:

- "Fail2ban isn't installed. It bans addresses that keep failing to log in. To install it:" and the command
  `sudo apt install fail2ban`.
- "Fail2ban is installed but isn't running, so it bans no one." and the command
  `sudo systemctl enable --now fail2ban`.
- "Fail2ban is running with no jails, so it bans no one."
- "Fail2ban is running with 1 jail." and a table of its jails, `sshd` first.
- "Fail2ban is running." with "The agent couldn't read every jail on its last reading, so some aren't listed." and the
  agent's error under it, when some jails couldn't be read. The table then lists the ones it could.

Each jail has **Banned now**, **Banned in all**, **Failing now** and **Failed in all**, counted since Fail2ban last
started. Under a jail that bans someone, **Banned addresses · 2** opens the addresses it bans now, at most 50 of them
and then how many more there are. A jail that bans no one says "No address is banned." The page shows at most 16
jails. It unbans no address: use `fail2ban-client` on the server for that.

## Logins over SSH

The first table lists the newest logins sshd accepted in the last 7 days, at most ten: **When** (UTC), **User**,
**Method** ("key", "password", or sshd's own word for another method) and **From**, the address the login came from.
With none it says "No one logged in over SSH in the last 7 days."

**Failed in the last 24 hours** counts the failed attempts, such as "143 failed attempts.", and names the addresses
that tried most, at most five, each with its count. An attempt is one connection that didn't log in, however many
passwords or user names it tried. Every server with SSH open to the internet sees such attempts all day. They are
why password login should be off.

## When the page has nothing to show

A part the agent couldn't read says so in one line, and the other parts still show. Under the line the page gives
the agent's own words, as "The agent's error:" and the error, at most 200 characters of it. It says what failed on
the server, such as a command that failed or a file the agent couldn't read. The lines are:

- **Open ports**: "The agent couldn't read every open port on its last reading, so some may not be listed." The ports
  it did read are still listed (see [Open ports](#open-ports)).
- **The firewall**, the first line of **Open ports**: "The agent couldn't read the firewall (`ufw`), so what it lets in isn't
  known." The ports then say **unknown** under **Firewall**, except those that go around it.
- **SSH**: "The agent couldn't read sshd's settings on its last reading."
- **Fail2ban**: "The agent couldn't read Fail2ban on its last reading.", or the line about the jails when the agent
  read only some of them (see [Fail2ban](#fail2ban)).
- **Logins over SSH**: "The agent couldn't read the SSH logins on its last reading." The failed attempts aren't shown
  then either.

A server without sshd says "`sshd` isn't installed on this server.", with no error under it.

A server with no reading at all says why, in place of **SSH**, **Fail2ban** and **Logins over SSH**:

| The page says | What it means | What to do |
| --- | --- | --- |
| "SSH and open ports are read by Caravana's agent on the server. `hel-1` isn't a server Caravana manages." | Nomad knows the server, and no agent of Caravana reports for it. The server's own page says "SSH and open ports aren't read on this server: Caravana doesn't manage it." | If it is the server Caravana runs on, run the installer on it again. A machine that Caravana's installer didn't set up stays unread. |
| "The agent on `hel-2` is older and doesn't read SSH and open ports. Run the installer on it again to update it." | The server's agent is from a release that didn't read these. | On the first server, update Caravana (see [Keeping Caravana up to date](upgrade.md)). On a server you added, run its join command again (see [Updating joined servers](servers.md#updating-joined-servers)). |
| "The agent on `hel-1` hasn't sent its first reading yet. It comes with the agent's next report." | Caravana has no reading from this server since it started. | Wait for the agent's next report. |

When a server hasn't reported for more than 15 minutes, the page keeps its last reading under a notice: "No report
from the agent on `hel-1` for 42 minutes. What follows is its last reading."

Keep a server's agent no newer than Caravana. If you put an earlier release of Caravana back, run that release's
installer on every server too: an earlier Caravana that doesn't know this reading refuses the reports of an agent
that sends it, and those servers then show as not reporting.

## The two needs-you items

Two findings go on the [needs-you list](../operate/monitoring.md#the-needs-you-list), show as a banner on the
server's own page, and are sent to your [notification channels](../operate/notifications.md) when they appear and
when they go. Both are warnings, and there is at most one of each for a server. Neither names an address.

- **SSH on `hel-1` accepts password logins.** Password login is on (see [SSH](#ssh)). Turn it off with the steps the
  page shows.
- **Port `5432/tcp` (`postgres`) on `hel-1` is open to the internet, and it isn't Caravana's or an app's.** With
  several ports it reads "3 ports on `hel-1` are open to the internet, and none of them is Caravana's or an app's:
  `5432/tcp`, `6379/tcp` and `8080/tcp`." It names at most three ports and counts the rest ("and 2 more").

A port is in the second item when **What it is** says "Not Caravana's or an app's" or "Docker, outside Caravana", and
**Firewall** says "lets it in", "off" or "goes around it". A port the firewall blocks is not, and neither is one whose
firewall is "unknown". The DHCP client's ports (68/udp, and 546/udp for IPv6) are left out. A port an app
publishes is never in it: you chose to publish it, so it is listed on the page and raised nowhere.

The item closes when a later reading no longer finds the port open: its program stopped or now listens on `127.0.0.1`
only, or the firewall blocks it. A firewall rule doesn't close a port that Docker publishes: stop that container, or
publish its port on `127.0.0.1` only.

The items are judged only for a server whose reading Caravana holds. For a server Caravana doesn't manage, one with an
older agent, or one that hasn't reported since Caravana started, nothing is opened and nothing is closed. Items from a
reading that has gone old stay until a new reading clears them.

## From the API

`GET /v1/servers/{name}/security` answers the same facts as the page, for owners and admins. A deploy token is refused,
and a name that is no server gets `404` with code `server_not_found`. The two items are the kinds
`server_ssh_password_login` and `server_port_open` of `GET /v1/attention`. The fields are in
[api/openapi.yaml](../../../api/openapi.yaml); see [The HTTP API](../reference/api.md) for tokens and errors.

## See also

- [More servers](servers.md)
- [Published ports](../../published-ports.md)
- [Where Caravana connects](outbound.md)
- [Monitoring and the needs-you list](../operate/monitoring.md)
- [Install](../install.md#what-it-installs), for the firewall the installer sets up
