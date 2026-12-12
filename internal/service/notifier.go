package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/notify"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Notification wording (feature 018, T007). Each function turns one fact into
// a notify.Event: a title, one sentence, the raw detail and a link. The
// sentences are the console's own, ported from internal/ui/attention.go
// because service may not import ui, so a message reads like the needs-you
// list it comes from. The functions are pure: base is the console's public
// address (CARAVANA_PUBLIC_URL), and without it the events carry no link.

// maxEventDetail caps the raw detail an event carries. Nomad's and the
// registry's own messages are short, but a backup tool's output may not be, and
// the whole of it stays on the page the link leads to.
const maxEventDetail = 2000

// toDestination is " to main" for a backup that says where it went, "" for one that doesn't.
func toDestination(destination string) string {
	if destination == "" {
		return ""
	}
	return " to " + destination
}

// consoleLink returns base and path joined, or "" when the console's address is
// not known (research R6).
func consoleLink(base, path string) string {
	if base == "" {
		return ""
	}
	return base + path
}

// problemEvent says in words that item it has appeared on the needs-you list.
// at is when the fact happened when the item knows that, else when it was
// noticed.
func problemEvent(it AttentionItem, base string, at time.Time) notify.Event {
	if !it.When.IsZero() {
		at = it.When
	}
	where := it.AppID
	if it.Service != "" {
		where += "/" + it.Service
	}
	ev := notify.Event{
		Type: notify.EventProblemOpened, Kind: string(it.Kind), AppID: it.AppID, Service: it.Service,
		Project: it.Project, Environment: it.Environment, AppName: it.AppName,
		Detail: limitDetail(it.Detail), URL: consoleLink(base, problemPath(it.Kind, it.AppID, problemSubject(it))), At: at,
		Schedule: it.Schedule, ExitCode: it.ExitCode,
		Domain: it.Domain, AddressSeen: it.AddressSeen, ExpiresAt: it.ExpiresAt, ACMEProblem: it.ACME.Type, RetryAfter: retryAfterOf(it), Server: it.Server, Destination: it.Destination,
	}
	if it.Kind == AttentionDiskNearlyFull {
		ev.Mount, ev.Holds, ev.UsedPercent, ev.FreeBytes, ev.Level =
			it.Mount, it.Holds, it.UsedPercent, new(it.FreeBytes), string(it.Level)
	}
	if isLoadKind(it.Kind) {
		ev.UsedPercent, ev.Threshold, ev.Level = it.UsedPercent, it.Threshold, string(it.Level)
	}
	n := len(it.Copies)

	switch it.Kind {
	case AttentionDeployFailed:
		verb := "failed"
		if it.DeploymentStatus == store.StatusReverted {
			verb = "was reverted"
		}
		label := versionPrefix(it.Version)
		ev.Title = fmt.Sprintf("%s: deploy%s %s", it.AppID, label, verb)
		ev.Text = fmt.Sprintf("%s's deploy%s %s.", it.AppID, label, verb)
	case AttentionOutOfMemory:
		ev.Title = where + ": ran out of memory"
		ev.Text = fmt.Sprintf("%s of %s ran out of memory.", copyCount(n), where)
	case AttentionRestarting:
		ev.Title = where + ": keeps restarting"
		ev.Text = fmt.Sprintf("%s of %s %s restarting.", copyCount(n), where, verbFor(n, "keeps", "keep"))
	case AttentionUnhealthy:
		ev.Title = where + ": failing its health check"
		ev.Text = fmt.Sprintf("%s of %s %s failing its health check.", copyCount(n), where, verbFor(n, "is", "are"))
	case AttentionBackupFailed:
		ev.Title = fmt.Sprintf("%s: the backup of %s failed", it.AppID, it.Service)
		ev.Text = fmt.Sprintf("The latest backup of %s%s failed.", where, toDestination(it.Destination))
	case AttentionBackupCopyFailed:
		ev.Title = fmt.Sprintf("%s: the copy of %s's backup to %s failed", it.AppID, it.Service, it.Destination)
		ev.Text = fmt.Sprintf("The copy of %s's backup to %s failed.", where, it.Destination)
	case AttentionRestoreFailed:
		ev.Title = fmt.Sprintf("%s: the restore of %s failed", it.AppID, it.Service)
		ev.Text = fmt.Sprintf("The latest restore of %s failed.", where)
	case AttentionNoBackupDestination:
		ev.Title = "Backups have nowhere to go"
		ev.Text = "Backups are set up, but no backup destination is."
	case AttentionScheduleFailed:
		code := ""
		if it.ExitCode != nil {
			code = fmt.Sprintf(" (exit %d)", *it.ExitCode)
		}
		ev.Title = fmt.Sprintf("%s: %s failed%s", it.AppID, it.Schedule, code)
		ev.Text = fmt.Sprintf("The latest run of the schedule %s, on %s, failed.", it.Schedule, where)
	case AttentionScheduleSkipping:
		ev.Title = fmt.Sprintf("%s: %s has been skipped %d times", it.AppID, it.Schedule, skippingAt)
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionDomainDNSElsewhere:
		ev.Title = fmt.Sprintf("%s: %s points elsewhere", it.AppID, it.Domain)
		if it.Proxy == edge.ProxyCloudflare {
			ev.Title = fmt.Sprintf("%s: %s has no certificate behind Cloudflare's proxy", it.AppID, it.Domain)
		}
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionDomainCertRefused:
		ev.Title = fmt.Sprintf("%s: %s has no certificate", it.AppID, it.Domain)
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionDomainCertExpiring:
		ev.Title = fmt.Sprintf("%s: the certificate for %s is expiring", it.AppID, it.Domain)
		ev.Text, ev.Detail = it.Detail, ""
	case AttentionDiskNearlyFull:
		ev.Title = fmt.Sprintf("Disk nearly full: %s is %d%% full", it.Mount, int(it.UsedPercent))
		if it.Server != "" {
			ev.Title = fmt.Sprintf("Disk nearly full on %s: %s is %d%% full", it.Server, it.Mount, int(it.UsedPercent))
		}
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionServerCPUHigh, AttentionServerMemoryHigh:
		// The title leaves out how long it has been: the "resolved" message repeats it.
		word := "High " + loadResourceWord(it.Kind)
		ev.Title = fmt.Sprintf("%s: %d%%", word, int(it.UsedPercent))
		if it.Server != "" {
			ev.Title = fmt.Sprintf("%s on %s: %d%%", word, it.Server, int(it.UsedPercent))
		}
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionOSRebootRequired, AttentionOSSecurityUpdates:
		ev.Title = osTitle(it)
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionCaravanaUpdateFailed:
		ev.Title = updateFailedTitle
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionServerDown:
		ev.Title = "Server down: " + it.Server
		ev.Text, ev.Detail = it.Detail, ""
	case AttentionServerCertExpiring:
		ev.Title = "Server certificate ending: " + it.Server
		ev.Text, ev.Detail = it.Detail, ""
	case AttentionServerMoveIncomplete:
		ev.Title = "Move-off incomplete: " + it.Server
		ev.Text, ev.Detail = it.Detail, ""
	case AttentionSSHPasswordLogin:
		ev.Title = "SSH accepts passwords: " + it.Server
		ev.Text, ev.Detail = it.Detail, ""
	case AttentionServerPortOpen:
		ev.Title = "Port open to the internet: " + it.Server
		if len(it.Ports)+it.PortsMore > 1 {
			ev.Title = "Ports open to the internet: " + it.Server
		}
		ev.Text, ev.Detail = it.Detail, ""
	case AttentionCopiesUnplaced:
		ev.Title = where + ": copies can't be placed"
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionScaleAtMax:
		ev.Title = where + ": at its maximum and still over its target"
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionImageVulnerable:
		ev.Title = fmt.Sprintf("%s: %s has %s (%s)", where, it.Package, it.Advisory, it.Severity)
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
		ev.Package, ev.PackageVersion, ev.FixedIn = it.Package, it.PackageVersion, it.FixedIn
		ev.Advisory, ev.Severity, ev.Image = it.Advisory, it.Severity, it.Image
	case AttentionCaravanaImageVulnerable:
		ev.Title = fmt.Sprintf("Caravana's own image %s has %s (%s)", nomadjob.ShortImage(it.Image), it.Advisory, it.Severity)
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
		ev.Package, ev.PackageVersion, ev.FixedIn = it.Package, it.PackageVersion, it.FixedIn
		ev.Advisory, ev.Severity, ev.Image, ev.ImageName = it.Advisory, it.Severity, it.Image, it.ImageName
	case AttentionSelfBackupNoKey, AttentionSelfBackupFailed, AttentionSelfBackupOld:
		ev.Title = selfBackupTitle(it.Kind)
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
	case AttentionCertificateExpiring:
		ev.Title = certificateTitle(it)
		ev.Text, ev.Detail = it.Detail, "" // the sentence is the whole fact
		ev.Certificate, ev.Names = it.Certificate, it.Names
	default: // a kind added to the list and not yet worded here: still say something
		ev.Title = fmt.Sprintf("%s: needs you (%s)", where, it.Kind)
		ev.Text = ev.Title + "."
	}
	return ev
}

// worsenedEvent says that item it, already sent as opened, got worse: a disk
// from warning to failed. It is problemEvent's event with the type
// problem.worsened and the "now" sentence.
func worsenedEvent(it AttentionItem, base string, at time.Time) notify.Event {
	ev := problemEvent(it, base, at)
	ev.Type = notify.EventProblemWorsened
	if it.Kind == AttentionDiskNearlyFull {
		ev.Title = fmt.Sprintf("Disk nearly full: %s is now %d%% full", it.Mount, int(it.UsedPercent))
		if it.Server != "" {
			ev.Title = fmt.Sprintf("Disk nearly full on %s: %s is now %d%% full", it.Server, it.Mount, int(it.UsedPercent))
		}
		ev.Text = notify.DiskNowSentenceOn(it.Server, it.Mount, it.UsedPercent, it.FreeBytes)
	}
	ev.At = at // when it got worse, not when it opened
	return ev
}

// levelOf is the level an item is sent at, for the kinds that have one.
func levelOf(it AttentionItem) string {
	if it.Kind == AttentionDiskNearlyFull {
		return string(it.Level)
	}
	return ""
}

// resolvedEvent says that a problem already sent has been gone from the
// needs-you list long enough. It reuses the title that was sent, which the
// sent problem keeps for this, and finds the page again from the problem's key.
func resolvedEvent(p store.SentProblem, base string, at time.Time) notify.Event {
	subject := ""
	if parts := strings.SplitN(p.Key, "|", 4); len(parts) == 4 {
		subject = parts[3]
	}
	return notify.Event{
		Type: notify.EventProblemResolved, Kind: p.Kind, AppID: p.AppID, Service: p.Service,
		Title: "Resolved: " + p.Summary,
		Text:  "It is no longer on the needs-you list.",
		URL:   consoleLink(base, problemPath(AttentionKind(p.Kind), p.AppID, subject)),
		At:    at,
	}
}

// inPlace says where the event's app is, from the stored place (a zero place
// says nothing, as for an event of no app).
func inPlace(ev notify.Event, place app.Place) notify.Event {
	ev.Project, ev.Environment, ev.AppName = place.Project, place.Environment, place.Name
	return ev
}

// deployEvent says how a deployment ended: deploy.succeeded for healthy,
// deploy.failed for failed, reverted and superseded. ok is false for a record
// that has not ended, which has nothing to tell yet.
func deployEvent(rec store.DeploymentRecord, base string) (ev notify.Event, ok bool) {
	label := versionPrefix(rec.JobVersion)
	var typ, short, long string // short ends the title, long ends the sentence
	switch rec.Status {
	case store.StatusHealthy:
		typ, short, long = notify.EventDeploySucceeded, "", "is healthy"
	case store.StatusFailed:
		typ, short, long = notify.EventDeployFailed, "failed", "failed"
	case store.StatusReverted:
		typ, short, long = notify.EventDeployFailed, "was reverted", "was reverted"
	case store.StatusSuperseded:
		typ, short, long = notify.EventDeployFailed, "was replaced", "was replaced by a newer deploy before it ended"
	default:
		return notify.Event{}, false
	}
	title := fmt.Sprintf("%s: deploy%s %s", rec.AppID, label, short)
	if rec.Status == store.StatusHealthy {
		title = fmt.Sprintf("%s: deployed%s", rec.AppID, label)
	}
	// A promotion says where its images came from: the source app's environment.
	promoted := ""
	if rec.SourceApp != "" {
		promoted = ", promoted from " + rec.SourceEnvironment
	}
	return inPlace(notify.Event{
		Type: typ, AppID: rec.AppID, Title: title,
		Text:       fmt.Sprintf("%s's deploy%s %s%s%s.", rec.AppID, label, long, promoted, startedBy(rec.Deployment.Trigger)),
		Detail:     limitDetail(rec.Error),
		Deployment: rec.Deployment.ID, Version: rec.JobVersion, Outcome: string(rec.Status),
		Trigger: string(rec.Deployment.Trigger), PromotedFrom: promotedFrom(rec), Origin: notifyOrigin(rec.Deployment.Origin),
		URL: consoleLink(base, deploymentPath(rec.AppID, rec.Deployment.ID)),
		At:  rec.UpdatedAt,
	}, rec.Place), true
}

// promotedFrom is the environment a promotion came from, or "" for a deployment
// that is not one.
func promotedFrom(rec store.DeploymentRecord) string {
	if rec.SourceApp == "" {
		return ""
	}
	return rec.SourceEnvironment
}

// startedBy says in words what started a deployment, to follow a sentence:
// ", started from the console". An unknown trigger says nothing.
func startedBy(t app.Trigger) string {
	switch t {
	case app.TriggerConsole:
		return ", started from the console"
	case app.TriggerManual:
		return ", started by the API"
	case app.TriggerWebhook:
		return ", started by its webhook"
	case app.TriggerRestore:
		return ", started after a restore"
	case app.TriggerUpdate:
		return ", started by Caravana"
	case app.TriggerAutoUpdate:
		return ", started by image updates"
	}
	return ""
}

// problemPath is the console page about a needs-you item (research R6).
// subject is the fourth part of the item's key (problemSubject): the
// deployment of a failed deploy, the schedule of the schedule kinds.
func problemPath(kind AttentionKind, appID, subject string) string {
	switch kind {
	case AttentionNoBackupDestination:
		return "/settings/backup-storage"
	case AttentionDeployFailed:
		return deploymentPath(appID, subject)
	case AttentionBackupFailed, AttentionBackupCopyFailed, AttentionRestoreFailed:
		return "/apps/" + url.PathEscape(appID) + "/backups"
	case AttentionScheduleFailed, AttentionScheduleSkipping:
		return "/schedules#schedule-" + subject
	case AttentionDiskNearlyFull:
		return "/monitoring#host"
	case AttentionServerCPUHigh, AttentionServerMemoryHigh:
		if subject != "" { // a server other than the one Caravana runs on
			return "/ops/servers/" + url.PathEscape(subject)
		}
		return "/monitoring#host"
	case AttentionOSRebootRequired, AttentionOSSecurityUpdates, AttentionCaravanaUpdateFailed, AttentionCaravanaImageVulnerable:
		return "/ops/updates"
	case AttentionServerDown, AttentionServerCertExpiring, AttentionServerMoveIncomplete:
		return "/ops/servers/" + url.PathEscape(subject)
	case AttentionSSHPasswordLogin:
		return "/ops/servers/" + url.PathEscape(subject) + "/ssh-and-ports#ssh"
	case AttentionServerPortOpen:
		return "/ops/servers/" + url.PathEscape(subject) + "/ssh-and-ports#ports"
	case AttentionImageVulnerable:
		return "/apps/" + url.PathEscape(appID) + "/security" // the app's Security tab
	case AttentionCertificateExpiring:
		return "/settings/certificates"
	case AttentionSelfBackupNoKey, AttentionSelfBackupFailed, AttentionSelfBackupOld:
		return "/ops/self-backup"
	case AttentionDomainDNSElsewhere, AttentionDomainCertExpiring, AttentionDomainCertRefused:
		return "/domains?open=" + url.QueryEscape(subject) + "#domain-" + subject
	}
	return "/apps/" + url.PathEscape(appID)
}

// deploymentPath is a deployment's entry on the app's Deployments tab. Without
// a deployment ID it is the tab.
func deploymentPath(appID, deployment string) string {
	path := "/apps/" + url.PathEscape(appID) + "/deployments"
	if deployment != "" {
		path += "#deployment-" + deployment
	}
	return path
}

// versionPrefix is " v8" for a Nomad job version, to follow "deploy", or "" for
// a deployment that never got one (it failed before Nomad accepted the job).
func versionPrefix(v *uint64) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf(" v%d", *v)
}

// copyCount is "1 copy" or "3 copies" (the console's helper of the same name).
func copyCount(n int) string {
	if n == 1 {
		return "1 copy"
	}
	return fmt.Sprintf("%d copies", n)
}

// verbFor picks the verb for n copies: "keeps" for one, "keep" for more.
func verbFor(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// limitDetail cuts a raw reason at maxEventDetail characters.
func limitDetail(detail string) string {
	if r := []rune(detail); len(r) > maxEventDetail {
		return string(r[:maxEventDetail]) + "…"
	}
	return detail
}

// The notifier (feature 018, research R1). The needs-you list is derived on
// every read and keeps nothing, so "it appeared" and "it went away" are found
// by comparing it with sent_problems, the table of what was already sent. That
// table survives a restart, which is what keeps a problem from being sent twice.

// summaryAbove is how many problems one check may send one by one. More than
// that and a node restart would bury the owner, so the check sends one summary
// per channel instead (FR-011).
const summaryAbove = 10

// summaryListed is how many problems a summary names; the rest are counted.
const summaryListed = 20

// notifyDeploy queues the outcome of a deployment that has just ended for the
// channels that want it (research R2): "deploy succeeded" for healthy, "deploy
// failed" for failed, reverted and superseded, whatever started it (console,
// API, webhook). The callers are finish and fail, once the record is written, so
// each deployment is told once.
//
// It only queues rows, which is quick, and never fails the deploy: an error is
// logged and the message is lost, because a deploy that worked must not be
// reported as failed over a notification. The sender does the sending.
func (s *Service) notifyDeploy(rec store.DeploymentRecord) {
	ev, ok := deployEvent(rec, s.PublicURL())
	if !ok {
		return
	}
	wanted := EventDeployFailed
	if ev.Type == notify.EventDeploySucceeded {
		wanted = EventDeploySucceeded
	}

	// Detached from any request or shutdown, like the record write before it.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	channels, err := s.store.ListNotificationChannels(ctx)
	if err != nil {
		s.log.Error("queue a deploy notification: list channels", "deployment", rec.Deployment.ID, "error", err)
		return
	}
	now := s.clock.Now().UTC()
	queued := false
	for _, ch := range channelsWanting(channels, wanted) {
		d, err := newDelivery(ch.ID, ev, now)
		if err == nil {
			err = s.store.EnqueueDelivery(ctx, d)
		}
		if err != nil {
			s.log.Error("queue a deploy notification", "deployment", rec.Deployment.ID, "channel", ch.ID, "error", err)
			continue
		}
		queued = true
	}
	if queued {
		s.queue.poke()
	}
}

// problemKey is the identity of a needs-you item: its kind, app, service and
// subject (problemSubject). Copy IDs are left out on purpose: a crash loop
// swaps its copies and is still one problem. So is a schedule's name: a
// schedule renamed while it fails is still the one problem.
//
// A disk of a server other than the one Caravana runs on (feature 031) has the server's name in the
// service's place: disk_nearly_full||<server>|<mount>. The server Caravana runs on keeps
// disk_nearly_full|||<mount>, so a problem sent before there were servers isn't resolved and
// opened again by the upgrade.
//
// The two load kinds (server_cpu_high, server_memory_high) put the server in the subject: the local
// server's key is kind||| and another's kind|||<server>, so a server's key doesn't change when a second
// server joins (problemSubject).
func problemKey(it AttentionItem) string {
	service := it.Service
	if it.Kind == AttentionDiskNearlyFull && it.Remote {
		service = it.Server
	}
	return strings.Join([]string{string(it.Kind), it.AppID, service, problemSubject(it)}, "|")
}

// problemSubject is the last part of an item's key, what the item is about
// within its service: the deployment of a failed deploy, the schedule's ID of
// the schedule kinds, the host of the domain kinds, the mount of a disk (its
// server is in the key's service place, problemKey), the server of the server
// kinds, else nothing.
func problemSubject(it AttentionItem) string {
	if it.Kind == AttentionBackupCopyFailed {
		return it.Destination // one problem per destination a service copies to
	}
	if it.Kind == AttentionDiskNearlyFull {
		return it.Mount
	}
	if isLoadKind(it.Kind) {
		if it.Remote {
			return it.Server
		}
		return "" // the server Caravana runs on, whatever its name
	}
	if it.Kind == AttentionImageVulnerable {
		return it.Package // one problem per package, whichever advisory is the worst now
	}
	if it.Kind == AttentionCaravanaImageVulnerable {
		return it.Image // one problem per image, whatever its worst package is now
	}
	if it.Kind == AttentionCertificateExpiring {
		return it.Certificate // one problem per uploaded certificate
	}
	// The OS kinds name their server once there are several, and keep their key (feature 031).
	if it.Server != "" && it.Kind != AttentionOSRebootRequired && it.Kind != AttentionOSSecurityUpdates {
		return it.Server
	}
	if it.UpdateRunID != "" {
		return it.UpdateRunID
	}
	if it.ScheduleID != "" {
		return it.ScheduleID
	}
	if it.Domain != "" {
		return it.Domain
	}
	if it.Mount != "" {
		return it.Mount
	}
	return it.Deployment
}

// judged says which kinds of item the check could judge. The copy kinds come
// from Nomad's allocations and can't be judged while Nomad can't be read; the
// disk kind comes from the stored host samples and can't be judged while the
// newest is older than 5 minutes. A kind that isn't judged is neither opened
// nor resolved, so an outage sends no burst of "resolved".
//
// The two OS kinds (feature 027) come from the files the sampler reads and are
// judged only while its newest reading is under 5 minutes old, as the disk kind
// is.
//
// server_down (feature 031) comes from Nomad's node list and is judged only while Nomad's nodes could be
// read, and so is server_move_incomplete (feature 042). copies_unplaced (feature 042) comes from Nomad's job
// summaries and is judged with the copy kinds.
//
// A disk or load problem is also not judged while its own server isn't (feature 031): DisksUnjudged names the
// servers whose newest host sample is too old, "" being the one Caravana runs on. The two load kinds
// (server_cpu_high, server_memory_high) come from the same host samples as the disks.
type judged struct {
	Copies, Disks, OS, Servers bool
	// SecurityUnjudged names the servers whose security block the console doesn't hold (feature 069): their
	// two security kinds are neither opened nor resolved.
	SecurityUnjudged []string
	// Scans is true while the image scanner is installed (feature 044): image_vulnerable is judged
	// only then, so removing the add-on sends no burst of "resolved".
	Scans         bool
	DisksUnjudged []string
}

// problemHostSlot is the server part of the key of a problem derived from the host samples: "" for the
// server Caravana runs on, else the server's name. A disk's is the key's third part, a load kind's the
// fourth. ok is false for a kind that has none, or a key that doesn't read.
func problemHostSlot[K ~string](kind K, key string) (slot string, ok bool) {
	parts := strings.SplitN(key, "|", 4)
	if len(parts) != 4 {
		return "", false
	}
	switch AttentionKind(kind) {
	case AttentionDiskNearlyFull:
		return parts[2], true
	case AttentionServerCPUHigh, AttentionServerMemoryHigh, AttentionSSHPasswordLogin, AttentionServerPortOpen:
		return parts[3], true
	}
	return "", false
}

// hostSlotUnjudged says the server of a disk, load or security problem wasn't judged by this check: its host
// sample was too old, or the console holds no security block for it.
func hostSlotUnjudged[K ~string](kind K, key string, j judged) bool {
	slot, ok := problemHostSlot(kind, key)
	if !ok {
		return false
	}
	if k := AttentionKind(kind); k == AttentionSSHPasswordLogin || k == AttentionServerPortOpen {
		return slices.Contains(j.SecurityUnjudged, slot)
	}
	return slices.Contains(j.DisksUnjudged, slot)
}

// allJudged is a check that could read everything.
var allJudged = judged{Copies: true, Disks: true, OS: true, Servers: true, Scans: true}

// notJudged says whether a kind of item is one the check couldn't judge. It
// takes the kind as the list writes it or as the table stores it (a plain
// string).
func notJudged[K ~string](kind K, j judged) bool {
	switch AttentionKind(kind) {
	case AttentionOutOfMemory, AttentionRestarting, AttentionUnhealthy, AttentionCopiesUnplaced:
		return !j.Copies
	case AttentionDiskNearlyFull, AttentionServerCPUHigh, AttentionServerMemoryHigh:
		return !j.Disks
	case AttentionOSRebootRequired, AttentionOSSecurityUpdates:
		return !j.OS
	case AttentionServerDown, AttentionServerMoveIncomplete:
		return !j.Servers
	case AttentionImageVulnerable, AttentionCaravanaImageVulnerable:
		return !j.Scans
	}
	return false
}

// problemChanges is what one comparison of the list with the table finds.
type problemChanges struct {
	Opened   []AttentionItem     // on the list, never sent: send "opened"
	Resolved []store.SentProblem // sent, and gone for resolveAfter: send "resolved"
	Worsened []AttentionItem     // sent before at a lower level, and now worse: send "worsened"
	Seen     []string            // keys sent before and on the list now: move their last-seen time
	Dropped  []string            // keys of apps that no longer exist: forget, say nothing
}

// diffProblems compares the needs-you list now with the problems already sent.
// It is pure, so the table test calls it with whatever it needs.
//
//   - An item on the list and not in prev is opened; one in both is seen.
//   - A seen item whose level rose to failed from the warning that was last sent
//     is also worsened, once: the sent level moves to failed, so a fall and a
//     rise again, or a repeat, send nothing more.
//   - A sent problem off the list for resolveAfter or more since it was last seen
//     is resolved. A younger one is kept as it is, so an item that flaps doesn't
//     send "resolved" and then "opened" again.
//   - What j says wasn't judged is neither opened nor resolved: the copy kinds
//     when Nomad couldn't be read, the disk kind when the host wasn't sampled
//     in the last 5 minutes. An outage doesn't send a burst of "resolved".
//   - apps holds the IDs of the apps that exist. A problem of an app that is gone
//     is dropped without a message, and an item of one is not opened: it can only
//     be an app deleted while this check was running.
func diffProblems(prev []store.SentProblem, now []AttentionItem, j judged, apps map[string]bool,
	at time.Time, resolveAfter time.Duration) problemChanges {

	sent := make(map[string]store.SentProblem, len(prev))
	for _, p := range prev {
		sent[p.Key] = p
	}

	var out problemChanges
	present := map[string]bool{} // the keys on the list that this check judges
	for _, it := range now {
		key := problemKey(it)
		switch {
		case present[key]: // the same item twice: one problem
			continue
		case it.AppID != "" && !apps[it.AppID]:
			continue
		case notJudged(it.Kind, j):
			continue
		case hostSlotUnjudged(it.Kind, key, j):
			continue
		}
		present[key] = true
		if p, ok := sent[key]; ok {
			out.Seen = append(out.Seen, key)
			if p.Level == string(metrics.DiskWarning) && levelOf(it) == string(metrics.DiskFailed) {
				out.Worsened = append(out.Worsened, it)
			}
		} else {
			out.Opened = append(out.Opened, it)
		}
	}

	for _, p := range prev {
		switch {
		case present[p.Key]:
		case p.AppID != "" && !apps[p.AppID]:
			out.Dropped = append(out.Dropped, p.Key)
		case notJudged(p.Kind, j), hostSlotUnjudged(p.Kind, p.Key, j):
			// Not judged: it may well still be there.
		case at.Sub(p.LastSeenAt) >= resolveAfter:
			out.Resolved = append(out.Resolved, p)
		}
	}
	return out
}

// runNotifier checks the needs-you list every gap until ctx ends (research R1).
//
// It is woken by a timer alone. The console's own refresh comes from the change
// hub, which Nomad's events feed, but a check on every event would make the
// needs-you list (several Nomad reads) as busy as the cluster is. A check every
// 30 seconds is well inside "within a minute or two" (FR-003), and the first one
// waits a gap, so a Caravana that starts before Nomad does doesn't look at a
// cluster that isn't up yet.
func (s *Service) runNotifier(ctx context.Context, gap time.Duration) {
	t := time.NewTicker(gap)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.checkProblems(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("check the needs-you list for notifications; trying again", "error", err)
			}
		}
	}
}

// checkProblems is one pass of the notifier: read the needs-you list, work out
// what is new and what is over, and in one transaction record that and queue a
// message for each channel that wants problems. Nothing is sent here: the
// sender does that, so a slow receiver can't hold a check up.
//
// When anything fails nothing is recorded, and the next check finds the same
// changes again.
func (s *Service) checkProblems(ctx context.Context) error {
	att, err := s.Attention(ctx)
	if err != nil {
		return err
	}
	prev, err := s.store.ListSentProblems(ctx)
	if err != nil {
		return err
	}
	apps, err := s.store.ListApps(ctx)
	if err != nil {
		return err
	}
	channels, err := s.store.ListNotificationChannels(ctx)
	if err != nil {
		return err
	}

	exists := make(map[string]bool, len(apps))
	places := make(map[string]app.Place, len(apps)) // for the events that only have an app ID
	for _, rec := range apps {
		exists[rec.App.ID] = true
		places[rec.App.ID] = rec.Place
	}
	display := s.projectDisplay(ctx)
	now := s.clock.Now().UTC()
	changes := diffProblems(prev, att.Items, judged{Copies: !att.CopiesUnknown, Disks: !att.DisksUnknown, OS: !att.OSUnknown, Servers: !att.ServersUnknown, Scans: !att.ScansOff, DisksUnjudged: att.DisksUnjudged, SecurityUnjudged: att.SecurityUnjudged}, exists, now, s.resolveAfter)

	check := store.ProblemCheck{Seen: changes.Seen, SeenAt: now, Removed: slices.Clone(changes.Dropped), Dropped: changes.Dropped}
	var opened, resolved []notify.Event
	for _, it := range changes.Opened {
		ev := problemEvent(it, s.PublicURL(), now)
		opened = append(opened, ev)
		check.Opened = append(check.Opened, store.SentProblem{
			Key: problemKey(it), Kind: string(it.Kind), AppID: it.AppID, Service: it.Service,
			OpenedAt: now, LastSeenAt: now, Summary: ev.Title, Level: levelOf(it),
			Sentence: encodeParts(ProblemParts(it, display)),
		})
	}
	var worsened []notify.Event
	for _, it := range changes.Worsened {
		worsened = append(worsened, worsenedEvent(it, s.PublicURL(), now))
		if check.Levels == nil {
			check.Levels = map[string]string{}
			check.Sentences = map[string]string{}
		}
		check.Levels[problemKey(it)] = levelOf(it)
		check.Sentences[problemKey(it)] = encodeParts(ProblemParts(it, display))
	}
	for _, p := range changes.Resolved {
		resolved = append(resolved, inPlace(resolvedEvent(p, s.PublicURL(), now), places[p.AppID]))
		check.Removed = append(check.Removed, p.Key)
	}
	// The feed tells image findings per app, not per package (findingsfeed.go).
	check.Quiet = []string{string(AttentionImageVulnerable)}
	check.Events = findingEvents(prev, changes, places, display, now)

	events := append(summarize(opened, "new problems", notify.EventProblemOpened, s.PublicURL(), now), worsened...)
	events = append(events, summarize(resolved, "problems resolved", notify.EventProblemResolved, s.PublicURL(), now)...)
	for _, ch := range channelsWanting(channels, EventProblems) {
		for _, ev := range events {
			d, err := newDelivery(ch.ID, ev, now)
			if err != nil {
				return err
			}
			check.Deliveries = append(check.Deliveries, d)
		}
	}
	if err := s.store.ApplyProblemCheck(ctx, check); err != nil {
		return err
	}
	if len(check.Deliveries) > 0 {
		s.queue.poke() // send them now, not at the sender's next look
	}
	return nil
}

// summarize returns events as they are, or, when there are more than
// summaryAbove of them, one summary event listing them (FR-011). word is what
// the summary's title counts: "3 new problems".
func summarize(events []notify.Event, word, typ, base string, at time.Time) []notify.Event {
	if len(events) <= summaryAbove {
		return events
	}
	var lines []string
	for i, ev := range events {
		if i == summaryListed {
			lines = append(lines, fmt.Sprintf("…and %d more.", len(events)-summaryListed))
			break
		}
		lines = append(lines, "- "+ev.Title)
	}
	return []notify.Event{{
		Type:  typ,
		Title: fmt.Sprintf("%d %s", len(events), word),
		Text:  strings.Join(lines, "\n"),
		URL:   consoleLink(base, "/"),
		At:    at,
	}}
}

// channelsWanting returns the channels that are not paused and want event
// (EventProblems, EventDeployFailed or EventDeploySucceeded).
func channelsWanting(channels []store.NotificationChannel, event string) []store.NotificationChannel {
	var out []store.NotificationChannel
	for _, ch := range channels {
		if !ch.Paused && slices.Contains(ch.Events, event) {
			out = append(out, ch)
		}
	}
	return out
}

// newDelivery makes a pending delivery of ev to a channel, due at once. The
// payload is the event as JSON, with no secret in it; the sender renders it
// again for the channel's kind.
func newDelivery(channelID string, ev notify.Event, at time.Time) (store.Delivery, error) {
	id, err := newID("ndl_")
	if err != nil {
		return store.Delivery{}, err
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return store.Delivery{}, fmt.Errorf("encode a notification: %w", err)
	}
	return store.Delivery{
		ID: id, ChannelID: channelID, EventType: ev.Type, Title: ev.Title, Payload: string(payload),
		Status: store.DeliveryPending, NextAt: at, CreatedAt: at,
	}, nil
}

// projectDisplay returns a function that says a project's name for people (its display name),
// read once for a check. A project that can't be read is named by its ID.
func (s *Service) projectDisplay(ctx context.Context) func(string) string {
	names := map[string]string{}
	if projects, err := s.store.ListProjects(ctx); err == nil {
		for _, p := range projects {
			names[p.ID] = p.DisplayName
		}
	}
	return func(id string) string {
		if n := names[id]; n != "" {
			return n
		}
		return id
	}
}

// retryAfterOf is when a rate limit of a refused certificate ends, for the notification; nil for
// any other item or error.
func retryAfterOf(it AttentionItem) *time.Time {
	if it.Kind != AttentionDomainCertRefused || it.ACME.RetryAfter.IsZero() {
		return nil
	}
	return new(it.ACME.RetryAfter.UTC())
}
