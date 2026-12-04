// Package app holds Caravana's app model.
//
// Every input (today a prebuilt image; later a compose file or a git repo) is
// normalized into an App. Everything downstream (Nomad translation, routing,
// deploys) only sees this model. After validation, nothing reads Source: it
// records where the app came from, not how to run it.
//
// The json tags are both the stored document format and the API's field
// names, and match the field paths in FieldError. Renaming one is a schema
// change. Pointer fields are omitzero, never omitempty, so the API writes a
// pointer to an empty value back as the store does (a test in internal/api
// walks the model).
package app

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// App is one project a user deploys. It becomes one Nomad job.
type App struct {
	// ID is a stable DNS label, e.g. "blog". It is the Nomad job ID and the
	// <app> part of every service and router name.
	ID string `json:"id"`
	// Name is the display name and the Nomad job name. Empty means ID.
	Name string `json:"name,omitempty"`
	// Source says where the app came from: SourceImage, SourceCompose or SourceSite.
	Source Source `json:"source"`
	// Services run in this order, one task group each. At least one.
	Services []Service `json:"services"`
}

// Defined reports whether the app has a definition to deploy: at least one
// service. An app saved without deploying it (feature 019.5) may have none yet,
// and is only ever stored: nothing deploys it until a deploy brings services.
func (a App) Defined() bool { return len(a.Services) > 0 }

// SourceKind is the kind of input an App was built from.
type SourceKind string

// Source kinds. Both describe services by prebuilt images; the kind only
// records which input the app was normalized from.
const (
	// SourceImage is an app described in Caravana's own model, one image per
	// service.
	SourceImage SourceKind = "image"
	// SourceCompose is an app normalized from a Docker Compose file.
	SourceCompose SourceKind = "compose"
)

// Source records where an App came from. The image itself lives on each
// Service.
type Source struct {
	Kind SourceKind `json:"kind"`
}

// Service is one runnable container. It becomes one Nomad task group with one
// Docker task, so each service scales on its own.
type Service struct {
	// Name is a DNS label, unique within the app.
	Name string `json:"name"`
	// Image is the reference the user wrote, e.g. "traefik/whoami:latest".
	// It is never put in the job: the deployment's resolved digest is.
	Image string `json:"image"`
	// Build says the image is built from a Git repository on the host (feature
	// 050): Image is then the repository the build pushes to, without a tag or
	// digest. nil means Image already exists.
	Build *Build `json:"build,omitzero"`
	// Site says the service serves an uploaded static site (feature 064): the
	// archive that is kept in a backup destination and unpacked in every copy
	// before Caddy starts. nil means no site.
	Site *Site `json:"site,omitzero"`
	// Entrypoint overrides the image's entrypoint: the program and its first
	// arguments, in full. Empty keeps the image's. Command and Args follow it.
	Entrypoint []string `json:"entrypoint,omitempty"`
	// Command overrides the image's default command. Empty keeps it.
	Command string `json:"command,omitempty"`
	// Args are passed to the container, with or without Command.
	Args []string `json:"args,omitempty"`
	// Env holds plain, non-secret config. Names must be unique.
	Env []EnvVar `json:"env,omitempty"`
	// Secrets are environment variables whose values are write-only: they
	// live in the secret store, never in the stored app or the Nomad job.
	// Each deploy replaces the whole list; a name left out is removed.
	Secrets []Secret `json:"secrets,omitempty"`
	// Volumes are directories that keep their data across deploys, each
	// mounted by this service only. A service with a volume runs one copy,
	// and its deploys replace the copy instead of running two at once.
	Volumes []Volume `json:"volumes,omitempty"`
	// Backup makes Caravana back the service up on a schedule to the
	// installation's backup destination: a Postgres database, or the files of
	// its volumes. nil means no backups.
	Backup *Backup `json:"backup,omitzero"`
	// Identities are Nomad workload identities the service asks for: a signed
	// JWT per identity, written to /secrets/nomad_<name>.jwt in every copy and
	// renewed by Nomad (spec 038). None by default.
	Identities []Identity `json:"identities,omitempty"`
	// DNS sets the resolvers, search domains and options in the resolv.conf
	// of every copy. nil keeps the node's.
	DNS *DNS `json:"dns,omitzero"`
	// Ulimits are the container's process limits, by name: only "memlock" and
	// "nofile" (feature 060). None keeps Docker's.
	Ulimits map[string]Ulimit `json:"ulimits,omitempty"`
	// Sysctls are namespaced network kernel settings of the container, such as
	// "net.ipv4.tcp_keepalive_time" (feature 060). Anything else is refused: it
	// would change the server.
	Sysctls map[string]string `json:"sysctls,omitempty"`
	// Files are config files and secret files mounted read-only in every copy
	// (feature 060). None by default.
	Files []File `json:"files,omitempty"`
	// Placement says on which servers the copies may run, by the labels and
	// names of the servers (feature 042). nil means any server that takes
	// work.
	Placement *Placement `json:"placement,omitzero"`
	// Disconnect says how long the copies are kept when their server stops
	// answering, before they are called lost (see Disconnect). nil means
	// DefaultLostAfter.
	Disconnect *Disconnect `json:"disconnect,omitzero"`
	// Security is what the service asks for beyond or below the default its app runs with: capabilities, new
	// privileges, a process limit, a read-only root (feature 067). nil asks nothing.
	Security *Security `json:"security,omitzero"`
	// Ports are the container ports the service listens on.
	Ports []Port `json:"ports,omitempty"`
	// Domains are public hostnames routed over HTTPS. All of a service's
	// domains must use the same port.
	Domains []Domain `json:"domains,omitempty"`
	// Replicas is how many copies run. nil means 1; a set value must be at
	// least 1. With Scale it is only the starting count: a deploy registers
	// the count the service has now (Service.CountFor).
	Replicas *int `json:"replicas,omitzero"`
	// Scale lets Caravana change the number of copies from the service's own
	// metrics, between Scale.Min and Scale.Max (feature 043). nil keeps the
	// count fixed at Replicas.
	Scale *Scale `json:"scale,omitzero"`
	// Resources are the CPU and memory the service reserves. Zero fields use
	// the environment's defaults.
	Resources Resources `json:"resources,omitzero"`
	// Health is the health check. Required when the service has ports, not
	// allowed when it has none. nil means no check. omitzero, not omitempty:
	// the API's encoding/json/v2 leaves out an empty object under omitempty,
	// and an empty check ({}: TCP on the domains' or the only port) must read
	// back as one, or an app read and deployed again loses it. encoding/json
	// (the store) writes it the same either way, so no revision moves.
	Health *HealthCheck `json:"health,omitzero"`
	// StopTimeout is how many seconds Nomad waits after the stop signal
	// before it kills the container, on a deploy, a restart, a stop and a
	// volume backup. 0 uses the default: VolumeStopTimeout for a service with
	// a volume, Nomad's own 5 seconds otherwise.
	StopTimeout int `json:"stopTimeout,omitzero"`
}

// MaxStopTimeout is the longest stop timeout a service may ask for. Nomad
// clients cap a task's kill timeout with max_kill_timeout, 30 s by default.
const MaxStopTimeout = 30

// VolumeStopTimeout is the stop timeout, in seconds, of a service with a
// volume that doesn't set one: a database in the container needs time to shut
// down cleanly before a backup archives its files.
const VolumeStopTimeout = 30

// StopTimeoutOrDefault is the stop timeout in seconds that the service's job
// gets. 0 means Nomad's own 5 seconds.
func (s Service) StopTimeoutOrDefault() int {
	switch {
	case s.StopTimeout > 0:
		return s.StopTimeout
	case len(s.Volumes) > 0:
		return VolumeStopTimeout
	}
	return 0
}

// EnvVar is one plain environment variable. Values that must stay hidden go
// in Service.Secrets instead.
type EnvVar struct {
	// Name must be non-empty and contain neither "=" nor a NUL byte.
	Name string `json:"name"`
	// Value can be any text.
	Value string `json:"value"`
}

// Secret is one secret environment variable of a service.
type Secret struct {
	// Name is letters, digits and "_", not starting with a digit, and unique
	// across the service's secrets and env.
	Name string `json:"name"`
	// Value is the new value: UTF-8 text without a NUL byte. nil keeps the
	// value the secret has now. It is never stored and never returned.
	Value *string `json:"value,omitzero"`
	// From says where an outside secret provider keeps the value (feature
	// 037): a deploy reads it there and writes it into the service's Nomad
	// Variable like a typed one. A secret has a Value or a From, not both. The
	// reference is not secret, so it is stored, recorded and shown as written.
	From *SecretRef `json:"from,omitzero"`
	// Template builds the value from text and references (feature 053): `${name}`
	// inserts the value of Refs[name], `$$` is a literal "$". A secret has a
	// Value, a From or a Template, only one. The template and its refs hold no
	// secret, so they are stored, recorded and shown as written.
	Template string `json:"template,omitempty"`
	// Refs are the references a Template names, by the name it uses. Required
	// with a Template, refused without one.
	Refs map[string]SecretRef `json:"refs,omitempty"`
}

// SecretRef points at one secret of an outside provider.
type SecretRef struct {
	// Provider is the name of a secret provider set up in Settings: a
	// lowercase DNS label (ValidName).
	Provider string `json:"provider"`
	// Path names the secret inside the provider: 1 to 512 bytes of UTF-8
	// text without control characters. For Bella Baxter it is the secret's
	// key.
	Path string `json:"path"`
}

// WithoutValue returns s as Caravana stores and shows it: the name and the
// reference or template, never the value.
func (s Secret) WithoutValue() Secret {
	return Secret{Name: s.Name, From: s.From, Template: s.Template, Refs: maps.Clone(s.Refs)}
}

// IsReference reports whether s gets its value from an outside provider at a
// deploy: a From, or a Template with refs.
func (s Secret) IsReference() bool { return s.From != nil || s.Template != "" }

// Volume is a named directory of the app on one node, mounted into one
// service. It is created on the first deploy that names it and deleted with
// the app.
type Volume struct {
	// Name is lowercase letters, digits, "-" and "_", starting with a letter
	// or digit, and unique across the app.
	Name string `json:"name"`
	// Path is where the service sees it: an absolute path, not "/".
	Path string `json:"path"`
	// ReadOnly mounts it read-only.
	ReadOnly bool `json:"readOnly,omitempty"`
}

// ReservedServiceName is the name of the task Caravana adds beside every
// service that has a volume (feature 016). A service can't take it, so the
// task can't be confused with a service's own.
const ReservedServiceName = "caravana-volumes"

// AllocFolderName is the folder Nomad shares between the tasks of a copy,
// beside one folder per task named after it. Nomad refuses a task of that
// name, and a service's task is named after the service.
const AllocFolderName = "alloc"

// The tasks Caravana adds beside a service with a sqlite backup (feature 029):
// SQLiteTaskName makes and checks the copies of the database, UploadTaskName
// uploads and downloads them. A service can't take either name.
const (
	SQLiteTaskName = "caravana-sqlite"
	UploadTaskName = "caravana-upload"
)

// Backup engines.
const (
	// BackupPostgres is pg_dump and pg_restore, with the credentials the
	// official postgres image reads (POSTGRES_USER, POSTGRES_PASSWORD,
	// POSTGRES_DB) from the service's env or secrets.
	BackupPostgres = "postgres"
	// BackupVolume archives the service's volumes with the service stopped, so
	// it works for any app that keeps its data in a volume (feature 016).
	BackupVolume = "volume"
	// BackupSQLite is a consistent copy of one SQLite file on a volume, made
	// while the service runs (feature 029).
	BackupSQLite = "sqlite"
	// BackupMySQL is mariadb-dump or mysqldump (whichever the service's image
	// has) and the same client to restore, for MySQL and MariaDB. The service
	// keeps running (feature 046).
	BackupMySQL = "mysql"
	// BackupMongoDB is mongodump and mongorestore, with the service running
	// (feature 046).
	BackupMongoDB = "mongodb"
	// BackupOpenSearch is a snapshot the cluster takes of itself through its
	// own API into a folder on a volume, archived while the service runs
	// (feature 061). For OpenSearch, its forks and Elasticsearch.
	BackupOpenSearch = "opensearch"
)

// DumpEngine reports whether engine is one that runs as Nomad jobs and reaches
// the database over its port: Postgres, MySQL and MongoDB. The volume and
// sqlite engines run inside the service's own copy instead. Every place that
// has to know "is this backup a Nomad job" asks here, so a new dump engine is
// one more case in one place.
func DumpEngine(engine string) bool {
	return engine == BackupPostgres || engine == BackupMySQL || engine == BackupMongoDB
}

// Dumps reports whether the backup is a dump engine's (see DumpEngine).
func (b Backup) Dumps() bool { return DumpEngine(b.Engine) }

// Backup is a service's backup policy.
type Backup struct {
	// Engine is how the service is backed up: a dump engine (BackupPostgres,
	// BackupMySQL or BackupMongoDB), for a database Caravana reaches over its
	// port, BackupVolume, for the files of the service's volumes,
	// BackupSQLite, for one SQLite file on a volume, or BackupOpenSearch, for
	// an OpenSearch or Elasticsearch cluster.
	Engine string `json:"engine"`
	// File is the SQLite database's absolute path as the service sees it.
	// Only the sqlite engine takes it, and it is required there: it must lie
	// inside one of the service's writable volumes.
	File string `json:"file,omitempty"`
	// Repository is the folder the cluster writes its snapshots to, as the
	// service sees it (feature 061): equal to or inside one of the service's
	// writable volumes, and named in the cluster's path.repo. Only the
	// opensearch engine takes it, and it is required there.
	Repository string `json:"repository,omitempty"`
	// Schedule is a five-field cron expression, in UTC, or BackupScheduleNever
	// for no automatic backups (Back up now, pinning and restore still work).
	// Empty means every day at 03:00 (DefaultBackupSchedule).
	Schedule string `json:"schedule,omitempty"`
	// Keep is how many backups stay in the destination, 1 to 100. Zero means
	// DefaultBackupKeep.
	Keep int `json:"keep,omitzero"`
	// Restore, when set, restores the backup pinned under Restore.From on
	// Restore.Schedule (feature 036). It works for every engine.
	Restore *RestoreSchedule `json:"restore,omitzero"`
	// Destination names the backup destination the backups go to (feature 052).
	// Empty means the project's default, else the installation's.
	Destination string `json:"destination,omitempty"`
	// CopyTo names other destinations each succeeded backup is copied to, at
	// most MaxBackupCopies, distinct, never Destination itself.
	CopyTo []string `json:"copyTo,omitempty"`
	// CopyKeep is how many backups each copy destination keeps, 1 to 100. Zero
	// means the policy's Keep. Only with CopyTo.
	CopyKeep int `json:"copyKeep,omitzero"`
}

// MaxBackupCopies is how many other destinations a policy may copy to.
const MaxBackupCopies = 2

// RestoreSchedule says when Caravana restores a pinned backup into the
// service, and which one: the backup the owner pinned under From.
type RestoreSchedule struct {
	// Schedule is a five-field cron expression, in UTC. Required.
	Schedule string `json:"schedule"`
	// From is the label of the pinned backup to restore (ValidLabel). Required.
	From string `json:"from"`
}

// ValidLabel reports whether s can label a pinned backup: 1 to 32 lowercase
// letters, digits and hyphens, starting and ending with a letter or digit.
func ValidLabel(s string) bool { return pinLabelRE.MatchString(s) }

// Defaults of a backup policy.
const (
	DefaultBackupSchedule = "0 3 * * *"
	DefaultBackupKeep     = 7
)

// BackupScheduleNever is the Schedule that takes no automatic backups
// (feature 039). It is an explicit word: an empty Schedule still means
// DefaultBackupSchedule.
const BackupScheduleNever = "never"

// ScheduleOrDefault is the stored schedule word the backup runs on: a cron
// expression, or BackupScheduleNever. It is not always a cron line, so anything
// that turns it into a time must check Automatic first.
func (b Backup) ScheduleOrDefault() string {
	if b.Schedule == "" {
		return DefaultBackupSchedule
	}
	return b.Schedule
}

// Automatic reports whether Caravana backs up on a schedule by itself, that is,
// whether the schedule is a cron line and not BackupScheduleNever.
func (b Backup) Automatic() bool { return b.Schedule != BackupScheduleNever }

// KeepOrDefault is how many backups stay.
func (b Backup) KeepOrDefault() int {
	if b.Keep == 0 {
		return DefaultBackupKeep
	}
	return b.Keep
}

// CopyKeepOrDefault is how many backups each copy destination keeps: CopyKeep,
// else what the policy keeps in its own destination.
func (b Backup) CopyKeepOrDefault() int {
	if b.CopyKeep == 0 {
		return b.KeepOrDefault()
	}
	return b.CopyKeep
}

// SQLiteFile finds where the database of a sqlite backup is: the service's
// volume that holds Backup.File (the one with the longest path when volumes
// are nested) and the file's path inside it, with no leading "/". ok is false
// when the service has no sqlite backup or no volume holds the file; the
// mount itself is not a file inside it. Pure: it only reads the model.
func (s Service) SQLiteFile() (volume Volume, inVolume string, ok bool) {
	if s.Backup == nil || s.Backup.Engine != BackupSQLite {
		return Volume{}, "", false
	}
	best := -1
	for i, v := range s.Volumes {
		prefix := v.Path + "/"
		if strings.HasPrefix(s.Backup.File, prefix) && (best < 0 || len(v.Path) > len(s.Volumes[best].Path)) {
			best = i
		}
	}
	if best < 0 {
		return Volume{}, "", false
	}
	v := s.Volumes[best]
	return v, s.Backup.File[len(v.Path)+1:], true
}

// OpenSearchRepository finds where the snapshot folder of an opensearch backup
// is: the service's volume that holds Backup.Repository (the one with the
// longest path when volumes are nested) and the folder's path inside it, with
// no leading "/" ("" for the mount itself, which is allowed here). ok is false
// when the service has no opensearch backup or no volume holds the folder.
// Pure: it only reads the model.
func (s Service) OpenSearchRepository() (volume Volume, inVolume string, ok bool) {
	if s.Backup == nil || s.Backup.Engine != BackupOpenSearch {
		return Volume{}, "", false
	}
	best := -1
	for i, v := range s.Volumes {
		inside := s.Backup.Repository == v.Path || strings.HasPrefix(s.Backup.Repository, v.Path+"/")
		if inside && (best < 0 || len(v.Path) > len(s.Volumes[best].Path)) {
			best = i
		}
	}
	if best < 0 {
		return Volume{}, "", false
	}
	v := s.Volumes[best]
	return v, strings.TrimPrefix(s.Backup.Repository[len(v.Path):], "/"), true
}

// WithoutSecretValues returns a copy of a whose secrets have names (and
// references, which are not secret) only, the form Caravana stores and shows. Deployed again, it keeps every value.
func (a App) WithoutSecretValues() App {
	services := make([]Service, len(a.Services))
	for i, svc := range a.Services {
		if len(svc.Secrets) > 0 {
			names := make([]Secret, len(svc.Secrets))
			for j, s := range svc.Secrets {
				names[j] = s.WithoutValue()
			}
			svc.Secrets = names
		}
		services[i] = svc
	}
	a.Services = services
	return a
}

// WithLowercaseHosts returns the app with every domain's host in lowercase. DNS names are
// case-insensitive, so "WWW.Example.com" and "www.example.com" are the same name: a host typed
// with capitals is lowercased on the way in rather than refused, and the stored definition
// only changes when a host had capitals. An app with none is returned as it is (the same
// slices); otherwise the changed services are copied, never the caller's.
func (a App) WithLowercaseHosts() App {
	var services []Service
	for i, svc := range a.Services {
		var domains []Domain
		for j, d := range svc.Domains {
			lower := strings.ToLower(d.Host)
			if lower == d.Host {
				continue
			}
			if domains == nil {
				domains = slices.Clone(svc.Domains)
			}
			domains[j].Host = lower
		}
		if domains == nil {
			continue
		}
		if services == nil {
			services = slices.Clone(a.Services)
		}
		services[i].Domains = domains
	}
	if services != nil {
		a.Services = services
	}
	return a
}

// Port is a named container port. Nomad maps a dynamic host port to it, or a
// fixed one when the port is published.
type Port struct {
	// Name is the port label, e.g. "http": a lowercase letter, then lowercase
	// letters, digits or underscores.
	Name string `json:"name"`
	// ContainerPort is the port inside the container, 1 to 65535.
	ContainerPort int `json:"containerPort"`
	// Protocol says what the app speaks on the port: "tcp", "udp" or
	// "tcp+udp"; empty means tcp. Nomad maps both protocols for every port,
	// so this decides only what a health check or a domain may use. It is
	// stored as sent, never normalized.
	Protocol string `json:"protocol,omitempty"`
	// Published is a fixed port on the host's public address (spec 041),
	// 1 to 65535, mapped to ContainerPort while the copy runs. 0 means not
	// published: the port stays a dynamic one on the private interface.
	Published int `json:"published,omitzero"`
}

// The values of Port.Protocol.
const (
	ProtocolTCP    = "tcp"
	ProtocolUDP    = "udp"
	ProtocolTCPUDP = "tcp+udp"
)

// SpeaksTCP reports whether the app speaks TCP on the port: a health check,
// a domain or Traefik can only use such a port.
func (p Port) SpeaksTCP() bool {
	return p.Protocol == "" || p.Protocol == ProtocolTCP || p.Protocol == ProtocolTCPUDP
}

// IsPublished reports whether the port has a fixed host port.
func (p Port) IsPublished() bool { return p.Published != 0 }

// Publishes reports whether any of the service's ports is published.
func (s Service) Publishes() bool {
	for _, p := range s.Ports {
		if p.IsPublished() {
			return true
		}
	}
	return false
}

// MaxPublishedPorts is how many ports one service may publish: each is one
// Nomad reservation, and ranges are not offered.
const MaxPublishedPorts = 16

// ReservedPorts are the host ports a service may not publish, each held by
// something on the server. Nomad would place the copy and the mapping would
// shadow the real listener, so these fail at deploy time instead.
var ReservedPorts = []int{
	22,    // SSH
	80,    // Traefik, HTTP
	443,   // Traefik, HTTPS
	4646,  // Nomad HTTP API
	4647,  // Nomad RPC
	4648,  // Nomad serf
	7070,  // Caravana's console and API
	7071,  // Caravana's webhook-only listener
	8081,  // Traefik's metrics, read by Caravana
	51820, // WireGuard between servers
}

// reservedPortUse says what holds a reserved port, for the refusal's message.
func reservedPortUse(port int) string {
	switch port {
	case 22:
		return "SSH"
	case 80, 443:
		return "Traefik serves web traffic there"
	case 4646, 4647, 4648:
		return "Nomad uses it"
	case 7070, 7071:
		return "Caravana uses it"
	case 8081:
		return "Traefik's metrics, read by Caravana"
	case 51820:
		return "WireGuard between servers"
	}
	return ""
}

// Domain is a public hostname routed over HTTPS to one port of a service.
type Domain struct {
	// Host is a lowercase hostname, unique across the whole app. A host sent with capitals is
	// lowercased by a deploy (WithLowercaseHosts), since DNS names are case-insensitive.
	Host string `json:"host"`
	// Port is the Name of a Port declared on the same service.
	Port string `json:"port"`
	// Path, when set, limits the domain to URLs under that prefix ("/api").
	Path string `json:"path,omitempty"`
	// WWWRedirect makes this host the target of its pair (see RedirectPair):
	// the pair redirects here.
	WWWRedirect bool `json:"wwwRedirect,omitzero"`
	// TeamOnly puts HTTP basic auth (user "team") in front of the domain.
	TeamOnly bool `json:"teamOnly,omitzero"`
}

// HasOptions reports whether the domain has any option, which gives it a
// router of its own.
func (d Domain) HasOptions() bool {
	return d.Path != "" || d.WWWRedirect || d.TeamOnly
}

// RedirectPair is the other name a WWWRedirect on this host covers: "<h>" for
// "www.<h>", "www.<h>" for an apex "<h>", and "" for any other host (a
// subdomain that isn't "www.").
func (d Domain) RedirectPair() string {
	if rest, ok := strings.CutPrefix(d.Host, "www."); ok && strings.Contains(rest, ".") {
		return rest
	}
	if IsApex(d.Host) {
		return "www." + d.Host
	}
	return ""
}

// IsApex reports whether host is an apex: exactly one dot ("example.com").
// Telling a registered domain apart in general ("example.co.uk") needs the
// public suffix list, which Caravana doesn't carry, so such a host reads as a
// subdomain. The console's DNS record advice uses the same rule.
func IsApex(host string) bool {
	return strings.Count(host, ".") == 1
}

// HealthCheck tells Nomad how to decide that a service is healthy. Deploys wait
// for it and revert automatically when it keeps failing.
type HealthCheck struct {
	// Path makes it an HTTP check on that path, which must start with "/".
	// Empty means a TCP check.
	Path string `json:"path,omitempty"`
	// Port is the Name of the port to check. Empty means the domains' port or,
	// without domains, the service's only port.
	Port string `json:"port,omitempty"`
	// Interval is the time between checks. Zero means 10s.
	Interval time.Duration `json:"interval,omitempty"`
	// Timeout is how long one check may take. Zero means 2s. It must be
	// shorter than Interval.
	Timeout time.Duration `json:"timeout,omitempty"`
	// StartPeriod is how long a copy has to pass its first check, which a
	// rollout waits for before it calls the copy unhealthy. Zero means
	// DefaultStartPeriod; otherwise MinStartPeriod to MaxStartPeriod. A slow
	// first start (database migrations) needs more than the default.
	StartPeriod time.Duration `json:"startPeriod,omitzero"`
}

// The start period (HealthCheck.StartPeriod) and its bounds.
const (
	DefaultStartPeriod = 3 * time.Minute
	MinStartPeriod     = 30 * time.Second
	MaxStartPeriod     = 30 * time.Minute
)

// Resources are what a service reserves on its node.
type Resources struct {
	// CPUMHz is the CPU share in MHz. Zero means the environment default.
	CPUMHz int `json:"cpuMHz,omitempty"`
	// MemoryMB is the memory reserved for the service, in MB: what the
	// scheduler counts when it places copies. Zero means the environment
	// default.
	MemoryMB int `json:"memoryMB,omitempty"`
	// MemoryMaxMB is the most memory the service may use while the node has
	// it spare, in MB; past it the copy is killed and restarted. Zero means
	// the larger of the reservation and the environment default.
	MemoryMaxMB int `json:"memoryMaxMB,omitempty"`
}
