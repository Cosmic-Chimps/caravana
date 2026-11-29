package service

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// RefusedHintParts is the sentence that says why a service's health check got a refused connection:
// in a bridge network the check reaches the copy's own address, so an app that listens only on
// 127.0.0.1 (a dev server) refuses it, and so does one that is still starting. It names the port
// inside the container the check uses, and the service when the app has more than one. It is the
// one wording: the console draws the parts, the deployment's error takes RefusedHint.
func RefusedHintParts(a app.App, service string) []TextPart {
	var who []TextPart
	if len(a.Services) > 1 {
		who = []TextPart{txt("The service "), mono(service)}
	} else {
		who = []TextPart{txt("The app")}
	}
	on := []TextPart{txt(" refused connections on its port")}
	for _, svc := range a.Services {
		if svc.Name != service {
			continue
		}
		if p, ok := svc.HealthPort(); ok && p.ContainerPort > 0 {
			on = []TextPart{txt(" refused connections on port "), mono(strconv.Itoa(p.ContainerPort))}
		}
	}
	return parts(who, on,
		txt(": it may be listening only on localhost, or not listening yet. Make it listen on "), mono("0.0.0.0"),
		txt(": a flag of its start command ("), mono("vite --host"), txt(", "), mono("next dev -H 0.0.0.0"),
		txt(", "), mono("flask run --host=0.0.0.0"), txt(") or, for servers that read it, "), mono("HOST=0.0.0.0"),
		txt("."))
}

// RefusedHint is RefusedHintParts as plain text.
func RefusedHint(a app.App, service string) string {
	return plainText(RefusedHintParts(a, service))
}

// RefusedHints is the sentences for the services in refused, in the app's order of services.
func RefusedHints(a app.App, refused map[string]bool) []string {
	var out []string
	for _, svc := range a.Services {
		if refused[svc.Name] {
			out = append(out, RefusedHint(a, svc.Name))
		}
	}
	return out
}

// CutRefusedHints splits a deployment's error into what came before the hints withRefusedHints added
// and the services those hints are about, in their order, so the console can draw Nomad's words and
// Caravana's advice apart. def is the definition the deployment recorded.
func CutRefusedHints(def app.App, msg string) (string, []string) {
	var services []string
	for cut := true; cut; {
		cut = false
		for _, svc := range def.Services {
			if rest, ok := strings.CutSuffix(msg, RefusedHint(def, svc.Name)); ok {
				msg = strings.TrimRight(rest, " ")
				services = append([]string{svc.Name}, services...)
				cut = true
				break
			}
		}
	}
	return msg, services
}

// refusedCheckGap is the shortest time between two reads of a rollout's checks: Nomad's events can
// wake the rollout's reader every second, and each read asks every copy's client.
const refusedCheckGap = 10 * time.Second

// refusedWatch remembers what a rollout's health checks last said about refused connections, read
// while the rollout goes (deploy.RefusedChecks says why it can't be read after it failed).
type refusedWatch struct {
	refused map[string]bool
	last    time.Time
}

// observe reads the checks again when the last read is older than refusedCheckGap. A read that
// fails, or that sees no copy's checks, keeps what was seen before.
func (w *refusedWatch) observe(ctx context.Context, s *Service, appID string, version uint64) {
	if time.Since(w.last) < refusedCheckGap {
		return
	}
	w.last = time.Now()
	refused, read, err := s.deployer.RefusedChecks(ctx, appID, version)
	if err != nil || !read {
		return
	}
	w.refused = refused
}

// withRefusedHints adds the hints to a failed rollout's message, for the services whose checks last
// said the connection was refused. The services come from the deployment's recorded definition; a
// deployment without one gets no hint.
func (s *Service) withRefusedHints(ctx context.Context, deploymentID, msg string, refused map[string]bool) string {
	if len(refused) == 0 {
		return msg
	}
	rec, err := s.store.GetDeployment(ctx, deploymentID)
	if err != nil || rec.Definition == nil {
		return msg
	}
	hints := RefusedHints(*rec.Definition, refused)
	if len(hints) == 0 {
		return msg
	}
	msg = strings.TrimSpace(msg)
	if msg != "" && !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	return strings.TrimSpace(msg + " " + strings.Join(hints, " "))
}
