package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/acmelog"
	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/notify"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// AttentionKind says what needs the owner (research R9).
type AttentionKind string

// The kinds of item on the needs-you list.
const (
	AttentionDeployFailed AttentionKind = "deploy_failed" // the latest deployment failed or was reverted
	AttentionOutOfMemory  AttentionKind = "out_of_memory" // a copy was killed for passing its memory ceiling
	AttentionRestarting   AttentionKind = "restarting"    // a copy keeps restarting
	AttentionUnhealthy    AttentionKind = "unhealthy"     // a copy fails its health check, outside a rollout
	AttentionBackupFailed AttentionKind = "backup_failed" // a service's newest backup failed
	// AttentionBackupCopyFailed: the newest finished copy of a service's backup to a destination failed
	// (feature 052): a warning, resolved by a later copy that succeeds.
	AttentionBackupCopyFailed    AttentionKind = "backup_copy_failed"
	AttentionRestoreFailed       AttentionKind = "restore_failed"        // a service's newest restore failed
	AttentionNoBackupDestination AttentionKind = "no_backup_destination" // backups are asked for and nowhere to put them
	AttentionScheduleFailed      AttentionKind = "schedule_failed"       // a schedule's newest real run failed (feature 022)
	AttentionScheduleSkipping    AttentionKind = "schedule_skipping"     // a schedule's newest 3 slots were skipped: a warning
	AttentionDomainDNSElsewhere  AttentionKind = "domain_dns_elsewhere"  // a domain's DNS points at another host (feature 023)
	AttentionDomainCertExpiring  AttentionKind = "domain_cert_expiring"  // a domain's certificate is near its end and not renewed
	AttentionDomainCertRefused   AttentionKind = "domain_cert_refused"   // the issuer refused a domain's certificate and DNS points here (task 42f9)
	AttentionDiskNearlyFull      AttentionKind = "disk_nearly_full"      // a watched filesystem of the host is 85 % full or more (feature 025)
	AttentionOSRebootRequired    AttentionKind = "os_reboot_required"    // the host needs a reboot: a failed item (feature 027)
	AttentionOSSecurityUpdates   AttentionKind = "os_security_updates"   // security updates are waiting: a warning (feature 027)
	// AttentionCaravanaUpdateFailed: the newest update of Caravana that finished didn't go through
	// (rolled back, failed, refused or lost) and the running version is still older (feature 030).
	AttentionCaravanaUpdateFailed AttentionKind = "caravana_update_failed"
	// AttentionServerCPUHigh and AttentionServerMemoryHigh: a server's CPU or memory has stayed at or
	// above the owner's threshold (90 % by default) for 10 minutes: a warning, one item per server and
	// kind (metrics.LoadRun, derived from the host samples like the disk kind).
	AttentionServerCPUHigh    AttentionKind = "server_cpu_high"
	AttentionServerMemoryHigh AttentionKind = "server_memory_high"
	// AttentionServerDown: a server that was ready has a Nomad node that is down, disconnected or gone
	// (feature 031). AttentionServerCertExpiring: a joining or ready server's Nomad certificate ends in
	// under 14 days and its agent hasn't renewed it.
	AttentionServerDown         AttentionKind = "server_down"
	AttentionServerCertExpiring AttentionKind = "server_certificate_expiring"
	// AttentionCopiesUnplaced: a service with placement rules has copies Nomad can't place (feature
	// 042). AttentionServerMoveIncomplete: a move of work off a server passed its deadline with
	// movable copies still there, and the server still takes no new work.
	AttentionCopiesUnplaced       AttentionKind = "copies_unplaced"
	AttentionServerMoveIncomplete AttentionKind = "server_move_incomplete"
	// AttentionScaleAtMax: a scaled service runs its maximum and is still over its target (feature 043):
	// a warning.
	AttentionScaleAtMax AttentionKind = "scale_at_max"
	// AttentionImageVulnerable: a service's live image has an advisory at or above the notify level
	// that has a known fix (feature 044), one item per package. A warning, failed when one is critical.
	AttentionImageVulnerable AttentionKind = "image_vulnerable"
	// AttentionCaravanaImageVulnerable: one of Caravana's own images (feature 065) that a running app's live
	// deployment uses has a fixable advisory at or above the notify level. One item per image, about the
	// installation (no app, so only admins see it), always a warning: the owner can't change the image, and
	// a Caravana update brings the fix. image_vulnerable leaves such images out.
	AttentionCaravanaImageVulnerable AttentionKind = "caravana_image_vulnerable"
	// AttentionCertificateExpiring: an uploaded certificate (feature 034) ends inside the warning window
	// or has ended. One item per certificate; nothing renews it. A warning, failed once it has ended.
	AttentionCertificateExpiring AttentionKind = "certificate_expiring"
	// The items of Caravana's own backup (feature 063): there is a backup destination and no recovery key (a
	// warning); the newest backup of Caravana failed; the daily backup is on and none succeeded in 48 hours
	// (a warning). They are about the installation: no app.
	AttentionSelfBackupNoKey  AttentionKind = "self_backup_no_key"
	AttentionSelfBackupFailed AttentionKind = "self_backup_failed"
	AttentionSelfBackupOld    AttentionKind = "self_backup_old"
	// The items of a server's security (feature 069, from the agent's last security block): sshd accepts
	// password logins, and a port is open to the internet that is neither Caravana's own nor an app's
	// published port. Per server, always warnings, with no address (attention_security.go).
	AttentionSSHPasswordLogin AttentionKind = "server_ssh_password_login"
	AttentionServerPortOpen   AttentionKind = "server_port_open"
)

// skippingAt is how many skipped slots in a row make a schedule an item: each
// run takes longer than the time between runs.
const skippingAt = 3

// restartingAt is how many restarts make a copy "keep restarting". One or two
// are an ordinary hiccup; Nomad's own restart policy stops at a few more.
const restartingAt = 3

// recentFailure is how long a copy that failed still counts as a problem. Nomad
// restarts a copy twice, then fails it and schedules a replacement after a
// growing delay (30 s up to an hour), so a crash loop shows as failed copies
// and fresh ones, and no one copy restarts three times.
const recentFailure = time.Hour

// AttentionItem is one thing that needs the owner. It holds the facts; the
// console turns them into a sentence and the API sends them as they are.
type AttentionItem struct {
	Kind    AttentionKind
	AppID   string   // "" for no_backup_destination
	Service string   // "" for deploy_failed and no_backup_destination
	Copies  []string // the copy IDs it is about (copy kinds)
	// Crashes is how many crashes in the last hour the item stands for, by
	// crashesInHour, the one counting rule (restarting and out_of_memory; the
	// server page says it beside a copy: "restarted 4 times in 1 h"). Not in
	// the API's item.
	Crashes    int
	Deployment string // deploy_failed: the deployment ID
	// Project, Environment and AppName are where AppID is, from the stored place
	// (empty without an AppID).
	Project, Environment, AppName string
	// DeploymentStatus is the deployment's final status, failed or reverted,
	// for deploy_failed.
	DeploymentStatus store.Status
	Version          *uint64 // deploy_failed: its job version, when registered
	// Schedule and ScheduleID name the schedule of the schedule kinds; Service
	// is then the schedule's service.
	Schedule, ScheduleID string
	// ExitCode is a failed run's exit code, when it exited with one
	// (schedule_failed). Notifications carry it; the API's item doesn't.
	ExitCode *int
	// Destination is the backup destination of backup_failed (where the failed backup was going; ""
	// for a record from before destinations had names) and of backup_copy_failed (the destination the
	// failed copy was going to), feature 052.
	Destination string
	// Domain is the host of the domain kinds (feature 023); Service is then
	// the service it goes to. AddressSeen is, for domain_dns_elsewhere, the
	// first address its DNS gave that isn't this host's; ExpiresAt is, for
	// domain_cert_expiring, when its certificate ends.
	Domain      string
	AddressSeen string
	// Issuer and ACME are, for domain_cert_refused, the issuer's name ("" when the installation
	// doesn't say) and the problem Traefik's log gave for the last order (type, status, address,
	// retry time; never the CA's text). When is the time of that failure. Detail is the sentence.
	Issuer string
	ACME   acmelog.Problem
	// AlsoHere is, for domain_dns_elsewhere, true when DNS also answers this
	// host's own address, so AddressSeen is a record to remove, not to change.
	// It is not in the API's item: Detail says it.
	AlsoHere bool
	// Proxy is, for domain_dns_elsewhere, edge.ProxyCloudflare when every address DNS gave that isn't
	// this host's is Cloudflare's (task 3xmk): the domain is behind Cloudflare's proxy and has no
	// certificate of its own yet. The item is then a warning, not a failure: visitors reach it
	// through Cloudflare. It is not in the API's item: Detail and Level say it.
	Proxy     string
	ExpiresAt *time.Time
	// Mount is the filesystem of disk_nearly_full (feature 025; the item has no
	// app). Holds is what is on it ("nomad", "docker"), UsedPercent how full
	// the newest sample says it is, FreeBytes what is left, and Level whether
	// it is a warning (from 85 %) or failed (from 95 %).
	Mount       string
	Holds       []string
	UsedPercent float64
	FreeBytes   int64
	Level       metrics.DiskLevel
	// Remote is true for a disk of a server other than the one Caravana runs on (feature 031): its key
	// carries the server's name, while the local server's keeps the key it had with one server. Server
	// (below) is set for a disk item only when the cluster has more than one server.
	Remote bool
	// node is the Nomad node ID of a disk or load item, until diskItems or loadItems has named its
	// server.
	node string
	// Threshold and HeldMinutes are the load items' facts (server_cpu_high, server_memory_high):
	// the percent the owner set, and how long the samples have been at or above it as of the newest
	// one. UsedPercent is the newest sample; Server is set when the cluster has more than one server
	// (Remote and the key are as a disk's, see problemKey); Level is warning.
	Threshold   float64
	HeldMinutes int
	// InstalledKernel, RunningKernel and Packages are the reboot item's facts
	// (os_reboot_required): the newest installed kernel release, the node's, and
	// the packages that asked for the reboot. Updates and Security are the
	// security item's (os_security_updates): the counts the host's list says.
	// The host's items have no app; Detail is their sentence.
	InstalledKernel, RunningKernel string
	Packages                       []string
	Updates, Security              int
	// UpdateRunID, UpdateVersion, UpdateFrom, UpdateState and UpdateReason are the update item's
	// facts (caravana_update_failed, feature 030): the run, the version it was for and the one it
	// left, its final state and the updater's one-line reason. The item has no app; Detail is its
	// sentence and Level says failed (state failed) or warning (the other states).
	UpdateRunID, UpdateVersion, UpdateFrom, UpdateState, UpdateReason string
	// Ports are the ports server_port_open names (at most three: "5432/tcp" and the program that holds
	// it) and PortsMore how many more there are (feature 069). The item carries no address.
	Ports     []AttentionPort
	PortsMore int
	// Server is the name of the server of the server kinds (feature 031); ExpiresAt is then, for
	// server_certificate_expiring, when its certificate ends. The items have no app; Detail is their
	// sentence. A disk_nearly_full item has it too, when the cluster has more than one server.
	Server string
	// Queued is how many copies of copies_unplaced Nomad has queued with no node to put them on; Left
	// is how many movable copies server_move_incomplete says still run on the server (feature 042).
	Queued, Left int
	// Count is scale_at_max's service count, which is its maximum (feature 043).
	Count int
	// The facts of image_vulnerable (feature 044): the package and its installed version, the worst
	// of its advisories at or above the notify level that have a fix (its ID, its severity and the
	// versions that fix it), how many more such advisories the package has, whether one is known to
	// be exploited, and the image's digest. The item's Level is failed when one is critical. Names and
	// versions from the scanner's database only, never anything the app wrote.
	Package, PackageVersion string
	FixedIn                 []string
	Advisory, Severity      string
	Image                   string
	MoreAdvisories          int
	KEV                     bool
	// The update that fixes an image_vulnerable item (feature 066): the image to write in the app
	// (UpdateRef, the stored one for a moved tag), what kind of newer image it is ("tag", "patch" or
	// "minor") and the fixable critical and high findings it fixes. All zero when the service has no
	// update that is better than what it runs: the item is then listed for a known exploited finding.
	UpdateRef, UpdateKind                string
	UpdateFixesCritical, UpdateFixesHigh int
	// Raised is set on an item of Attention.Findings whose package is on the needs-you list too: actionable, at
	// the notify level (task w9vf). The findings tag is marked only for a raised one. Not in the API.
	Raised bool
	// The facts of caravana_image_vulnerable (feature 065), beside Image and the worst package's
	// Package, PackageVersion, Advisory, Severity and FixedIn above: the console's name of the image,
	// how many fixable packages it has at or above the notify level and how many apps run it.
	ImageName string
	Fixable   int
	UsedBy    int
	// Certificate is the ID of the uploaded certificate of certificate_expiring (feature 034) and
	// Names its DNS names; ExpiresAt is when it ends. The item has no app: Detail is its sentence, and
	// Level says warning or failed (once it has ended).
	Certificate string
	Names       []string
	// SelfBackupHours is, for self_backup_old, the hours since the last good backup of Caravana
	// (0: none ever, since the key was made).
	SelfBackupHours int
	When            time.Time
	// Detail is the raw fact: Nomad's description, the deploy or backup error,
	// or, for the schedule kinds, a sentence in Caravana's words. Never a
	// run's output.
	Detail string
}

// AttentionPort is a port a server_port_open item names. Process is the program that holds it, "" when the
// agent couldn't say.
type AttentionPort struct {
	Port     int
	Protocol string
	Process  string
}

// Name is the port as the page writes it: "5432/tcp".
func (p AttentionPort) Name() string { return strconv.Itoa(p.Port) + "/" + p.Protocol }

// Attention is the needs-you list.
type Attention struct {
	Items []AttentionItem // newest first
	// Findings is an image_vulnerable item for every package with a fixable critical or high finding in the
	// apps the viewer may see, whatever the notify level, in the scanner's order; Raised marks the packages
	// Items lists too (actionable, at the notify level: feature 066). An app's findings tag counts them all
	// and is marked only for a raised one (task w9vf). It isn't part of the API's needs-you list.
	Findings      []AttentionItem
	CopiesUnknown bool // Nomad couldn't be read: the copy kinds are missing
	// CopiesTimedOut says why, when CopiesUnknown: every read of Nomad that failed was cut short by
	// Caravana's own limit (NomadTimedOut), so Nomad was reached and didn't answer in time. One read that
	// found Nomad unreachable makes it false. It is for the console's words only, not part of the API's
	// needs-you list (copiesUnknown says the rest).
	CopiesTimedOut bool
	// DisksUnknown says the host wasn't sampled in the last 5 minutes (or
	// ever): the disk kind is missing because it couldn't be judged, not
	// because the disks are fine, so the notifier sends no "resolved" for it.
	// The two load kinds (server_cpu_high, server_memory_high) come from the same host samples and
	// are judged under the same conditions, so this and DisksUnjudged cover them too; the names are
	// the API's (`disksUnknown`) and stay.
	DisksUnknown bool
	// DisksUnjudged names the servers whose host samples weren't judged: their newest host sample is
	// over 5 minutes old or there is none (feature 031). "" is the server Caravana runs on, else the
	// server's name; it is the third part of a disk item's key and the last part of a load item's. A
	// problem of such a server is neither opened nor resolved. DisksUnknown is true when no server was
	// judged.
	DisksUnjudged []string

	// OSUnknown says the host's OS files weren't read in the last 5 minutes (or
	// ever): the two OS kinds are missing because they couldn't be judged, so the
	// notifier sends no "resolved" for them.
	OSUnknown bool
	// ServersUnknown says Nomad's nodes couldn't be read: server_down is missing because it couldn't be
	// judged, not because the servers are up, so the notifier sends no "resolved" for it.
	ServersUnknown bool
	// SecurityUnjudged names the servers whose security block the console doesn't hold (feature 069): one that
	// has made no sync since the console started, an older agent, a server with no agent. The two security
	// kinds of such a server are neither opened nor resolved, so a console restart sends no "resolved".
	SecurityUnjudged []string
	// ScansOff says the image scanner isn't installed: image_vulnerable isn't derived, and the
	// notifier sends no "resolved" for it (feature 044).
	ScansOff bool
}

// Attention builds the needs-you list from what is stored and what Nomad
// says now (research R9). Nothing is kept: an item is there while its
// condition is, so it needs no acknowledging and goes by itself. When Nomad
// can't be read the error is logged and the list says its copies are unknown,
// as ListApps does for statuses.
func (s *Service) Attention(ctx context.Context) (Attention, error) {
	apps, err := s.store.ListApps(ctx)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	latest, err := s.store.LatestDeployments(ctx)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	backups, restores, err := s.store.LatestBackupRuns(ctx)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	_, destErr := s.store.GetBackupDestination(ctx)
	if destErr != nil && !errors.Is(destErr, store.ErrNotFound) { // not found is "no destination"
		return Attention{}, fmt.Errorf("attention: %w", destErr)
	}
	scheds, err := s.scheduleFactsOf(ctx)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	domains, err := s.store.ListDomainChecks(ctx)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	copies, copiesErr := s.deployer.AllCopies(ctx)
	if copiesErr != nil {
		s.log.Warn("can't read copies from Nomad; the needs-you list leaves them out", "error", copiesErr)
	}
	out := attentionOf(time.Now(), apps, latest, copies, copiesErr, backups, restores, destErr == nil, scheds, domains)
	s.nameIssuer(ctx, out.Items)
	hj, err := s.judgeHosts(ctx, s.clock.Now().UTC())
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	disks, err := s.diskItems(ctx, s.clock.Now().UTC(), hj)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.DisksUnknown, out.DisksUnjudged = !hj.known, hj.unjudged
	out.Items = append(out.Items, disks...)
	load, err := s.loadItems(ctx, s.clock.Now().UTC(), hj)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.Items = append(out.Items, load...)
	osItems, osKnown := s.osItems(s.clock.Now().UTC())
	out.OSUnknown = !osKnown
	if dir, err := s.directory(ctx); err == nil && dir.multi() {
		if n, ok := dir.local(); ok {
			nameOSItems(osItems, n.Name)
		}
	}
	out.Items = append(out.Items, osItems...)
	updateItems, err := s.updateItems(ctx)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.Items = append(out.Items, updateItems...)
	serverItems, serversKnown, err := s.serverItems(ctx, s.clock.Now().UTC())
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.ServersUnknown = !serversKnown
	out.Items = append(out.Items, serverItems...)
	securityItems, securityUnjudged, err := s.securityItems(ctx, s.clock.Now().UTC())
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.SecurityUnjudged = securityUnjudged
	out.Items = append(out.Items, securityItems...)
	placementItems, placementErr := s.placementItems(ctx, apps, s.clock.Now().UTC())
	if placementErr != nil {
		out.CopiesUnknown = true // copies_unplaced comes from Nomad's job summaries, like the copy kinds
	}
	out.CopiesTimedOut = onlyStalls(copiesErr, placementErr)
	out.Items = append(out.Items, placementItems...)
	scaleItems, err := s.scaleItems(ctx, apps, s.clock.Now().UTC())
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.Items = append(out.Items, scaleItems...)
	copyItems, err := s.backupCopyItems(ctx, apps)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.Items = append(out.Items, copyItems...)
	scanItems, allFindings, caravanaItems, scansOff, err := s.scanItems(ctx, apps)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.ScansOff = scansOff
	out.Findings = allFindings
	out.Items = append(out.Items, scanItems...)
	out.Items = append(out.Items, caravanaItems...)
	certItems, err := s.certificateItems(ctx)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.Items = append(out.Items, certItems...)
	selfItems, err := s.selfBackupItems(ctx)
	if err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	out.Items = append(out.Items, selfItems...)
	if out.Items, err = s.withoutUploadedExpiring(ctx, out.Items, domains); err != nil {
		return Attention{}, fmt.Errorf("attention: %w", err)
	}
	// A member sees the items of the places where their role is view or more; the items that
	// belong to no place (servers, disks, the host's updates, Caravana's own update, a missing
	// backup destination) are for owners and admins (feature 053).
	if v := s.visible(ctx); !v.all {
		out.Items = slices.DeleteFunc(out.Items, func(it AttentionItem) bool { return !v.attentionItem(it) })
		out.Findings = slices.DeleteFunc(out.Findings, func(it AttentionItem) bool { return !v.attentionItem(it) })
	}
	sortAttention(out.Items)
	return out, nil
}

// hostJudging is what the kinds derived from the host samples (disks, CPU and memory) share: which
// servers' newest host sample is fresh enough to judge (feature 025, 031).
type hostJudging struct {
	dir serverDirectory
	// fresh is the newest host row of each server that is judged: under 5 minutes old and named.
	fresh []store.HostSample
	// latest is the newest of their times.
	latest time.Time
	// known is false when no server could be judged, and the list then has no such item either way.
	known bool
	// unjudged names the servers that weren't judged (see Attention.DisksUnjudged).
	unjudged []string
}

// slotOf says where a node's items sit: slot is the server part of the item's key ("" for the server
// Caravana runs on, else the server's name), remote that it is another server, and ok false for a server
// that is gone, which nothing is judged for.
func (h hostJudging) slotOf(nodeID string) (slot string, remote, ok bool) {
	n, found := h.dir.byID(nodeID)
	switch {
	case !found && len(h.dir.nodes) == 0:
		return "", false, true // with no directory the one node sampled is the server Caravana runs on
	case !found:
		return "", false, false
	case n.Local:
		return "", false, true
	}
	return n.Name, true, true
}

// serverName is the name an item says its server by: only a cluster of several servers names one.
func (h hostJudging) serverName(nodeID string) string {
	if !h.dir.multi() {
		return ""
	}
	n, _ := h.dir.byID(nodeID)
	return n.Name
}

// judgeHosts reads the newest host sample of every server and sorts the servers into judged (fresh) and
// not: one whose newest sample is over 5 minutes old, or that was never sampled, is not judged, and
// neither is another server's judging affected.
func (s *Service) judgeHosts(ctx context.Context, now time.Time) (hostJudging, error) {
	hosts, err := s.store.NewestHosts(ctx)
	if err != nil {
		return hostJudging{}, err
	}
	if len(hosts) == 0 {
		return hostJudging{}, nil
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return hostJudging{}, err
	}
	if len(dir.nodes) == 0 && len(hosts) > 1 {
		return hostJudging{}, nil // several nodes were sampled and none can be named: judge nothing
	}
	h := hostJudging{dir: dir}
	for _, row := range hosts {
		slot, _, ok := h.slotOf(row.Node)
		if !ok {
			continue
		}
		if metrics.Stale(row.TS, now) {
			h.unjudged = append(h.unjudged, slot)
			continue
		}
		h.fresh = append(h.fresh, row)
		if row.TS.After(h.latest) {
			h.latest = row.TS
		}
	}
	// A server of the directory that was never sampled isn't judged either: nothing is known of it.
	sampled := map[string]bool{}
	for _, row := range hosts {
		sampled[row.Node] = true
	}
	for _, n := range dir.nodes {
		if !sampled[n.ID] {
			slot, _, _ := h.slotOf(n.ID)
			h.unjudged = append(h.unjudged, slot)
		}
	}
	h.known = len(h.fresh) > 0
	return h, nil
}

// diskItems is the disk kind (feature 025, ruling 8), derived from the stored
// host rows on every read like the rest of the list, one item per server and
// mount (feature 031). hj says which servers are judged. The history is read only
// for a filesystem that is at 83 % or more in the newest sample, since an item
// can't be open below that.
func (s *Service) diskItems(ctx context.Context, now time.Time, hj hostJudging) ([]AttentionItem, error) {
	if !hj.known {
		return nil, nil
	}
	var newest []store.DiskSample
	for _, row := range hj.fresh {
		rows, err := s.store.DiskRows(ctx, store.MinuteRes, row.TS, row.TS.Add(time.Second))
		if err != nil {
			return nil, err
		}
		for _, d := range rows {
			if d.Node == row.Node {
				newest = append(newest, d)
			}
		}
	}
	history, err := s.diskHistory(ctx, now, hj.latest, newest)
	if err != nil {
		return nil, err
	}
	var items []AttentionItem
	for _, it := range diskItemsOf(newest, history) {
		_, remote, ok := hj.slotOf(it.node)
		if !ok {
			continue
		}
		it.Remote = remote
		it.Server = hj.serverName(it.node)
		it.Detail = notify.DiskSentenceOn(it.Server, it.Mount, it.UsedPercent, it.FreeBytes)
		items = append(items, it)
	}
	return items, nil
}

// diskHistory reads the disk rows that decide whether an item is open: the
// history of every filesystem, only when one of the newest sample's is at 83 %
// or more (an item can't be open below that, so the others need no history).
// The needs-you item and the host's meters both read the open state from it,
// so the two never disagree.
func (s *Service) diskHistory(ctx context.Context, now, sampleAt time.Time, newest []store.DiskSample) ([]store.DiskSample, error) {
	needsHistory := false
	for _, d := range newest {
		if metrics.UsedPercent(d.UsedMB, d.FreeMB) >= metrics.DiskResolvePercent {
			needsHistory = true
		}
	}
	if !needsHistory {
		return nil, nil
	}
	// The minute rows cover 48 hours; the 10-minute rows before them reach
	// back 8 days (they overlap the minute rows, so only the older ones).
	edge := now.Add(-store.MinuteKeep)
	older, err := s.store.DiskRows(ctx, store.SlotRes, now.Add(-store.SlotKeep), edge)
	if err != nil {
		return nil, err
	}
	recent, err := s.store.DiskRows(ctx, store.MinuteRes, edge, sampleAt.Add(time.Second))
	if err != nil {
		return nil, err
	}
	return append(older, recent...), nil
}

// diskRun reads a filesystem's open state from its newest sample and the
// history (metrics.DiskRun: it opens at 85 % and stays open down to 83 %).
func diskRun(mount string, d store.DiskSample, history []store.DiskSample) (open bool, when time.Time) {
	var samples []metrics.DiskSample
	for _, r := range history {
		if r.Mount == mount && r.Node == d.Node {
			samples = append(samples, metrics.DiskSample{At: r.TS, UsedPercent: metrics.UsedPercent(r.UsedMB, r.FreeMB)})
		}
	}
	if len(samples) == 0 || !samples[len(samples)-1].At.Equal(d.TS) {
		samples = append(samples, metrics.DiskSample{At: d.TS, UsedPercent: metrics.UsedPercent(d.UsedMB, d.FreeMB)})
	}
	slices.SortStableFunc(samples, func(a, b metrics.DiskSample) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.UsedPercent, b.UsedPercent))
	})
	return metrics.DiskRun(samples)
}

// diskItemsOf is the pure part: one item for each filesystem (of each node) of
// the newest samples whose history, oldest first, leaves it open (metrics.DiskRun:
// it opens at 85 % and stays open down to 83 %). A filesystem only the history
// has (no longer watched) gives none. The item has the node's ID until
// diskItems names the server. history may be empty when no filesystem is near
// the line.
func diskItemsOf(newest, history []store.DiskSample) []AttentionItem {
	var items []AttentionItem
	for _, d := range newest {
		pct := metrics.UsedPercent(d.UsedMB, d.FreeMB)
		open, when := diskRun(d.Mount, d, history)
		if !open {
			continue
		}
		free := d.FreeMB << 20
		items = append(items, AttentionItem{
			Kind: AttentionDiskNearlyFull, Mount: d.Mount, Holds: strings.Split(d.Holds, ","), node: d.Node,
			UsedPercent: pct, FreeBytes: free, Level: metrics.DiskState(pct, true).Level, When: when,
			Detail: notify.DiskSentence(d.Mount, pct, free),
		})
	}
	return items
}

// scheduleFacts is what the schedule kinds are derived from (feature 022,
// research R5): the stored schedules, each one's newest run that ended and
// was neither skipped nor stopped (store.LatestScheduleRuns), and when the
// newest skipped slot was for each schedule whose newest 3 slots were skipped.
type scheduleFacts struct {
	Schedules []store.ScheduleRecord
	Latest    []store.ScheduleRunRecord
	Skipping  map[string]time.Time // schedule ID → its newest skipped slot
}

// scheduleFactsOf reads the scheduleFacts: one query for the schedules, one
// for their newest runs, and one per unpaused schedule for its skip streak
// (and one more when the streak is 3, for its time).
func (s *Service) scheduleFactsOf(ctx context.Context) (scheduleFacts, error) {
	scheds, err := s.store.ListSchedules(ctx, "")
	if err != nil {
		return scheduleFacts{}, err
	}
	latest, err := s.store.LatestScheduleRuns(ctx)
	if err != nil {
		return scheduleFacts{}, err
	}
	out := scheduleFacts{Schedules: scheds, Latest: latest, Skipping: map[string]time.Time{}}
	for _, sc := range scheds {
		if sc.PausedAt != nil {
			continue // a paused schedule skips nothing more
		}
		n, err := s.store.SkipStreak(ctx, sc.ID)
		if err != nil {
			return scheduleFacts{}, err
		}
		if n < skippingAt {
			continue
		}
		newest, err := s.store.ListRuns(ctx, sc.ID, 1)
		if err != nil {
			return scheduleFacts{}, err
		}
		if len(newest) == 1 {
			out.Skipping[sc.ID] = finishedOr(newest[0].FinishedAt, newest[0].StartedAt)
		}
	}
	return out, nil
}

// onlyStalls says that at least one of the reads failed and every one that failed was a Nomad that didn't
// answer within Caravana's limit (NomadTimedOut). A read that found Nomad unreachable, or refused, is a
// different cause with different words, and wins.
func onlyStalls(errs ...error) bool {
	failed := false
	for _, err := range errs {
		if err == nil {
			continue
		}
		failed = true
		if !NomadTimedOut(err.Error()) {
			return false
		}
	}
	return failed
}

// attentionOf applies the rules of data-model "Attention item". It is pure:
// no I/O, so the table test calls it directly. copiesErr is non-nil when
// Nomad couldn't be read; copies is then ignored and the list says so.
//
// A copy gives at most one item, the first that fits of out of memory,
// restarting and unhealthy, and copies of the version a failed deployment
// registered give none: the failed deploy is the one problem. Copy items of
// one kind in one service become one item.
func attentionOf(now time.Time, apps []store.AppRecord, latest map[string]store.DeploymentRecord,
	copies map[string][]Copy, copiesErr error,
	backups []store.BackupRecord, restores []store.RestoreRecord, hasDestination bool, scheds scheduleFacts,
	domains []store.DomainCheckRecord) Attention {

	out := Attention{CopiesUnknown: copiesErr != nil}
	known := map[string]store.AppRecord{} // the apps, by ID
	var noDestination *time.Time          // the newest update of an app that wants backups

	for _, rec := range apps {
		a := rec.App
		known[a.ID] = rec
		d, hasLatest := latest[a.ID]
		failed := hasLatest && (d.Status == store.StatusFailed || d.Status == store.StatusReverted)
		rollingOut := hasLatest && (d.Status == store.StatusPending || d.Status == store.StatusRunning)

		if failed {
			out.Items = append(out.Items, AttentionItem{
				Kind: AttentionDeployFailed, AppID: a.ID, Deployment: d.Deployment.ID,
				DeploymentStatus: d.Status, Version: d.JobVersion, When: d.UpdatedAt, Detail: d.Error,
			})
		}
		for _, svc := range a.Services {
			if svc.Backup != nil && !hasDestination && (noDestination == nil || rec.UpdatedAt.After(*noDestination)) {
				t := rec.UpdatedAt
				noDestination = &t
			}
		}

		// A stopped app (feature 020.5) has no copies on purpose: its ended
		// copies are no crash, and the copy kinds have nothing to say.
		if copiesErr != nil || rec.StoppedAt != nil {
			continue
		}
		var skip *uint64 // the job version a failed deployment registered
		if failed {
			skip = d.JobVersion
		}
		out.Items = append(out.Items, copyItems(now, a.ID, copies[a.ID], skip, rollingOut)...)
	}

	for _, b := range backups {
		rec, ok := known[b.AppID]
		if ok && b.Status == store.BackupFailed && keepsBackups(rec, b.Service) {
			out.Items = append(out.Items, AttentionItem{
				Kind: AttentionBackupFailed, AppID: b.AppID, Service: b.Service, Destination: b.Destination,
				When: finishedOr(b.FinishedAt, b.StartedAt), Detail: b.Message,
			})
		}
	}
	for _, r := range restores {
		rec, ok := known[r.AppID]
		if ok && r.Status == store.BackupFailed && keepsBackups(rec, r.Service) {
			out.Items = append(out.Items, AttentionItem{
				Kind: AttentionRestoreFailed, AppID: r.AppID, Service: r.Service,
				When: finishedOr(r.FinishedAt, r.CreatedAt), Detail: r.Message,
			})
		}
	}
	if noDestination != nil {
		out.Items = append(out.Items, AttentionItem{Kind: AttentionNoBackupDestination, When: *noDestination})
	}
	out.Items = append(out.Items, scheduleItems(known, scheds)...)
	out.Items = append(out.Items, domainItems(now, known, domains)...)

	for i, it := range out.Items {
		if rec, ok := known[it.AppID]; ok {
			out.Items[i].Project, out.Items[i].Environment, out.Items[i].AppName = rec.Place.Project, rec.Place.Environment, rec.Place.Name
		}
	}

	sortAttention(out.Items)
	return out
}

// sortAttention orders the list newest first, then by app, service, kind and
// what the item is about, so the same facts always give the same list.
func sortAttention(items []AttentionItem) {
	slices.SortStableFunc(items, func(a, b AttentionItem) int {
		return cmp.Or(
			b.When.Compare(a.When), // newest first
			strings.Compare(a.AppID, b.AppID),
			strings.Compare(a.Service, b.Service),
			strings.Compare(string(a.Kind), string(b.Kind)),
			strings.Compare(a.ScheduleID, b.ScheduleID),
			strings.Compare(a.Domain, b.Domain),
			strings.Compare(a.Certificate, b.Certificate),
			strings.Compare(a.Mount, b.Mount),
			strings.Compare(a.Image, b.Image),
		)
	})
}

// copyItems turns one app's copies into items, per service (data-model
// "Attention item"). Considered are the copies that haven't ended, and the
// ones that failed within recentFailure: stopped and disconnected copies never
// count (see consideredCopy), and neither do copies of skip, the version a failed deployment registered (that
// deploy is the one problem). In a service:
//
//   - copies killed for memory are one out_of_memory item;
//   - of the others, restarts plus one per failed copy reaching restartingAt
//     is one restarting item over the copies that restarted or failed. The
//     restarts Caravana asked for (a volume backup's) don't count, and
//     neither do those of a copy that hasn't restarted within recentFailure;
//   - a copy failing its health check, outside a rollout, that is in neither
//     is one unhealthy item. A copy gives at most one item.
func copyItems(now time.Time, appID string, copies []Copy, skip *uint64, rollingOut bool) []AttentionItem {
	var services []string // in the order they first show up
	byService := map[string][]Copy{}
	for _, c := range copies {
		if !consideredCopy(now, c) || (skip != nil && c.Version == *skip) {
			continue
		}
		if _, ok := byService[c.Service]; !ok {
			services = append(services, c.Service)
		}
		byService[c.Service] = append(byService[c.Service], c)
	}

	var items []AttentionItem
	for _, name := range services {
		oom := AttentionItem{Kind: AttentionOutOfMemory, AppID: appID, Service: name}
		restarting := AttentionItem{Kind: AttentionRestarting, AppID: appID, Service: name}
		unhealthy := AttentionItem{Kind: AttentionUnhealthy, AppID: appID, Service: name}
		var crashing []Copy // the copies that aren't out of memory
		var oomCopies []Copy
		for _, c := range byService[name] {
			if c.OutOfMemory {
				oom.add(c, eventTime(c))
				oomCopies = append(oomCopies, c)
				continue
			}
			crashing = append(crashing, c)
			if copyCrashes(now, c) > 0 { // a failed copy counts at least one
				restarting.add(c, eventTime(c))
			}
		}
		restarts := crashesInHour(now, crashing)
		if restarts < restartingAt {
			restarting.Copies = nil // too few to be a loop: those copies are judged on their health alone
		}
		restarting.Crashes = restarts
		oom.Crashes = max(crashesInHour(now, oomCopies), 1) // a kill that left no restart behind is still one
		for _, c := range byService[name] {
			if c.Status == deploy.CopyUnhealthy && !rollingOut && !c.OutOfMemory && !slices.Contains(restarting.Copies, c.ID) {
				start := time.Time{}
				if c.StartedAt != nil {
					start = *c.StartedAt
				}
				unhealthy.add(c, start)
			}
		}
		for _, it := range []AttentionItem{oom, restarting, unhealthy} {
			if len(it.Copies) > 0 {
				items = append(items, it)
			}
		}
	}
	return items
}

// copyCrashes is how many crashes one copy counts for: the restarts nobody
// asked for, plus one when it failed. A volume backup restarts the copy's
// tasks, and three nightly backups must not make a healthy app look like a
// crash loop; Restarts and RequestedRestarts are sums over the same tasks (see
// deploy.Copy), so the difference is the crashes. A copy's restarts add up over
// its whole life: one that last restarted more than recentFailure ago has run
// cleanly since, so its old restarts are no loop any more (as for a copy that
// failed long ago, which isn't considered at all, see consideredCopy).
func copyCrashes(now time.Time, c Copy) int {
	crashes := max(c.Restarts-c.RequestedRestarts, 0)
	if c.Status != deploy.CopyFailed && (c.LastRestart == nil || now.Sub(*c.LastRestart) > recentFailure) {
		crashes = 0
	}
	if c.Status == deploy.CopyFailed {
		crashes++
	}
	return crashes
}

// consideredCopy says a copy counts for the crash rules: it hasn't ended, or
// it failed within recentFailure. Stopped copies never count, and neither does a
// disconnected one: its server stopped answering, so nobody knows how it is doing,
// and the server's own item (server_down, once Nomad has given up on its copies)
// speaks for it. Its restarts are old news and its health is unknown.
func consideredCopy(now time.Time, c Copy) bool {
	if c.Status == deploy.CopyDisconnected {
		return false
	}
	failedRecently := c.Status == deploy.CopyFailed && c.FinishedAt != nil && now.Sub(*c.FinishedAt) <= recentFailure
	return !c.Terminal || failedRecently
}

// crashesInHour is the one counting rule of a crash loop (feature 025, R6): the
// restarts nobody asked for of the considered copies that restarted within the
// hour, plus one per copy that failed within it. At restartingAt (3) it is the
// needs-you item "restarting"; the monitoring page calls a service restarting
// from 2 (metrics.RestartsInHour). The copies are of one service: the sum
// doesn't look at their names.
func crashesInHour(now time.Time, copies []Copy) int {
	n := 0
	for _, c := range copies {
		if consideredCopy(now, c) {
			n += copyCrashes(now, c)
		}
	}
	return n
}

// add puts a copy on a copy item. The item is dated by its newest copy, and
// says what Nomad says of that one.
func (it *AttentionItem) add(c Copy, when time.Time) {
	it.Copies = append(it.Copies, c.ID)
	if len(it.Copies) == 1 || when.After(it.When) {
		it.When, it.Detail = when, c.Description
	}
}

// eventTime is when a copy last restarted or ended, or started when neither
// has happened; the zero time when none is known.
func eventTime(c Copy) time.Time {
	var newest time.Time
	for _, t := range []*time.Time{c.LastRestart, c.FinishedAt} {
		if t != nil && t.After(newest) {
			newest = *t
		}
	}
	if newest.IsZero() && c.StartedAt != nil {
		return *c.StartedAt
	}
	return newest
}

// scheduleItems are the schedule kinds (feature 022, research R5). A schedule
// whose newest run that ended, and was neither skipped nor stopped, failed (an
// exit code, its limit, it couldn't start) is schedule_failed: a slot skipped
// or a run the owner stopped since neither hides nor clears it, and a later ok
// run clears it. A schedule whose newest 3 slots were skipped is
// schedule_skipping (facts.Skipping holds unpaused schedules only). A schedule
// or an app that no longer exists has no item. The words are Caravana's own,
// never a run's output.
func scheduleItems(apps map[string]store.AppRecord, facts scheduleFacts) []AttentionItem {
	byID := make(map[string]store.ScheduleRecord, len(facts.Schedules))
	for _, sc := range facts.Schedules {
		byID[sc.ID] = sc
	}
	var items []AttentionItem
	for _, r := range facts.Latest {
		sc, ok := byID[r.ScheduleID]
		if _, known := apps[sc.AppID]; !ok || !known || !runFailed(r.Status) {
			continue
		}
		items = append(items, AttentionItem{
			Kind: AttentionScheduleFailed, AppID: sc.AppID, Service: sc.Service, Schedule: sc.Name, ScheduleID: sc.ID,
			ExitCode: failedExitCode(r), When: finishedOr(r.FinishedAt, r.StartedAt), Detail: runFailedSentence(r, sc.StopAfter),
		})
	}
	for _, sc := range facts.Schedules {
		at, skipping := facts.Skipping[sc.ID]
		rec, known := apps[sc.AppID]
		// The owner stopped a stopped app: its skipped slots are no problem.
		if !skipping || !known || rec.StoppedAt != nil {
			continue
		}
		items = append(items, AttentionItem{
			Kind: AttentionScheduleSkipping, AppID: sc.AppID, Service: sc.Service, Schedule: sc.Name, ScheduleID: sc.ID,
			When: at,
			Detail: fmt.Sprintf("%s has been skipped %d times: each run takes longer than the time between runs.",
				sc.Name, skippingAt),
		})
	}
	return items
}

// domainItems are the domain kinds (feature 023), from the cached checks: a
// row whose state is dns_elsewhere or cert_expiring is an item while its app
// exists, isn't stopped, and still has the host (as a domain, or as the pair
// a domain's wwwRedirect redirects). A row is one check's facts, so a check
// that couldn't be made never opens or clears an item by itself: the row
// keeps the last state until a check says otherwise.
func domainItems(now time.Time, apps map[string]store.AppRecord, checks []store.DomainCheckRecord) []AttentionItem {
	var items []AttentionItem
	for _, c := range checks {
		var kind AttentionKind
		order := orderOf(&c)
		switch edge.State(c.State) {
		case edge.StateDNSElsewhere:
			kind = AttentionDomainDNSElsewhere
		case edge.StateCertExpiring:
			kind = AttentionDomainCertExpiring
		case edge.StateCertPending:
			// The issuer said no and DNS points here: nothing but the owner, or a new order, changes that.
			if !order.Refused() || !factsOf(c).DNS.PointsHere() {
				continue
			}
			kind = AttentionDomainCertRefused
		default:
			continue
		}
		rec, ok := apps[c.AppID]
		if !ok || rec.StoppedAt != nil || !hasHost(rec.App, c.Host) {
			continue
		}
		it := AttentionItem{Kind: kind, AppID: c.AppID, Service: c.Service, Domain: c.Host, When: c.CheckedAt}
		if kind == AttentionDomainCertRefused {
			it.When = order.LastError.At
			it.ACME, _ = order.Problem()
			if until := order.LimitedUntil(); !until.IsZero() {
				it.ACME.RetryAfter = until
			}
			it.Detail = order.Refusal("") // Attention names the issuer
			items = append(items, it)
			continue
		}
		if kind == AttentionDomainDNSElsewhere {
			it.AddressSeen = firstElsewhere(c.DNSSeen, c.DNSExpected)
			it.AlsoHere = it.AddressSeen != "" && slices.ContainsFunc(c.DNSSeen, func(a string) bool { return slices.Contains(c.DNSExpected, a) })
			it.Level = metrics.DiskFailed
			// edge's rule, as the Domains page reads it (DNS.Proxy): every foreign address is Cloudflare's.
			if edge.ProxyOf(parseAddrs(c.DNSSeen), parseAddrs(c.DNSExpected)) == edge.ProxyCloudflare {
				it.Proxy, it.Level = edge.ProxyCloudflare, metrics.DiskWarning
			}
			if it.Proxy == edge.ProxyCloudflare {
				it.Detail = CloudflareNoCertSentence(c.Host)
			} else if it.AlsoHere {
				it.Detail = fmt.Sprintf("%s points here and at %s: remove the record to %s.", c.Host, it.AddressSeen, it.AddressSeen)
			} else if it.AddressSeen != "" {
				it.Detail = fmt.Sprintf("%s points at %s, which isn't this host.", c.Host, it.AddressSeen)
			} else {
				it.Detail = fmt.Sprintf("%s points at another host.", c.Host)
			}
		} else {
			if c.CertNotAfter != nil {
				it.ExpiresAt = new(c.CertNotAfter.UTC())
			}
			it.Detail = expiringSentence(now, c.Host, it.ExpiresAt)
		}
		items = append(items, it)
	}
	return items
}

// nameIssuer puts the issuer's name in the domain_cert_refused items and words their Detail with it.
func (s *Service) nameIssuer(ctx context.Context, items []AttentionItem) {
	var issuer string
	named := false
	for i := range items {
		it := &items[i]
		if it.Kind != AttentionDomainCertRefused {
			continue
		}
		if !named {
			issuer, _ = s.IssuerName(ctx)
			named = true
		}
		it.Issuer = issuer
		it.Detail = it.Domain + " has no certificate: " + refusedLine(issuer, it.ACME)
	}
}

// CloudflareNoCertSentence is a domain_dns_elsewhere item's sentence for a domain behind
// Cloudflare's proxy with no certificate of its own yet (task 3xmk): the one wording the item's
// Detail and the notification share, a one-line summary (the Domains page's banner says why it
// matters). ProblemParts says the same with the host in mono.
func CloudflareNoCertSentence(host string) string {
	return host + " is behind Cloudflare's proxy and has no certificate of its own yet."
}

// hasHost says whether a has host as a domain, or as the pair of a domain
// with wwwRedirect.
func hasHost(a app.App, host string) bool {
	for _, svc := range a.Services {
		for _, d := range svc.Domains {
			if d.Host == host || (d.WWWRedirect && d.RedirectPair() == host) {
				return true
			}
		}
	}
	return false
}

// firstElsewhere is the first address in seen that isn't in expected, or "".
func firstElsewhere(seen, expected []string) string {
	for _, a := range seen {
		if !slices.Contains(expected, a) {
			return a
		}
	}
	return ""
}

// expiringSentence says when a certificate ends: "The certificate for
// bi.example.com expires in 6 days and hasn't been renewed.", "... expires
// today ...", "... has expired ...".
func expiringSentence(now time.Time, host string, notAfter *time.Time) string {
	if notAfter == nil {
		return fmt.Sprintf("The certificate for %s is about to expire and hasn't been renewed.", host)
	}
	left := notAfter.Sub(now)
	days := int(left / (24 * time.Hour))
	switch {
	case left <= 0:
		return fmt.Sprintf("The certificate for %s has expired and hasn't been renewed.", host)
	case days == 0:
		return fmt.Sprintf("The certificate for %s expires today and hasn't been renewed.", host)
	case days == 1:
		return fmt.Sprintf("The certificate for %s expires in 1 day and hasn't been renewed.", host)
	}
	return fmt.Sprintf("The certificate for %s expires in %d days and hasn't been renewed.", host, days)
}

// failedExitCode is the exit code a failed run exited with, or nil: a run
// stopped at its limit or that couldn't start has none worth telling, and the
// code of a run stopped outside Caravana is the signal's, not the command's.
func failedExitCode(r store.ScheduleRunRecord) *int {
	if r.Status != store.RunFailed || r.ExitCode == nil {
		return nil
	}
	// "exit 3", or "exit 3 in copy 1a2b3c4d" for a run in several copies.
	code := fmt.Sprintf("exit %d", *r.ExitCode)
	if r.Error != code && !strings.HasPrefix(r.Error, code+" in copy ") {
		return nil
	}
	return r.ExitCode
}

// runFailedSentence says why a failed run failed, as the schedule's detail on
// the Schedules page does: "Exited with code 3.", "Stopped at the 5 min
// limit.", "Couldn't start." (the reason is on the run's page). Another failure is the
// run's own words as a sentence ("Ran out of memory.").
func runFailedSentence(r store.ScheduleRunRecord, limit time.Duration) string {
	switch {
	case failedExitCode(r) != nil:
		return fmt.Sprintf("Exited with code %d.", *r.ExitCode)
	case r.Status == store.RunStoppedAtLimit:
		return "Stopped at the " + limitWords(limit) + " limit."
	case r.Status == store.RunCouldNotStart:
		// Generic on purpose: the reason is on the run's page, not in a
		// needs-you item or a notification.
		return "Couldn't start."
	case r.Error == "":
		return "Failed."
	}
	return strings.ToUpper(r.Error[:1]) + strings.TrimSuffix(r.Error[1:], ".") + "."
}

// limitWords is a run's limit as the Schedules page writes it: "5 min", "2 h".
func limitWords(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%d h", d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%d min", d/time.Minute)
	}
	return d.String()
}

// keepsBackups reports whether the app's service still has a backup policy:
// a failed run of a policy since removed has nothing left to fix.
func keepsBackups(rec store.AppRecord, service string) bool {
	for _, svc := range rec.App.Services {
		if svc.Name == service {
			return svc.Backup != nil
		}
	}
	return false
}

func finishedOr(finished *time.Time, started time.Time) time.Time {
	if finished != nil {
		return *finished
	}
	return started
}
