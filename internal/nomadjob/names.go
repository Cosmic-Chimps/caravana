package nomadjob

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// Services by name (research R3, task 2xg2). Each service reaches the other
// services of its app by their bare names, as in Docker Compose, and the
// services of the other apps of its project and environment by the names
// app.ClaimedNames gives them ("<app>-<service>", and "<app>" for the app's
// only service with ports, or its only service). Every service answers to its
// name, whether or not it declares a port. Nomad without Consul has no DNS for
// that, so every group of every app gets a small sidecar task that keeps the group's
// shared /etc/hosts pointing each name at that service's live allocations.
// The rule itself is in internal/app (hostnames.go); this file writes it into
// the job.

// namesTaskName is the sidecar's task name. It must not be "hosts": that
// task's directory would collide with the allocation's hosts file. In the
// group of a service that is itself called "names", the sidecar is
// namesTaskAltName instead (namesTaskFor).
const (
	namesTaskName    = "names"
	namesTaskAltName = "caravana-names"
)

// maxServiceNameLen is the longest service name Nomad allows.
const maxServiceNameLen = 63

// Resources and stop time of the names sidecar. It only sleeps and copies a
// small file now and then.
const (
	namesCPUMHz      = 20
	namesMemoryMB    = 16
	namesKillTimeout = time.Second
)

// namesScript is the sidecar's command. It saves the allocation's own hosts
// file once (a restarted task finds it already saved), writes that plus the
// rendered names over /etc/hosts, then waits until Nomad stops it. "cat >"
// writes the file in place, which keeps Docker's bind mount of /etc/hosts
// working. Nomad interpolates "${...}" in task config, so the script avoids it.
const namesScript = `[ -f /local/base ] || cp /etc/hosts /local/base
cat /local/base /local/names > /etc/hosts
trap 'exit 0' TERM INT
while :; do sleep 3600 & wait $!; done
`

// namesRewrite is what the template runs when the names change: the same
// write as at start, without saving the base again.
const namesRewrite = "cat /local/base /local/names > /etc/hosts"

// namesTaskFor is the sidecar's task name in a service's group: "names",
// unless the service's own task already has that name.
func namesTaskFor(service string) string {
	if service == namesTaskName {
		return namesTaskAltName
	}
	return namesTaskName
}

// internalName is the registration other services find a service by:
// "<app>-<service>-internal". A name Nomad wouldn't take (over 63 characters,
// possible since every service has one) keeps as much of it as fits and ends with a hash of the whole, so it stays unique.
// Names that fit are unchanged, so no registration made before moved.
func internalName(appID, service string) string {
	name := appID + "-" + service + "-internal"
	if len(name) <= maxServiceNameLen {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	suffix := "-" + hex.EncodeToString(sum[:4]) + "-internal"
	return name[:maxServiceNameLen-len(suffix)] + suffix
}

// internalTags are the tags of a service's internal registration that the
// names sidecars of its place read: the place, and each name the service
// claims there.
func internalTags(a app.App, svc app.Service) []string {
	tags := []string{app.PlaceTagPrefix + app.HostPlace(a.ID)}
	for _, n := range a.ClaimedNames(svc) {
		tags = append(tags, app.NameTagPrefix+n)
	}
	return tags
}

// internalRegistration registers a service under its internal name, with the
// allocation's own address ("alloc" mode: the bridge IP), so other services
// can reach it directly. With ports it names the first one; without, the
// registration is the address alone (port 0; lab-checked, Nomad 2.0.7), and a
// caller writes the port the container listens on. It has no check, since the main registration's check already gates deploys, and its
// canaries are tagged so the names template can leave them out. Its tags say
// its place and the names it claims there; a canary keeps them, with the
// canary tag added (a service's canary tags replace its tags).
func internalRegistration(a app.App, svc app.Service) *api.Service {
	tags := internalTags(a, svc)
	portLabel := ""
	if len(svc.Ports) > 0 {
		portLabel = svc.Ports[0].Name
	}
	return &api.Service{
		Name:        internalName(a.ID, svc.Name),
		PortLabel:   portLabel,
		Provider:    "nomad",
		AddressMode: "alloc",
		Tags:        tags,
		CanaryTags:  append(slices.Clone(tags), canaryTag),
	}
}

// NamesVariablePath is the Nomad Variable that lists an app's own names: one
// item per service, its bare name = its internal registration
// (OwnNames). Every task of the app's job may read nomad/jobs/<app>, so the
// names sidecar of each group reads the list there instead of carrying it in
// its template: adding or removing a service then changes no other group's
// spec, and replaces none of their copies (task zk3k). deploy.Register writes
// it before the job.
func NamesVariablePath(appID string) string { return "nomad/jobs/" + appID }

// OwnNames are the app's own names, as NamesVariablePath holds them: each
// service, by its bare name, to its internal registration.
func OwnNames(a app.App) map[string]string {
	names := map[string]string{}
	for _, svc := range a.Services {
		names[svc.Name] = internalName(a.ID, svc.Name)
	}
	return names
}

// JobOwnNames are the own names of a registered app job: each group that has
// its internal registration. deploy.Register keeps them in the list beside the
// new ones, so a rollout that fails and is reverted still finds the services
// the deploy removed. A group at count 0 (a service removed by the deploy
// before, kept in the job until this one) runs no copy and has no name.
func JobOwnNames(job *api.Job) map[string]string {
	names := map[string]string{}
	if job == nil || job.ID == nil {
		return names
	}
	for _, g := range job.TaskGroups {
		if g.Name == nil || (g.Count != nil && *g.Count == 0) {
			continue // a removed service, kept at count 0 for a deploy: no copy, no name
		}
		reg := internalName(*job.ID, *g.Name)
		for _, svc := range g.Services {
			if svc.Name == reg {
				names[*g.Name] = reg
			}
		}
	}
	return names
}

// ownNames says where a names sidecar finds its app's own services.
type ownNames int

const (
	// ownFromVariable: from NamesVariablePath, read live. The app's own job.
	ownFromVariable ownNames = iota
	// ownInTemplate: written into the template. A schedule run's one-off
	// job, which can't read the app's variable (a job reads only its own
	// nomad/jobs/<job> paths) and never changes once registered.
	ownInTemplate
)

// namesTask is the sidecar that keeps /etc/hosts up to date. It starts before
// the service's own task (prestart) and runs beside it (sidecar).
func namesTask(a app.App, service string, s Settings, own ownNames) *api.Task {
	return &api.Task{
		Name:      namesTaskFor(service),
		Driver:    "docker",
		Lifecycle: &api.TaskLifecycle{Hook: "prestart", Sidecar: true},
		Config: helperSecurity(map[string]any{
			"image":   s.namesImage(),
			"command": "/bin/sh",
			"args":    []string{"-c", namesScript},
		}),
		Resources: &api.Resources{
			CPU:      new(namesCPUMHz),
			MemoryMB: new(namesMemoryMB),
		},
		KillTimeout: new(namesKillTimeout),
		Templates: []*api.Template{{
			EmbeddedTmpl: new(namesTemplate(a, own)),
			DestPath:     new("local/names"),
			ChangeMode:   new("script"),
			ChangeScript: &api.ChangeScript{
				Command:     new("/bin/sh"),
				Args:        []string{"-c", namesRewrite},
				Timeout:     new(5 * time.Second),
				FailOnError: new(false),
			},
		}},
	}
}

// namesTemplate renders the group's names, one "<address> <name>" line per
// live allocation. Canaries are left out, so a name keeps pointing at the old
// version until the new one is promoted. A service that isn't registered yet
// renders nothing and simply doesn't resolve. It reads Nomad's live list of
// registrations, so another app deployed, moved or deleted shows up here
// without this app being deployed again, and Translate stays pure.
//
// First the app's own services, by their bare names. The list includes the
// group's own service: Compose resolves a service's own name too, and some
// images (a database or broker that names itself in its config) depend on it.
// During a blue/green rollout, a canary's own name still points at the old
// version until promotion, like every other name. The app's job reads its own
// names from NamesVariablePath (lab-checked, task zk3k: nomadVarExists doesn't
// block, and a change to the variable renders again), so this template is the
// same whatever services the app has; without the variable it renders no own
// names. Each own name is marked in scratch, registered or not.
//
// Then the names the services of the place claim (lab-checked, task 2xg2).
// The template makes two passes over the place's registrations: the first
// marks each name with the registration that claims it, or with "" when a
// second one claims it too (scratch is reset on every render); the second
// writes each name whose mark is its own registration, except the app's own
// bare names, which win here: a service of the app that is down still keeps
// another app's claim on its name out.
func namesTemplate(a app.App, own ownNames) string {
	var b strings.Builder
	notCanary := `{{ if not (.Tags | contains ` + strconv.Quote(canaryTag) + `) }}`
	if own == ownFromVariable {
		path := strconv.Quote(NamesVariablePath(a.ID))
		b.WriteString(`{{ if nomadVarExists ` + path + ` }}{{ with nomadVar ` + path + ` }}{{ range $s, $r := . }}` +
			`{{ scratch.Set (printf "own:%s" $s) true }}{{ range nomadService (printf "%s" $r) }}` + notCanary +
			`{{ .Address }} {{ $s }}` + "\n" + `{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}`)
	} else {
		for _, svc := range a.Services {
			fmt.Fprintf(&b, `{{ scratch.Set %q true }}{{ range nomadService %q }}%s{{ .Address }} %s`+"\n"+`{{ end }}{{ end }}`,
				"own:"+svc.Name, internalName(a.ID, svc.Name), notCanary, svc.Name)
		}
	}

	place := strconv.Quote(app.PlaceTagPrefix + app.HostPlace(a.ID))
	nameTag := strconv.Quote("^" + app.NameTagPrefix)
	// Each claimed name, as $n, inside a registration of the place, as $svc.
	forEachName := func(body string) string {
		return `{{ range nomadServices }}{{ if .Tags | contains ` + place + ` }}{{ $svc := .Name }}{{ range .Tags }}` +
			`{{ if regexMatch ` + nameTag + ` . }}{{ $n := regexReplaceAll ` + nameTag + ` "" . }}` + body +
			`{{ end }}{{ end }}{{ end }}{{ end }}`
	}
	b.WriteString(forEachName(`{{ $k := printf "n:%s" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k "" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}`))

	keep := `(eq (scratch.Get (printf "n:%s" $n)) $svc) (not (scratch.Key (printf "own:%s" $n)))`
	b.WriteString(forEachName(`{{ if and ` + keep + ` }}{{ range nomadService $svc }}` + notCanary + `{{ .Address }} {{ $n }}` + "\n" + `{{ end }}{{ end }}{{ end }}`))
	return b.String()
}
