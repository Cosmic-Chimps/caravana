package api

import (
	"net/http"
	"time"

	"github.com/cosmic-chimps/caravana/internal/service"
)

// attentionItemJSON is one thing that needs the owner (schema AttentionItem).
// It carries the facts; the console writes the sentence.
type attentionItemJSON struct {
	Kind             string   `json:"kind"`
	AppID            string   `json:"appId,omitempty"`
	Project          string   `json:"project,omitempty"`
	Environment      string   `json:"environment,omitempty"`
	AppName          string   `json:"appName,omitempty"`
	Service          string   `json:"service,omitempty"`
	Schedule         string   `json:"schedule,omitempty"`   // the schedule kinds (feature 022): its name
	ScheduleID       string   `json:"scheduleId,omitempty"` // and its ID
	Copies           []string `json:"copies,omitempty"`
	DeploymentID     string   `json:"deploymentId,omitempty"`
	DeploymentStatus string   `json:"deploymentStatus,omitempty"`
	JobVersion       *uint64  `json:"jobVersion,omitempty"`
	// The domain kinds (feature 023): the host, the address its DNS gave that
	// isn't this host's, and when its certificate ends.
	Domain      string     `json:"domain,omitempty"`
	AddressSeen string     `json:"addressSeen,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	// disk_nearly_full (feature 025): the filesystem, what is on it, how full
	// it is, what is left and the level. Host-level, so there is no appId.
	Mount       string   `json:"mount,omitempty"`
	Holds       []string `json:"holds,omitempty"`
	UsedPercent *float64 `json:"usedPercent,omitempty"`
	FreeBytes   *int64   `json:"freeBytes,omitempty"`
	Level       string   `json:"level,omitempty"`
	// server_cpu_high and server_memory_high: how full the server's CPU or memory is (usedPercent),
	// the threshold the owner set, how long it has been at or above it as of the newest sample, and
	// level (warning). server names the server when the cluster has more than one; there is no appId.
	Threshold   *float64 `json:"threshold,omitempty"`
	HeldMinutes *int     `json:"heldMinutes,omitempty"`
	// server_down and server_certificate_expiring (feature 031), and server_ssh_password_login and
	// server_port_open (feature 069): the server's name. The certificate kind's end is expiresAt above;
	// the items have no appId.
	Server string `json:"server,omitempty"`
	// backup_failed and backup_copy_failed (feature 052): the backup destination the failed backup was
	// going to, or the one the failed copy was going to.
	Destination string `json:"destination,omitempty"`
	// copies_unplaced (feature 042): how many copies Nomad has queued; server_move_incomplete: how many
	// movable copies still run on the server (named by server above).
	Queued int `json:"queued,omitzero"`
	Left   int `json:"left,omitzero"`
	// certificate_expiring (feature 034): the uploaded certificate's ID and names; expiresAt (above) is
	// when it ends, and level is failed once it has, else warning. The item has no appId.
	Certificate string   `json:"certificate,omitempty"`
	Names       []string `json:"names,omitempty"`
	// caravana_image_vulnerable (feature 065): one of Caravana's own images: its digest, its name in the
	// console's words, how many fixable packages it has at or above the notify level and how many apps run
	// it; level is warning. The item has no appId.
	Image       string `json:"image,omitempty"`
	ImageName   string `json:"imageName,omitempty"`
	Fixable     int    `json:"fixablePackages,omitzero"`
	UsedByCount int    `json:"usedByApps,omitzero"`
	// scale_at_max (feature 043): the service's count, which is its maximum.
	Count int `json:"count,omitzero"`
	// image_vulnerable (feature 066): the newer image that fixes it, when the service has one.
	Update *attentionUpdateJSON `json:"update,omitempty"`
	At     time.Time            `json:"at"`
	Detail string               `json:"detail,omitempty"`
}

func toAttentionItemJSON(it service.AttentionItem) attentionItemJSON {
	out := attentionItemJSON{Kind: string(it.Kind), AppID: it.AppID, Project: it.Project, Environment: it.Environment, AppName: it.AppName,
		Service: it.Service, Schedule: it.Schedule, ScheduleID: it.ScheduleID, Copies: it.Copies,
		DeploymentID: it.Deployment, DeploymentStatus: string(it.DeploymentStatus), JobVersion: it.Version,
		Domain: it.Domain, AddressSeen: it.AddressSeen, ExpiresAt: it.ExpiresAt, At: it.When, Detail: it.Detail,
		Destination: it.Destination}
	if it.Kind == service.AttentionDiskNearlyFull {
		out.Mount, out.Holds, out.Level, out.Server = it.Mount, it.Holds, string(it.Level), it.Server
		out.UsedPercent, out.FreeBytes = &it.UsedPercent, &it.FreeBytes
	}
	if it.Kind == service.AttentionServerCPUHigh || it.Kind == service.AttentionServerMemoryHigh {
		out.Server, out.Level = it.Server, string(it.Level)
		out.UsedPercent, out.Threshold, out.HeldMinutes = &it.UsedPercent, &it.Threshold, &it.HeldMinutes
	}
	if it.Kind == service.AttentionServerDown || it.Kind == service.AttentionServerCertExpiring {
		out.Server, out.Level = it.Server, string(it.Level) // failed for a server that is down, else warning
	}
	if it.Kind == service.AttentionServerMoveIncomplete {
		out.Server, out.Level, out.Left = it.Server, string(it.Level), it.Left
	}
	if it.Kind == service.AttentionSSHPasswordLogin || it.Kind == service.AttentionServerPortOpen {
		out.Server, out.Level = it.Server, string(it.Level) // warning; detail names the ports and programs, never an address
	}
	if it.Kind == service.AttentionDomainDNSElsewhere {
		out.Level = string(it.Level) // warning behind Cloudflare's proxy, else failed
	}
	if it.Kind == service.AttentionCopiesUnplaced {
		out.Queued = it.Queued
	}
	if it.Kind == service.AttentionScaleAtMax {
		out.Count = it.Count
	}
	if it.Kind == service.AttentionImageVulnerable {
		out.Level = string(it.Level) // failed when an advisory is critical, else warning; detail is the sentence
		if it.UpdateRef != "" {
			out.Update = &attentionUpdateJSON{Ref: it.UpdateRef, Kind: it.UpdateKind, FixesCritical: it.UpdateFixesCritical, FixesHigh: it.UpdateFixesHigh}
		}
	}
	if it.Kind == service.AttentionCaravanaImageVulnerable {
		out.Image, out.ImageName, out.Fixable, out.UsedByCount, out.Level = it.Image, it.ImageName, it.Fixable, it.UsedBy, string(it.Level)
	}
	if it.Kind == service.AttentionCaravanaUpdateFailed {
		out.Level = string(it.Level) // failed for a run that failed, else warning
	}
	if it.Kind == service.AttentionSelfBackupNoKey || it.Kind == service.AttentionSelfBackupFailed || it.Kind == service.AttentionSelfBackupOld {
		out.Level = string(it.Level) // failed for a failed backup, else warning; detail is the sentence
	}
	if it.Kind == service.AttentionCertificateExpiring {
		out.Certificate, out.Names, out.Level = it.Certificate, it.Names, string(it.Level) // failed once it has ended, else warning
	}
	return out
}

// listAttention answers GET /v1/attention: what needs the owner, newest
// first, the list the console's home shows. When Nomad can't be read the
// answer is still 200: the items that come from the store are there, and
// copiesUnknown says the copy ones may be missing.
func (s *server) listAttention(w http.ResponseWriter, r *http.Request) error {
	att, err := s.svc.Attention(r.Context())
	if err != nil {
		return err
	}
	out := struct {
		Items         []attentionItemJSON `json:"items"`
		CopiesUnknown bool                `json:"copiesUnknown"`
		DisksUnknown  bool                `json:"disksUnknown"`
		OSUnknown     bool                `json:"osUnknown"`
	}{Items: make([]attentionItemJSON, 0, len(att.Items)), CopiesUnknown: att.CopiesUnknown, DisksUnknown: att.DisksUnknown, OSUnknown: att.OSUnknown}
	for _, it := range att.Items {
		out.Items = append(out.Items, toAttentionItemJSON(it))
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}
