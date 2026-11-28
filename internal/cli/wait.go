package cli

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
)

// finalStatuses are the deployment statuses that don't change any more.
var finalStatuses = []string{"healthy", "failed", "reverted", "superseded"}

const waitUsage = `usage: caravana wait <id> [deployment] [--timeout 10m] [--json]

Waits for a deployment to end: reads it every 5 seconds until its status is
healthy, failed, reverted or superseded, and says each change on standard
error. Without a deployment ID it waits for the app's newest one.

Exits 0 only when the deployment is healthy. It exits 1 when it failed, was
reverted or superseded, or when the timeout passed first.

  --timeout 10m   how long to wait
  --json          print the last deployment read, as the API gave it

settings (from the environment): CARAVANA_URL, and CARAVANA_TOKEN or CARAVANA_TOKEN_FILE
`

func runWait(ctx context.Context, x *invocation, args []string) int {
	fs := newFlags("wait")
	asJSON := fs.Bool("json", false, "")
	timeout := fs.Duration("timeout", defaultWait, "")
	pos, code, ok := x.parse(fs, args, 1, 2)
	if !ok {
		return code
	}
	if *timeout <= 0 {
		return x.usageError("--timeout must be longer than zero")
	}
	if err := checkApp(pos[0]); err != nil {
		return x.fail(err)
	}
	if len(pos) == 2 {
		if err := checkRef("deployment ID", pos[1]); err != nil {
			return x.fail(err)
		}
	}
	if code, ok := x.connect(); !ok {
		return code
	}

	id := ""
	if len(pos) == 2 {
		id = pos[1]
	} else {
		r, err := x.client.Do(ctx, apiclient.Call{Op: apiclient.OpListDeployments, Params: []string{"id", pos[0]},
			Query: url.Values{"limit": {"1"}}})
		if err != nil {
			return x.fail(err)
		}
		var list struct {
			Deployments []deployment `json:"deployments"`
		}
		if err := decode(r, &list); err != nil {
			return x.fail(err)
		}
		if len(list.Deployments) == 0 {
			return x.fail(fmt.Errorf("app %s has no deployments yet", pos[0]))
		}
		id = list.Deployments[0].ID
	}

	res, err := x.waitFor(ctx, pos[0], id, *timeout)
	if err != nil {
		return x.fail(err)
	}
	return x.reportWait(res, *asJSON)
}

// waitResult is what a wait ended with: the last deployment it read, as the API
// gave it, and whether the timeout ended it.
type waitResult struct {
	body     []byte
	dep      deployment
	timeout  time.Duration
	timedOut bool
}

// waitFor reads the deployment every PollInterval until its status is final,
// the timeout passes or ctx ends. A line on stderr says each change of status
// or of the copies healthy, so a long wait is not silent.
func (x *invocation) waitFor(ctx context.Context, appID, id string, timeout time.Duration) (waitResult, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	last := ""
	for {
		r, err := x.client.Do(ctx, apiclient.Call{Op: apiclient.OpGetDeployment, Params: []string{"id", appID, "deploymentId", id}})
		if err != nil {
			return waitResult{}, err
		}
		var d deployment
		if err := decode(r, &d); err != nil {
			return waitResult{}, err
		}
		res := waitResult{body: r.Body, dep: d, timeout: timeout}
		if now := d.summary(); now != last {
			fmt.Fprint(x.Stderr, x.client.Redact(fmt.Sprintf("deployment %s: %s\n", id, now)))
			last = now
		}
		if slices.Contains(finalStatuses, d.Status) {
			return res, nil
		}

		pause := time.NewTimer(PollInterval)
		select {
		case <-ctx.Done():
			pause.Stop()
			return waitResult{}, ctx.Err()
		case <-deadline.C:
			pause.Stop()
			res.timedOut = true
			return res, nil
		case <-pause.C:
		}
	}
}

// reportWait prints how a wait ended and returns the exit code: 0 only for a
// healthy deployment.
func (x *invocation) reportWait(res waitResult, asJSON bool) int {
	d := res.dep
	if asJSON {
		x.printJSON(res.body)
	}
	switch {
	case res.timedOut:
		x.errorf("timed out after %s waiting for deployment %s (status: %s)", res.timeout, d.ID, d.summary())
		return ExitFailed
	case d.Status == "healthy":
		if !asJSON {
			x.print(fmt.Sprintf("deployment %s is healthy\n", d.ID))
		}
		return ExitOK
	}
	reason := ""
	if d.Error != "" {
		reason = ": " + oneLine(d.Error)
	}
	x.errorf("deployment %s %s%s", d.ID, d.Status, reason)
	return ExitFailed
}
