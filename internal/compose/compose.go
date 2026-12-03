// Package compose turns a Docker Compose file into Caravana's app model.
//
// It is the only package that imports compose-go, and it is pure: the file
// arrives as bytes, nothing is read from disk or from the environment, and
// the same request always gives the same app and warnings. Every attribute
// of the file is honored, honored with a warning, or refused with an error
// naming its path in the file (constitution IV). The list of what is
// honored is in fields.go.
package compose

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/sirupsen/logrus"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// MaxComposeBytes is the largest file Caravana reads.
const MaxComposeBytes = 512 << 10

// Request is a Compose file and what Compose has no words for, per service.
// The json tags are the API's field names.
type Request struct {
	// Compose is the file, as `docker compose up` would read it.
	Compose string `json:"compose"`
	// Name is the app's display name. Empty means the app ID.
	Name string `json:"name,omitempty"`
	// Services holds, per service of the file (by its name), its domains,
	// health check and secrets.
	Services map[string]Overlay `json:"services,omitempty"`
}

// WithoutSecretValues returns the request with every secret's value removed,
// names and references kept: what Caravana keeps and shows of a request. Deployed again, the
// secret store still holds the values. The copy has its own Services map and
// Secrets slices, so changing it never changes r. (Domains and the rest are
// shared with r: nothing here writes to them.)
func (r Request) WithoutSecretValues() Request {
	if r.Services == nil {
		return r
	}
	services := make(map[string]Overlay, len(r.Services))
	for name, overlay := range r.Services {
		if len(overlay.Secrets) > 0 {
			names := make([]app.Secret, len(overlay.Secrets))
			for i, s := range overlay.Secrets {
				names[i] = s.WithoutValue()
			}
			overlay.Secrets = names
		}
		services[name] = overlay
	}
	r.Services = services
	return r
}

// Overlay is the Caravana-only part of one service.
type Overlay struct {
	// Domains are public hostnames routed over HTTPS to the service.
	Domains []Domain `json:"domains,omitempty"`
	// Health is the check Nomad runs. nil means a TCP check on the first
	// port, when the service has ports.
	Health *Health `json:"health,omitzero"`
	// Secrets are the service's secrets, as in app.Service.
	Secrets []app.Secret `json:"secrets,omitempty"`
	// Backup makes the service a database Caravana backs up, as in
	// app.Service.
	Backup *app.Backup `json:"backup,omitzero"`
	// Identities are the Nomad workload identities the service asks for, as
	// in app.Service (spec 038).
	Identities []app.Identity `json:"identities,omitempty"`
	// Placement says on which servers the service's copies may run, as in
	// app.Service (spec 042).
	Placement *app.Placement `json:"placement,omitzero"`
	// Security is what the service asks for beyond or below the default capabilities, new privileges, process
	// limit and root filesystem, as in app.Service (spec 067). It is the way to set them without the file's
	// cap_add, cap_drop, read_only, security_opt and pids_limit; a service with both is refused.
	Security *app.Security `json:"security,omitzero"`
	// Scale lets Caravana change how many copies the service runs from its
	// own metrics, as in app.Service (spec 043). The file's replicas is then
	// the starting count.
	Scale *app.Scale `json:"scale,omitzero"`
	// Disconnect says how long the service's copies are kept when their
	// server stops answering, as in app.Service (network blips). nil means
	// the default.
	Disconnect *app.Disconnect `json:"disconnect,omitzero"`
	// Files are config files and secret files mounted read-only in every
	// copy, as in app.Service (spec 060). They are added to the files the
	// file's configs make; a path in both is refused.
	Files []app.File `json:"files,omitempty"`
	// Publish opens ports of the service on the server's address (spec 041).
	// The file's own published numbers only warn: an entry here is how the
	// owner publishes one.
	Publish []Publish `json:"publish,omitempty"`
}

// Empty says the overlay sets nothing, so a request needs no entry for the
// service.
func (o Overlay) Empty() bool {
	return len(o.Domains) == 0 && o.Health == nil && len(o.Secrets) == 0 && o.Backup == nil &&
		len(o.Identities) == 0 && o.Placement == nil && o.Security == nil && o.Scale == nil && o.Disconnect == nil && len(o.Publish) == 0 &&
		len(o.Files) == 0
}

// Publish publishes one container port of the service.
type Publish struct {
	// Port is the container port: one the file declares.
	Port int `json:"port"`
	// Published is the host port. Zero means the same number as Port.
	Published int `json:"published,omitzero"`
}

// Domain routes Host to one container port of the service, with the options
// of app.Domain (feature 023).
type Domain struct {
	Host string `json:"host"`
	// Port is the container port. Zero is allowed when the service has one.
	Port int `json:"port,omitzero"`
	// Path, when set, limits the domain to URLs under that prefix ("/api").
	Path string `json:"path,omitempty"`
	// WWWRedirect makes Host the target of its pair (www.<h> or <h>), which
	// redirects here.
	WWWRedirect bool `json:"wwwRedirect,omitzero"`
	// TeamOnly puts HTTP basic auth (user "team") in front of the domain.
	TeamOnly bool `json:"teamOnly,omitzero"`
}

// Health is a check Nomad can run: HTTP on Path, or TCP when Path is empty.
type Health struct {
	Path string `json:"path,omitempty"`
	// Port is the container port to check. Zero means the domains' port, or
	// the service's only port.
	Port     int           `json:"port,omitzero"`
	Interval time.Duration `json:"interval,omitzero"`
	Timeout  time.Duration `json:"timeout,omitzero"`
	// StartPeriod is how long a copy has to pass its first check: 30s to 30m,
	// zero for the default (3 minutes), or what the file's start_period asks
	// when that is more. A slow first start (migrations) needs it.
	StartPeriod time.Duration `json:"startPeriod,omitzero"`
}

// quiet sends compose-go's log lines (it logs warnings with logrus) nowhere,
// once. Caravana says the same things itself, as errors or warnings with a
// field. Caravana logs with log/slog, so nothing else uses logrus.
var quiet sync.Once

// Translate turns req into the app appID, plus warnings about what changed
// in meaning. Errors are *app.FieldError: Field is a path in the file
// ("services.web.build"), in the request ("services.web.domains[0].port"),
// or "compose" for the file as a whole (bad YAML, an unset variable).
func Translate(appID string, req Request) (app.App, []app.Warning, error) {
	quiet.Do(func() { logrus.SetOutput(io.Discard) })

	if req.Compose == "" {
		return app.App{}, nil, app.NewFieldError("compose", "is required")
	}
	if len(req.Compose) > MaxComposeBytes {
		return app.App{}, nil, app.NewFieldError("compose", "is %d bytes; at most %d are read", len(req.Compose), MaxComposeBytes)
	}

	p, err := load(appID, req.Compose)
	if err != nil {
		return app.App{}, nil, err
	}

	names := make([]string, 0, len(p.Services))
	for name := range p.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range sortedKeys(req.Services) {
		if _, ok := p.Services[name]; !ok {
			return app.App{}, nil, app.NewFieldError("services."+name, "the file has no service %q", name)
		}
	}
	if len(names) == 0 {
		return app.App{}, nil, app.NewFieldError("services", "the file has no services")
	}

	a := app.App{ID: appID, Name: req.Name, Source: app.Source{Kind: app.SourceCompose}}
	warnings := projectWarnings(p)
	for _, name := range names {
		svc, w, err := service(p, p.Services[name], req.Services[name])
		if err != nil {
			return app.App{}, nil, err
		}
		a.Services = append(a.Services, svc)
		warnings = append(warnings, w...)
	}

	if err := app.ValidateApp(a); err != nil {
		return app.App{}, nil, PublishedInOverlay(inFile(err, names), a, req)
	}
	sort.SliceStable(warnings, func(i, j int) bool {
		if warnings[i].Field != warnings[j].Field {
			return warnings[i].Field < warnings[j].Field
		}
		return warnings[i].Message < warnings[j].Message
	})
	return a, warnings, nil
}

// load parses the file with compose-go: from bytes, with no working
// directory, no environment and no files read (research R1). It checks the
// attributes against the allowlist and refuses the first one outside it.
func load(appID, src string) (*types.Project, error) {
	var unsupported []loader.UnsupportedAttribute
	var unset []string

	details := types.ConfigDetails{
		WorkingDir:  "/nonexistent", // never read with the options below
		ConfigFiles: []types.ConfigFile{{Filename: "compose.yaml", Content: []byte(src)}},
		Environment: types.Mapping{}, // the only source for ${...}: nothing
	}
	p, err := loader.LoadWithContext(context.Background(), details,
		func(o *loader.Options) {
			o.SetProjectName(appID, true)
			o.ResolvePaths = false
			o.SkipResolveEnvironment = true
			o.SkipResolveLabels = true
			o.SkipInclude = true
			o.SkipExtends = true
			o.Interpolate.Substitute = substitute(&unset)
		},
		loader.WithSupportedAttributes(supported, func(found []loader.UnsupportedAttribute) { unsupported = found }))
	if len(unset) > 0 {
		sort.Strings(unset)
		return nil, app.NewFieldError("compose",
			"variable %q has no value: Caravana doesn't read its own environment into a file; give it a default (${%s:-value})", unset[0], unset[0])
	}
	if err != nil {
		return nil, app.NewFieldError("compose", "%s", strings.TrimPrefix(err.Error(), "validating compose.yaml: "))
	}
	if len(unsupported) > 0 {
		return nil, refused(unsupported[0])
	}
	if err := checkDrivers(p); err != nil {
		return nil, err
	}
	if err := checkConfigs(p); err != nil {
		return nil, err
	}
	return p, nil
}

// substitute is compose-go's own variable substitution, except that it
// records each variable that has no value and no default (in Compose it
// silently becomes ""). Defaults like ${NAME:-value} and the $$ escape work
// as in Compose.
func substitute(unset *[]string) func(string, template.Mapping) (string, error) {
	replace := func(s string, mapping template.Mapping, cfg *template.Config) (string, error) {
		var asked string
		record := func(name string) (string, bool) {
			asked = name
			return mapping(name)
		}
		value, applied, err := template.DefaultReplacementAppliedFunc(s, record, cfg)
		if err == nil && !applied && asked != "" {
			*unset = append(*unset, asked)
		}
		return value, err
	}
	return func(s string, mapping template.Mapping) (string, error) {
		return template.SubstituteWithOptions(s, mapping, template.WithReplacementFunction(replace), template.WithoutLogging)
	}
}

// InFile rewrites the field of a model error about a, an app Translate made,
// to its path in the file: "services[1].backup" becomes "services.db.backup".
// Other errors are returned as they are. The deploy flow uses it for what it
// refuses after translation.
func InFile(err error, a app.App) error {
	names := make([]string, len(a.Services))
	for i, svc := range a.Services {
		names[i] = svc.Name
	}
	return inFile(err, names)
}

// inFile rewrites a model error's field ("services[1].volumes[0].name") to
// the service's path in the file ("services.db.volumes[0].name"). names are
// the services in the app's order.
func inFile(err error, names []string) error {
	fe, ok := err.(*app.FieldError)
	if !ok {
		return err
	}
	var i int
	var rest string
	if n, _ := fmt.Sscanf(fe.Field, "services[%d]", &i); n == 1 && i >= 0 && i < len(names) {
		prefix := fmt.Sprintf("services[%d]", i)
		rest = strings.TrimPrefix(fe.Field, prefix)
		return app.NewFieldError("services."+names[i]+rest, "%s", fe.Message)
	}
	return fe
}

// PublishedInOverlay renames an error about a port's published number to the
// overlay entry that published it: "services.web.ports[1].published" becomes
// "services.web.publish[0].published". Other errors are returned as they are.
// The deploy flow uses it, after InFile, for what it refuses after translation.
func PublishedInOverlay(err error, a app.App, req Request) error {
	fe, ok := err.(*app.FieldError)
	if !ok {
		return err
	}
	for _, svc := range a.Services {
		prefix := "services." + svc.Name + ".ports["
		rest, found := strings.CutPrefix(fe.Field, prefix)
		if !found {
			continue
		}
		var j int
		var tail string
		if n, _ := fmt.Sscanf(rest, "%d]%s", &j, &tail); n != 2 || tail != ".published" || j < 0 || j >= len(svc.Ports) {
			return err
		}
		for k, pub := range req.Services[svc.Name].Publish {
			if pub.Port == svc.Ports[j].ContainerPort {
				return app.NewFieldError(fmt.Sprintf("services.%s.publish[%d].published", svc.Name, k), "%s", fe.Message)
			}
		}
	}
	return err
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
