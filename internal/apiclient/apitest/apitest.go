// Package apitest is for the tests of the code that calls Caravana's API
// through apiclient (the MCP server and the remote commands): a fake API that
// records every request, and a check of recorded requests against
// api/openapi.yaml. Production code never imports it.
package apitest

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// Token is the token of every test: if it shows up in an answer, an error, a
// log line or a printed text, a test fails.
const Token = "cvat_s3cretSentinel0265"

// Recorded is one request the fake API received.
type Recorded struct {
	Method string
	Path   string // escaped, as sent
	Query  string
	Header http.Header
	Body   string
}

// Fake is a stand-in for Caravana's API: it answers from a table of
// "METHOD /path" and records every request.
type Fake struct {
	Srv    *httptest.Server
	mu     sync.Mutex
	routes map[string]http.HandlerFunc
	reqs   []Recorded
}

// NewFake starts a fake API, stopped when the test ends.
func NewFake(t *testing.T) *Fake {
	t.Helper()
	f := &Fake{routes: map[string]http.HandlerFunc{}}
	f.Srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Srv.Close)
	return f
}

// URL is the fake's address.
func (f *Fake) URL() string { return f.Srv.URL }

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.reqs = append(f.reqs, Recorded{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Clone(), string(body)})
	h := f.routes[r.Method+" "+r.URL.EscapedPath()]
	f.mu.Unlock()
	if h == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":{"code":"not_found","message":"no such endpoint"}}`)
		return
	}
	h(w, r)
}

// On sets the handler of a route, like "GET /v1/apps/web".
func (f *Fake) On(route string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[route] = h
}

// Reply makes a route answer with a status and a JSON body.
func (f *Fake) Reply(route string, status int, body string) {
	f.On(route, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	})
}

// Requests is every request received so far, in order.
func (f *Fake) Requests() []Recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Recorded(nil), f.reqs...)
}

// Contract is api/openapi.yaml, the contract the API's clients are generated
// from, and a way to find the operation of a request.
type Contract struct {
	Doc       *openapi3.T
	templates map[string]*regexp.Regexp
}

// LoadContract reads api/openapi.yaml.
func LoadContract(t *testing.T) *Contract {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "..")
	doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join(root, "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("load api/openapi.yaml: %v", err)
	}
	c := &Contract{Doc: doc, templates: map[string]*regexp.Regexp{}}
	// Each path template becomes a pattern: /v1/apps/{id} is /v1/apps/[^/]+.
	placeholder := regexp.MustCompile(`\\\{[^}]+\\\}`)
	for template := range doc.Paths.Map() {
		pattern := placeholder.ReplaceAllString(regexp.QuoteMeta(template), `[^/]+`)
		c.templates[template] = regexp.MustCompile("^" + pattern + "$")
	}
	return c
}

// Find returns the template and the operation for a method and a path, or ""
// and nil.
func (c *Contract) Find(method, path string) (string, *openapi3.Operation) {
	for template, re := range c.templates {
		if !re.MatchString(path) {
			continue
		}
		if op := c.Doc.Paths.Value(template).GetOperation(method); op != nil {
			return template, op
		}
	}
	return "", nil
}

// Declares says whether the operation (or its path) declares a parameter, by
// place and name.
func (c *Contract) Declares(template string, op *openapi3.Operation, in, name string) bool {
	params := slices.Concat(c.Doc.Paths.Value(template).Parameters, op.Parameters)
	return slices.ContainsFunc(params, func(p *openapi3.ParameterRef) bool {
		return p.Value != nil && p.Value.In == in && strings.EqualFold(p.Value.Name, name)
	})
}

// operationHeaders are the headers a client sets that are no parameter of an
// operation.
var operationHeaders = map[string]bool{
	"Authorization": true, "Accept": true, "User-Agent": true, "Content-Type": true,
	"Content-Length": true, "Accept-Encoding": true,
}

// CheckRequests checks each request against the contract: the operation
// exists, every query parameter and header it sends (but the usual transport
// ones) is declared, and a body is one the operation takes and matches its
// schema.
func (c *Contract) CheckRequests(t *testing.T, reqs []Recorded) {
	t.Helper()
	for _, r := range reqs {
		template, op := c.Find(r.Method, r.Path)
		if op == nil {
			t.Errorf("%s %s is not an operation of api/openapi.yaml", r.Method, r.Path)
			continue
		}
		for _, pair := range strings.Split(r.Query, "&") {
			if name, _, _ := strings.Cut(pair, "="); name != "" && !c.Declares(template, op, "query", name) {
				t.Errorf("%s sends query parameter %q, which the operation doesn't declare", op.OperationID, name)
			}
		}
		for name := range r.Header {
			if operationHeaders[name] {
				continue
			}
			if !c.Declares(template, op, "header", name) {
				t.Errorf("%s sends header %s, which the operation doesn't declare", op.OperationID, name)
			}
		}
		if r.Body != "" {
			if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "" && mediaType != "application/json" {
				checkOtherBody(t, op, mediaType)
				continue
			}
			CheckBody(t, op, r.Body)
		}
	}
}

// checkOtherBody checks a body that is not JSON (an uploaded file): the operation takes that media type.
// Its content is the file's, which the contract gives no schema to look into.
func checkOtherBody(t *testing.T, op *openapi3.Operation, mediaType string) {
	t.Helper()
	if op.RequestBody == nil || op.RequestBody.Value == nil {
		t.Errorf("%s takes no body, and a %s one was sent", op.OperationID, mediaType)
		return
	}
	if op.RequestBody.Value.Content.Get(mediaType) == nil {
		t.Errorf("%s doesn't take a %s body", op.OperationID, mediaType)
	}
}

// CheckBody checks a JSON body against the operation's request schema.
func CheckBody(t *testing.T, op *openapi3.Operation, body string) {
	t.Helper()
	if op.RequestBody == nil || op.RequestBody.Value == nil {
		t.Errorf("%s takes no body, and one was sent: %s", op.OperationID, body)
		return
	}
	media := op.RequestBody.Value.Content.Get("application/json")
	if media == nil || media.Schema == nil || media.Schema.Value == nil {
		t.Errorf("%s has no JSON body schema", op.OperationID)
		return
	}
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Errorf("%s: the body is not JSON: %v", op.OperationID, err)
		return
	}
	if err := media.Schema.Value.VisitJSON(v); err != nil {
		t.Errorf("%s: the body doesn't match the contract's schema: %v\n%s", op.OperationID, err, body)
	}
}
