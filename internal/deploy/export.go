package deploy

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/mesh"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/registry"
)

// Export returns deployment dep of app a as a Nomad jobspec in HCL: the job
// Register submitted for it, after a header saying what the job needs from
// the cluster. deployed is when the deployment was made. It reads nothing
// from Nomad, and the file holds no secret value: secrets reach the job
// through a Nomad Variable, which the header names.
//
// simplified: it uses today's settings (Traefik entrypoint, cert resolver,
// names image), not the ones of the deployment's time. They change only
// when the operator reconfigures Caravana; if that matters, store the
// settings with each deployment. The same goes for private, the registry hosts
// the caller holds credentials for today (as for Translate): an image from one
// of them is exported with the docker auth block and its credentials variable
// named in the header, never with a credential.
//
// markers are the deployment markers each group was registered with (the
// deployment's Markers); nil, as for a deployment recorded before groups had
// their own, gives every group dep.ID.
//
// A deployment that removed a service registered that service's group at
// count 0 too (keepRemovedGroups), so its copies stop; the export, made from
// the app's definition, has no such group.
func (d *Deployer) Export(a app.App, dep app.Deployment, deployed time.Time, private map[string]bool,
	markers map[string]string) ([]byte, error) {
	res, err := nomadjob.Translate(a.WithoutSecretValues(), dep, d.settings, private)
	if err != nil {
		return nil, fmt.Errorf("export deployment %q of %q: %w", dep.ID, a.ID, err)
	}
	nomadjob.WithMarkers(res.Job, markers)
	return nomadjob.HCL(res.Job, exportHeader(a, dep, deployed, d.settings, private)), nil
}

// exportHeader says where the file comes from and what the job needs from
// the cluster: routing, host volumes and secrets.
func exportHeader(a app.App, dep app.Deployment, deployed time.Time, s nomadjob.Settings, private map[string]bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Nomad job for app %q, exported by Caravana.\n", a.ID)
	fmt.Fprintf(&b, "Deployment %s, deployed %s.\n", dep.ID, deployed.UTC().Format(time.RFC3339))
	b.WriteString("Rendered with this Caravana's current settings (entrypoint, certificate resolver, default memory and CPU,\n")
	b.WriteString("helper images), so it can differ from the job that ran if those settings changed since.\n")
	fmt.Fprintf(&b, "Run it with: nomad job run %s.nomad.hcl\n", a.ID)
	b.WriteString("\nWhat it needs from the cluster:\n")

	var routes, teamAuth, volumes, volumeVars, siteVars, secrets, pulls, backups, published, scaled []string
	for _, svc := range a.Services {
		if entry, ok := nomadjob.PrivateRegistry(dep.Digests[svc.Name], private); ok {
			host := registry.EntryHost(entry)
			// Without the variable, the task's template waits for it and the
			// service never starts.
			path := nomadjob.PullCredentialsPath(a.ID, svc.Name)
			pulls = append(pulls, fmt.Sprintf(
				"- Nomad Variable %s with %s and %s, which the %s task reads to pull its image from %s.\n"+
					"  Create it before running the job, e.g. nomad var put %s %s=<user> %s=<token>",
				path, nomadjob.RegistryUsernameEnv, nomadjob.RegistryPasswordEnv, svc.Name, host,
				path, nomadjob.RegistryUsernameEnv, nomadjob.RegistryPasswordEnv))
		}
		for _, dom := range svc.Domains {
			routes = append(routes, fmt.Sprintf("  %s -> service %s, port %s%s", dom.Host, svc.Name, dom.Port, domainOptions(dom)))
			if dom.TeamOnly {
				// Without the middleware, Traefik disables the router: the
				// domain answers 404 instead of opening unguarded.
				router := nomadjob.DomainRouterName(a.ID, svc.Name, dom.Host)
				teamAuth = append(teamAuth, fmt.Sprintf(
					"- Traefik file-provider middleware %s@file (basic auth) for %s, which the router %s names.\n"+
						"  Traefik renders it from the Nomad Variable %s, item %s = team:<bcrypt hash>;\n"+
						"  without it the router stays disabled. Create it before running the job.",
					nomadjob.TeamAuthMiddleware(router), dom.Host, router, TraefikVariablePath, nomadjob.TeamAuthMiddleware(router)))
			}
		}
		for _, p := range svc.Ports {
			if p.IsPublished() {
				published = append(published, fmt.Sprintf("  %d (%s) -> service %s, port %s", p.Published, protocolWords(p), svc.Name, p.Name))
			}
		}
		for _, v := range svc.Volumes {
			volumes = append(volumes, fmt.Sprintf("- Host volume %q, mounted by service %s.", nomadjob.VolumeName(a.ID, v.Name), svc.Name))
		}
		if len(svc.Volumes) > 0 {
			// Without the variable, the caravana-volumes task waits for it
			// and the service never starts.
			path := nomadjob.VolumeVariablePath(a.ID, svc.Name)
			volumeVars = append(volumeVars, fmt.Sprintf(
				"- Nomad Variable %s, which the %s task of service %s reads before the service starts.\n"+
					"  Create it before running the job, e.g. nomad var put %s LIMIT=1800",
				path, nomadjob.VolumeTaskName, svc.Name, path))
		}
		if svc.Site != nil {
			// Without the variable, the caravana-site task waits for it and the service never starts.
			path := nomadjob.SiteVariablePath(a.ID, svc.Name)
			siteVars = append(siteVars, fmt.Sprintf(
				"- Nomad Variable %s, which the %s task of service %s reads before the service starts. It holds the key of the\n"+
					"  backup destination %q (RCLONE_CONFIG_SITE_* for the S3 account) and SITE_PATH, the bucket folder the site's\n"+
					"  archive is in. Caravana writes it before each register; its value is not in this file.\n"+
					"  The archive %s.tar.gz must be in that folder: it is the site this deployment serves.",
				path, nomadjob.SiteTaskName, svc.Name, svc.Site.Destination, svc.Site.Archive))
		}
		if len(svc.Secrets) > 0 {
			names := make([]string, len(svc.Secrets))
			for i, sec := range svc.Secrets {
				names[i] = sec.Name
			}
			secrets = append(secrets, fmt.Sprintf("- Nomad Variable %s with the secrets %s.",
				nomadjob.SecretsPath(a.ID, svc.Name), strings.Join(names, ", ")))
		}
		if svc.Backup != nil {
			backups = append(backups, nomadjob.BackupJobID(a.ID, svc.Name))
		}
		if svc.Scale != nil {
			scaled = append(scaled, fmt.Sprintf("%s scales between %d and %d copies (Caravana's autoscaling); count is the starting count.",
				svc.Name, svc.Scale.Min, svc.Scale.Max))
		}
	}

	if len(routes) > 0 {
		resolver := "Traefik's default certificate"
		if s.CertResolver != "" {
			resolver = fmt.Sprintf("cert resolver %q", s.CertResolver)
		}
		fmt.Fprintf(&b, "- Traefik with its Nomad provider, entrypoint %q, %s, routing:\n", s.Entrypoint, resolver)
		for _, r := range routes {
			b.WriteString(r + "\n")
		}
	}
	if len(published) > 0 {
		fmt.Fprintf(&b, "- A Nomad client with a host network %q (its address is where these fixed ports open), for:\n", mesh.PublicHostNetwork)
		for _, p := range published {
			b.WriteString(p + "\n")
		}
	}
	for _, t := range teamAuth {
		b.WriteString(t + "\n")
	}
	for _, v := range volumes {
		b.WriteString(v + "\n")
	}
	for _, v := range volumeVars {
		b.WriteString(v + "\n")
	}
	for _, v := range siteVars {
		b.WriteString(v + "\n")
	}
	for _, s := range secrets {
		b.WriteString(s + "\n")
	}
	if len(secrets) > 0 {
		b.WriteString("  Their values are not in this file: they stay in Nomad.\n")
	}
	for _, p := range pulls {
		b.WriteString(p + "\n")
	}
	names := nomadjob.OwnNames(a)
	if len(names) > 0 {
		items := make([]string, 0, len(names))
		for _, name := range slices.Sorted(maps.Keys(names)) {
			items = append(items, name+"="+names[name])
		}
		path := nomadjob.NamesVariablePath(a.ID)
		fmt.Fprintf(&b, "- Nomad Variable %s with one item per service with ports, its name = its internal registration,\n"+
			"  which the names tasks read so the services find each other by name. Without it they don't.\n"+
			"  Create it before running the job, e.g. nomad var put %s %s\n", path, path, strings.Join(items, " "))
	}
	if len(routes)+len(volumes)+len(siteVars)+len(secrets)+len(pulls)+len(published)+len(names) == 0 {
		b.WriteString("- Nothing beyond a Nomad client with Docker.\n")
	}
	if len(backups) > 0 {
		fmt.Fprintf(&b, "\nBackups run as separate Nomad jobs (%s), not part of this file.\n", strings.Join(backups, ", "))
	}
	if len(scaled) > 0 {
		b.WriteString("\n" + strings.Join(scaled, "\n") + "\n")
	}
	return b.String()
}

// protocolWords words a port's protocol: tcp when it names none.
func protocolWords(p app.Port) string {
	if p.Protocol == "" {
		return app.ProtocolTCP
	}
	return p.Protocol
}

// domainOptions words a domain's options for the header's routing list: " (path
// /api, redirects www.example.com here, team only)", or nothing for a plain
// domain.
func domainOptions(d app.Domain) string {
	var opts []string
	if d.Path != "" {
		opts = append(opts, "path "+d.Path)
	}
	if d.WWWRedirect {
		if pair := d.RedirectPair(); pair != "" {
			opts = append(opts, "redirects "+pair+" here")
		}
	}
	if d.TeamOnly {
		opts = append(opts, "team only")
	}
	if len(opts) == 0 {
		return ""
	}
	return " (" + strings.Join(opts, ", ") + ")"
}
