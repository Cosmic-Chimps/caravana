# Supported systems (branch `alta/tropical-equinox-nf37`)

Supported systems (CodeAlta task `rfhb`, 2026-11-14, on the worktree branch `alta/tropical-equinox-nf37`): the
installer accepts Ubuntu 24.04 LTS, Ubuntu 26.04 LTS, Debian 12 and Debian 13 (amd64 and arm64) and refuses
anything else before changing anything, naming the four (`SUPPORTED_OS` in `install.sh`; `/etc/os-release` is
read as text). The same packages serve every one (`iptables` and `iputils-ping` were added to the list: Debian's
images come without them, the CNI plugins and ufw need the first and the agent's network check pings with the
second), and the preflight refuses plainly when curl is missing for the public-IP lookup. Ubuntu 26.04 confines `wg` with an
AppArmor profile that reads only `/etc/wireguard/**` (lab, observed: `wg setconf` of a file in `/etc/caravana-node`
failed with "fopen: Permission denied"), so the agent's temporary WireGuard config is written there. The Updates page on a
host without Ubuntu's `updates-available` file counts with `apt list --upgradable` (`hostos.Apt`, run by the
sampler inside Caravana's sandbox when `hostos.AptStamp` changes: the apt lists, the dpkg status or apt's
`update-success-stamp`, whose mtime is `checkedAt`), names the host's system in its words (`hostos.Distro.Name`:
"Debian updates") and still says package names need Ubuntu's `pro`. `install-test.sh` takes `IMAGE=` (Lima's
`ubuntu-24.04`, `ubuntu-26.04`, `debian-12`, `debian-13`), reads the VM's distro ID, waits for the counts to be
known, writes and removes the reboot marker as root and refuses a fake Rocky 9 by name; `install-test-all.sh` runs the
four, one after the other. All four passed on 2026-11-15 (about 15 minutes each; Debian's counts came through
`apt list` inside the unit's sandbox, and its package names were refused plainly for want of `pro`). API 0.41.1
(text only).
