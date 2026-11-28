package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

func TestWaitFinalStates(t *testing.T) {
	tests := []struct {
		name       string
		last       string
		extra      string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"healthy", "healthy", "", 0, "deployment d1 is healthy\n", ""},
		{"failed with a reason", "failed", `,"error":"image not found:\nthe tag is gone"`, 1, "", "caravana wait: deployment d1 failed: image not found: the tag is gone\n"},
		{"reverted", "reverted", `,"error":"health checks failed"`, 1, "", "deployment d1 reverted: health checks failed"},
		{"superseded without a reason", "superseded", "", 1, "", "caravana wait: deployment d1 superseded\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := apitest.NewFake(t)
			var c counter
			f.On("GET /v1/apps/web/deployments/d1", c.handler(200,
				deploymentJSON("d1", "web", "pending", ""),
				deploymentJSON("d1", "web", "running", `,"progress":{"wanted":2,"placed":2,"healthy":1,"unhealthy":0,"canariesWanted":0,"promoted":false}`),
				deploymentJSON("d1", "web", "running", `,"progress":{"wanted":2,"placed":2,"healthy":1,"unhealthy":0,"canariesWanted":0,"promoted":false}`),
				deploymentJSON("d1", "web", tt.last, tt.extra),
			))
			res := run(t, f, setup{}, "wait", "web", "d1")
			if res.code != tt.wantCode || res.stdout != tt.wantStdout || !strings.Contains(res.stderr, tt.wantStderr) {
				t.Errorf("code %d stdout %q stderr %q\nwant %d %q %q", res.code, res.stdout, res.stderr, tt.wantCode, tt.wantStdout, tt.wantStderr)
			}
			// One progress line per change, not per read.
			progress := "deployment d1: pending\ndeployment d1: running, 1 of 2 copies healthy\n"
			if !strings.HasPrefix(res.stderr, progress) {
				t.Errorf("progress on stderr =\n%s\nwant it to start with\n%s", res.stderr, progress)
			}
			if n := c.n.Load(); n != 4 {
				t.Errorf("%d reads, want 4", n)
			}
		})
	}
}

func TestWaitTimeout(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web/deployments/d1", 200, deploymentJSON("d1", "web", "running", ""))
	res := run(t, f, setup{}, "wait", "web", "d1", "--timeout", "30ms")
	if res.code != 1 || !strings.Contains(res.stderr, "timed out after 30ms waiting for deployment d1 (status: running)") || res.stdout != "" {
		t.Errorf("timeout = %d %q %q", res.code, res.stdout, res.stderr)
	}
	// --json still prints the last deployment read.
	res = run(t, f, setup{}, "wait", "web", "d1", "--timeout", "30ms", "--json")
	if res.code != 1 || !strings.HasPrefix(res.stdout, `{"id":"d1"`) {
		t.Errorf("timeout --json = %d %q", res.code, res.stdout)
	}
}

func TestWaitJSON(t *testing.T) {
	f := apitest.NewFake(t)
	body := deploymentJSON("d1", "web", "healthy", "")
	f.Reply("GET /v1/apps/web/deployments/d1", 200, body)
	res := run(t, f, setup{}, "wait", "web", "d1", "--json")
	if res.code != 0 || res.stdout != body+"\n" {
		t.Errorf("--json = %d %q", res.code, res.stdout)
	}
}

// Without a deployment, wait takes the app's newest, which listDeployments puts first.
func TestWaitForTheNewest(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web/deployments", 200, `{"deployments":[`+deploymentJSON("d5", "web", "running", "")+`,`+deploymentJSON("d4", "web", "healthy", "")+`]}`)
	f.Reply("GET /v1/apps/web/deployments/d5", 200, deploymentJSON("d5", "web", "healthy", ""))

	res := run(t, f, setup{}, "wait", "web")
	if res.code != 0 || res.stdout != "deployment d5 is healthy\n" {
		t.Errorf("wait = %d %q %q", res.code, res.stdout, res.stderr)
	}
	if got := f.Requests()[0].Query; got != "limit=1" {
		t.Errorf("list query = %q", got)
	}

	f.Reply("GET /v1/apps/web/deployments", 200, `{"deployments":[]}`)
	if res := run(t, f, setup{}, "wait", "web"); res.code != 1 || !strings.Contains(res.stderr, "no deployments yet") {
		t.Errorf("no deployments = %d %q", res.code, res.stderr)
	}
}

func TestWaitMistakes(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web/deployments/d1", 404, errorJSON("not_found", "no deployment d1"))
	for _, args := range [][]string{{"wait"}, {"wait", "web", "d1", "d2"}, {"wait", "web", "--timeout", "-1s"}, {"wait", "web", "d 1"}} {
		if res := run(t, f, setup{}, args...); res.code != 2 {
			t.Errorf("%v = %d, want 2 (%s)", args, res.code, res.stderr)
		}
	}
	if res := run(t, f, setup{}, "wait", "web", "d1"); res.code != 1 || !strings.Contains(res.stderr, "not_found") {
		t.Errorf("a missing deployment = %d %q", res.code, res.stderr)
	}
}

// Ctrl-C during a wait ends it with 1 and says so.
func TestWaitInterrupted(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web/deployments/d1", 200, deploymentJSON("d1", "web", "running", ""))
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	res := run(t, f, setup{ctx: ctx}, "wait", "web", "d1", "--timeout", "1m")
	if res.code != 1 || !strings.Contains(res.stderr, "interrupted") {
		t.Errorf("interrupted = %d %q", res.code, res.stderr)
	}
}

func TestDeployWaits(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 200, recordOne)
	f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d9", "web", "pending", ""))
	var c counter
	f.On("GET /v1/apps/web/deployments/d9", c.handler(200,
		deploymentJSON("d9", "web", "running", ""), deploymentJSON("d9", "web", "healthy", "")))

	res := run(t, f, setup{}, "deploy", "web", "--image", "a:2", "--wait")
	if res.code != 0 || res.stdout != "deployment d9 of web: pending\ndeployment d9 is healthy\n" {
		t.Errorf("deploy --wait = %d %q %q", res.code, res.stdout, res.stderr)
	}

	// A deployment that fails is exit 1.
	f.Reply("GET /v1/apps/web/deployments/d9", 200, deploymentJSON("d9", "web", "reverted", `,"error":"unhealthy"`))
	if res := run(t, f, setup{}, "deploy", "web", "--image", "a:2", "--wait"); res.code != 1 || !strings.Contains(res.stderr, "reverted: unhealthy") {
		t.Errorf("failed deploy --wait = %d %q", res.code, res.stderr)
	}

	// With --json and --wait the output is one document: the last deployment read.
	f.Reply("GET /v1/apps/web/deployments/d9", 200, deploymentJSON("d9", "web", "healthy", ""))
	res = run(t, f, setup{}, "deploy", "web", "--image", "a:2", "--wait", "--json")
	if res.code != 0 || res.stdout != deploymentJSON("d9", "web", "healthy", "")+"\n" {
		t.Errorf("--wait --json = %d %q", res.code, res.stdout)
	}

	// A timeout that comes first.
	f.Reply("GET /v1/apps/web/deployments/d9", 200, deploymentJSON("d9", "web", "running", ""))
	if res := run(t, f, setup{}, "deploy", "web", "--image", "a:2", "--wait", "--timeout", "20ms"); res.code != 1 || !strings.Contains(res.stderr, "timed out") {
		t.Errorf("deploy --wait timeout = %d %q", res.code, res.stderr)
	}
}

// Redeploy and promote wait for the deployment they answered: promote's is the target's.
func TestRedeployAndPromoteWait(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d1", "web", "pending", ""))
	f.Reply("GET /v1/apps/web/deployments/d1", 200, deploymentJSON("d1", "web", "healthy", ""))
	f.Reply("POST /v1/apps/shop--staging--web/promote/preview", 200, previewJSON)
	f.Reply("POST /v1/apps/shop--staging--web/promote", 202, deploymentJSON("d2", "shop--production--web", "pending", ""))
	f.Reply("GET /v1/apps/shop--production--web/deployments/d2", 200, deploymentJSON("d2", "shop--production--web", "healthy", ""))

	if res := run(t, f, setup{}, "redeploy", "web", "--wait"); res.code != 0 || !strings.HasSuffix(res.stdout, "deployment d1 is healthy\n") {
		t.Errorf("redeploy --wait = %d %q %q", res.code, res.stdout, res.stderr)
	}
	res := run(t, f, setup{}, "promote", "shop--staging--web", "--to", "production", "--wait")
	if res.code != 0 || !strings.HasSuffix(res.stdout, "deployment d2 is healthy\n") {
		t.Errorf("promote --wait = %d %q %q", res.code, res.stdout, res.stderr)
	}
}
