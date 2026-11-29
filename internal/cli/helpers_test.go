package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

func TestMain(m *testing.M) {
	PollInterval = time.Millisecond
	m.Run()
}

// result is what one run of the CLI did.
type result struct {
	code           int
	stdout, stderr string
}

// setup is what a test gives a run besides the arguments.
type setup struct {
	env   map[string]string
	files map[string]string
	// dirs are the folders a command may be given, by the name it is given them under.
	dirs  map[string]fstest.MapFS
	stdin string
	ctx   context.Context
}

// run runs the CLI against the fake API, with its address and the sentinel
// token in the environment.
func run(t *testing.T, f *apitest.Fake, s setup, args ...string) result {
	t.Helper()
	env := map[string]string{"CARAVANA_URL": f.URL(), "CARAVANA_TOKEN": apitest.Token}
	for k, v := range s.env {
		env[k] = v
	}
	if s.ctx == nil {
		s.ctx = context.Background()
	}
	var stdout, stderr bytes.Buffer
	code := Run(s.ctx, args, Env{
		Version: "9.9.9",
		Getenv:  func(k string) string { return env[k] },
		ReadFile: func(name string) ([]byte, error) {
			if c, ok := s.files[name]; ok {
				return []byte(c), nil
			}
			return nil, fmt.Errorf("open %s: no such file or directory", name)
		},
		Stat: func(name string) (fs.FileInfo, error) {
			if c, ok := s.files[name]; ok {
				return fakeInfo{name: name, size: int64(len(c))}, nil
			}
			if _, ok := s.dirs[name]; ok {
				return fakeInfo{name: name, dir: true}, nil
			}
			return nil, fmt.Errorf("stat %s: no such file or directory", name)
		},
		DirFS:  func(name string) fs.FS { return s.dirs[name] },
		Stdin:  strings.NewReader(s.stdin),
		Stdout: &stdout,
		Stderr: &stderr,
	})
	res := result{code, stdout.String(), stderr.String()}
	for name, out := range map[string]string{"stdout": res.stdout, "stderr": res.stderr} {
		if strings.Contains(out, apitest.Token) {
			t.Errorf("%s holds the token:\n%s", name, out)
		}
	}
	return res
}

// fakeInfo is the fs.FileInfo of a file or folder the fake environment has.
type fakeInfo struct {
	name string
	size int64
	dir  bool
}

func (i fakeInfo) Name() string       { return i.name }
func (i fakeInfo) Size() int64        { return i.size }
func (i fakeInfo) Mode() fs.FileMode  { return 0o644 }
func (i fakeInfo) ModTime() time.Time { return time.Time{} }
func (i fakeInfo) IsDir() bool        { return i.dir }
func (i fakeInfo) Sys() any           { return nil }

// The answers of the fake API.
const (
	revision = "0123456789abcdef"

	// recordTwo is an app of two services, as getApp answers; it is a valid App of the contract.
	recordTwo = `{"app":{"id":"web","source":{"kind":"image"},"futureField":{"x":1},"services":[` +
		`{"name":"web","image":"ghcr.io/o/web:1","replicas":2,"ports":[{"name":"http","containerPort":8080}],` +
		`"domains":[{"host":"web.example.com","port":"http"}],"health":{"path":"/up","interval":"10s","timeout":"2s"}},` +
		`{"name":"worker","image":"ghcr.io/o/worker:1"}]},"project":"default","environment":"production","appName":"web",` +
		`"createdAt":"2026-11-01T10:00:00Z","updatedAt":"2026-11-02T10:00:00Z","revision":"` + revision + `","composeKept":false,"defined":true}`

	recordOne = `{"app":{"id":"web","source":{"kind":"image"},"services":[{"name":"web","image":"ghcr.io/o/web:1"}]},` +
		`"project":"default","environment":"production","appName":"web",` +
		`"createdAt":"2026-11-01T10:00:00Z","updatedAt":"2026-11-02T10:00:00Z","revision":"` + revision + `","composeKept":false,"defined":true}`
)

func deploymentJSON(id, appID, status string, extra string) string {
	return `{"id":"` + id + `","appId":"` + appID + `","project":"default","environment":"production","appName":"web",` +
		`"trigger":"manual","status":"` + status + `","digests":{},"warnings":[],"definitionRecorded":true,"composeKept":false,` +
		`"createdAt":"2026-11-02T10:00:00Z","updatedAt":"2026-11-02T10:05:00Z"` + extra + `}`
}

// counter counts the calls of a route.
type counter struct{ n atomic.Int32 }

func (c *counter) handler(status int, bodies ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		i := int(c.n.Add(1)) - 1
		if i >= len(bodies) {
			i = len(bodies) - 1
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, bodies[i])
	}
}

func errorJSON(code, message string) string {
	return `{"error":{"code":"` + code + `","message":"` + message + `"}}`
}

// requestsTo returns the recorded requests of a route.
func requestsTo(f *apitest.Fake, method, path string) []apitest.Recorded {
	var out []apitest.Recorded
	for _, r := range f.Requests() {
		if r.Method == method && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}
