package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// RefusedHint is the sentence that says why a service's health check got a refused connection: in
// a bridge network the check reaches the copy's own address, so an app that listens only on
// 127.0.0.1 (a dev server) refuses it. It names the port inside the container the check uses, and
// the service when the app has more than one. The deployment's error and the Running tab both say it.
func RefusedHint(a app.App, service string) string {
	who := "The app"
	if len(a.Services) > 1 {
		who = "The service " + service
	}
	on := "on its port"
	for _, svc := range a.Services {
		if svc.Name != service {
			continue
		}
		if p, ok := svc.HealthPort(); ok && p.ContainerPort > 0 {
			on = fmt.Sprintf("on port %d", p.ContainerPort)
		}
	}
	return who + " refused connections " + on + ": it may be listening only on localhost. " +
		"Make it listen on 0.0.0.0 (HOST=0.0.0.0 for many frameworks)."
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
