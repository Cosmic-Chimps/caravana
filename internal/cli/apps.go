package cli

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
)

const appsUsage = `usage: caravana apps [--project P] [--environment E] [--json]

Lists the apps: ID, state, copies healthy of wanted, image and the last
deployment.

  --project P       only the apps of this project
  --environment E   only the apps in environments of this name
  --json            print the API's answer as it came

settings (from the environment): CARAVANA_URL, and CARAVANA_TOKEN or CARAVANA_TOKEN_FILE
`

type serviceView struct {
	Name     string `json:"name"`
	Image    string `json:"image"`
	Replicas int    `json:"replicas"`
	Domains  []struct {
		Host string `json:"host"`
	} `json:"domains"`
}

type appView struct {
	ID     string `json:"id"`
	Source struct {
		Kind string `json:"kind"`
	} `json:"source"`
	Services []serviceView `json:"services"`
}

func runApps(ctx context.Context, x *invocation, args []string) int {
	fs := newFlags("apps")
	asJSON := fs.Bool("json", false, "")
	project := fs.String("project", "", "")
	environment := fs.String("environment", "", "")
	if _, code, ok := x.parse(fs, args, 0, 0); !ok {
		return code
	}
	if *project != "" {
		if err := checkName("project name", *project); err != nil {
			return x.fail(err)
		}
	}
	if *environment != "" {
		if err := checkName("environment name", *environment); err != nil {
			return x.fail(err)
		}
	}
	if code, ok := x.connect(); !ok {
		return code
	}

	q := url.Values{}
	if *project != "" {
		q.Set("project", *project)
	}
	if *environment != "" {
		q.Set("environment", *environment)
	}
	r, err := x.client.Do(ctx, apiclient.Call{Op: apiclient.OpListApps, Query: q})
	if err != nil {
		return x.fail(err)
	}
	if *asJSON {
		x.printJSON(r.Body)
		return ExitOK
	}
	var list struct {
		Apps []struct {
			App       appView `json:"app"`
			Defined   bool    `json:"defined"`
			StoppedAt string  `json:"stoppedAt"`
			Status    struct {
				State         string `json:"state"`
				WantedCopies  int    `json:"wantedCopies"`
				HealthyCopies int    `json:"healthyCopies"`
			} `json:"status"`
			LastDeployment *deployment `json:"lastDeployment"`
		} `json:"apps"`
	}
	if err := decode(r, &list); err != nil {
		return x.fail(err)
	}
	if len(list.Apps) == 0 {
		x.print("No apps.\n")
		return ExitOK
	}
	w, done := x.newTable()
	fmt.Fprintln(w, "APP\tSTATE\tCOPIES\tIMAGE\tLAST DEPLOYMENT")
	for _, a := range list.Apps {
		state := a.Status.State
		switch {
		case !a.Defined:
			state = "not defined"
		case a.StoppedAt == "" && a.LastDeployment == nil:
			state = "never deployed"
		}
		last := "-"
		if d := a.LastDeployment; d != nil {
			last = d.Status + " " + clock(d.UpdatedAt)
		}
		fmt.Fprintf(w, "%s\t%s\t%d/%d\t%s\t%s\n", a.App.ID, strings.ReplaceAll(state, "_", " "),
			a.Status.HealthyCopies, a.Status.WantedCopies, imageSummary(a.App.Services), last)
	}
	done()
	return ExitOK
}

// imageSummary is the first service's image, and how many more services there are.
func imageSummary(services []serviceView) string {
	switch len(services) {
	case 0:
		return "-"
	case 1:
		return services[0].Image
	}
	return fmt.Sprintf("%s (+%d more)", services[0].Image, len(services)-1)
}

const appUsage = `usage: caravana app <id> [--json]

Shows one app: where it is, its revision and, per service, the image, copies
and domains. The ID is the app's name in project default, environment
production, else project--environment--name.

  --json   print the API's answer as it came

settings (from the environment): CARAVANA_URL, and CARAVANA_TOKEN or CARAVANA_TOKEN_FILE
`

func runApp(ctx context.Context, x *invocation, args []string) int {
	fs := newFlags("app")
	asJSON := fs.Bool("json", false, "")
	pos, code, ok := x.parse(fs, args, 1, 1)
	if !ok {
		return code
	}
	if err := checkApp(pos[0]); err != nil {
		return x.fail(err)
	}
	if code, ok := x.connect(); !ok {
		return code
	}

	r, err := x.client.Do(ctx, apiclient.Call{Op: apiclient.OpGetApp, Params: []string{"id", pos[0]}})
	if err != nil {
		return x.fail(err)
	}
	if *asJSON {
		x.printJSON(r.Body)
		return ExitOK
	}
	var rec struct {
		App         appView `json:"app"`
		Project     string  `json:"project"`
		Environment string  `json:"environment"`
		Revision    string  `json:"revision"`
		Defined     bool    `json:"defined"`
		StoppedAt   string  `json:"stoppedAt"`
		ComposeKept bool    `json:"composeKept"`
	}
	if err := decode(r, &rec); err != nil {
		return x.fail(err)
	}
	out := &strings.Builder{}
	fmt.Fprintf(out, "%s\n", pos[0])
	fmt.Fprintf(out, "  place:     project %s, environment %s\n", rec.Project, rec.Environment)
	fmt.Fprintf(out, "  revision:  %s\n", rec.Revision)
	source := rec.App.Source.Kind
	if rec.ComposeKept {
		source += ", Compose file kept"
	}
	fmt.Fprintf(out, "  source:    %s\n", source)
	if rec.StoppedAt != "" {
		fmt.Fprintf(out, "  stopped:   since %s\n", clock(rec.StoppedAt))
	}
	if !rec.Defined {
		fmt.Fprintln(out, "  not defined yet: it has no services")
	}
	for _, s := range rec.App.Services {
		copies := s.Replicas
		if copies == 0 {
			copies = 1
		}
		fmt.Fprintf(out, "  service %s\n", s.Name)
		fmt.Fprintf(out, "    image:    %s\n", s.Image)
		fmt.Fprintf(out, "    copies:   %d\n", copies)
		if len(s.Domains) > 0 {
			hosts := make([]string, len(s.Domains))
			for i, d := range s.Domains {
				hosts[i] = d.Host
			}
			fmt.Fprintf(out, "    domains:  %s\n", strings.Join(hosts, ", "))
		}
	}
	x.print(out.String())
	return ExitOK
}

const statusUsage = `usage: caravana status [--fail-on-items] [--json]

Lists what needs you now: failed or reverted deploys, copies that run out of
memory or keep restarting, failed backups and the like. Says so when nothing
does. It only reads: it exits 0 either way unless you ask otherwise.

  --fail-on-items   exit 1 when anything needs you (for scripts)
  --json            print the API's answer as it came

settings (from the environment): CARAVANA_URL, and CARAVANA_TOKEN or CARAVANA_TOKEN_FILE
`

func runStatus(ctx context.Context, x *invocation, args []string) int {
	fs := newFlags("status")
	asJSON := fs.Bool("json", false, "")
	failOnItems := fs.Bool("fail-on-items", false, "")
	if _, code, ok := x.parse(fs, args, 0, 0); !ok {
		return code
	}
	if code, ok := x.connect(); !ok {
		return code
	}

	r, err := x.client.Do(ctx, apiclient.Call{Op: apiclient.OpListAttention})
	if err != nil {
		return x.fail(err)
	}
	var att struct {
		Items []struct {
			Kind    string `json:"kind"`
			Level   string `json:"level"`
			AppID   string `json:"appId"`
			Service string `json:"service"`
			Server  string `json:"server"`
			Detail  string `json:"detail"`
			At      string `json:"at"`
		} `json:"items"`
	}
	if err := decode(r, &att); err != nil {
		return x.fail(err)
	}
	if *asJSON {
		x.printJSON(r.Body)
	} else if len(att.Items) == 0 {
		fmt.Fprintln(x.Stdout, "Nothing needs you.")
	} else {
		w, done := x.newTable()
		for _, it := range att.Items {
			where := it.AppID
			switch {
			case it.AppID != "" && it.Service != "":
				where = it.AppID + "/" + it.Service
			case it.AppID == "" && it.Server != "":
				where = "server " + it.Server
			case where == "":
				where = "-"
			}
			level := it.Level
			if level == "" {
				level = "-"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", level, strings.ReplaceAll(it.Kind, "_", " "), where, oneLine(it.Detail))
		}
		done()
	}
	if *failOnItems && len(att.Items) > 0 {
		return ExitFailed
	}
	return ExitOK
}
