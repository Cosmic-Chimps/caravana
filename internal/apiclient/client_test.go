package apiclient_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

func newClient(f *apitest.Fake) *apiclient.Client {
	return apiclient.New(apiclient.Config{URL: f.URL(), Token: apitest.Token, Version: "9.9.9", Agent: "caravana-cli"}, nil)
}

var getApp = apiclient.Call{Op: apiclient.OpGetApp, Params: []string{"id", "web"}}

// TestErrorMapping: what a caller reads for each way the API can refuse.
func TestErrorMapping(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
		code   string
	}{
		{"refusal with a field", 422, `{"error":{"code":"invalid_field","message":"no such tag","field":"services[0].image"}}`,
			"Caravana refused: invalid_field: no such tag (field services[0].image) (HTTP 422)", "invalid_field"},
		{"refusal without a field", 409, `{"error":{"code":"app_stopped","message":"The app is stopped: start it first."}}`,
			"Caravana refused: app_stopped: The app is stopped: start it first. (HTTP 409)", "app_stopped"},
		{"unauthorized", 401, `{"error":{"code":"unauthorized","message":"authentication required"}}`,
			"Caravana refused the token (401 unauthorized): check CARAVANA_TOKEN, or make a new token in Settings › API tokens", "unauthorized"},
		{"unauthorized without a body", 401, ``,
			"Caravana refused the token (401 unauthorized): check CARAVANA_TOKEN, or make a new token in Settings › API tokens", "unauthorized"},
		{"token scope", 403, `{"error":{"code":"token_scope","message":"this token can only deploy app web of project shop"}}`,
			"Caravana refused: token_scope: this token can only deploy app web of project shop (HTTP 403)", "token_scope"},
		{"no such app", 404, `{"error":{"code":"not_found","message":"no app web"}}`,
			"Caravana refused: not_found: no app web (HTTP 404)", "not_found"},
		{"route an older Caravana lacks, no JSON", 404, ``,
			"this Caravana doesn't offer getApp; it is older than this binary", "not_offered"},
		{"route an older Caravana lacks, its own JSON", 404, `{"error":{"code":"not_found","message":"no such endpoint"}}`,
			"this Caravana doesn't offer getApp; it is older than this binary", "not_offered"},
		{"proxy page", 502, `<html>Bad gateway</html>`,
			"Caravana answered HTTP 502 to getApp without an error message", "http_error"},
		{"server error with a JSON error", 500, `{"error":{"code":"internal","message":"something broke"}}`,
			"Caravana refused: internal: something broke (HTTP 500)", "internal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := apitest.NewFake(t)
			f.Reply("GET /v1/apps/web", tt.status, tt.body)
			c := newClient(f)

			check := func(err error) {
				t.Helper()
				var e *apiclient.Error
				if !errors.As(err, &e) {
					t.Fatalf("error = %v (%T), want an *apiclient.Error", err, err)
				}
				if e.Text != tt.want || e.Code != tt.code || e.Status != tt.status {
					t.Errorf("error = %+v\nwant text %q code %q status %d", e, tt.want, tt.code, tt.status)
				}
			}
			_, err := c.Do(context.Background(), getApp)
			check(err)
			// A stream call that is refused says the same.
			_, err = c.Stream(context.Background(), getApp)
			check(err)
		})
	}
}

// TestRedirectIsNotFollowed: a 3xx is an error naming the status, and the
// address it points to is never called with the token.
func TestRedirectIsNotFollowed(t *testing.T) {
	var elsewhereHits atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhereHits.Add(1)
	}))
	t.Cleanup(elsewhere.Close)

	for _, status := range []int{301, 302, 307, 308} {
		f := apitest.NewFake(t)
		f.On("GET /v1/apps/web", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL+"/steal", status)
		})
		c := newClient(f)

		for name, call := range map[string]func() error{
			"Do":     func() error { _, err := c.Do(context.Background(), getApp); return err },
			"Stream": func() error { _, err := c.Stream(context.Background(), getApp); return err },
		} {
			err := call()
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("redirect (HTTP %d)", status)) || !strings.Contains(err.Error(), "not followed") {
				t.Errorf("%s, status %d: error = %v", name, status, err)
			}
		}
	}
	if n := elsewhereHits.Load(); n != 0 {
		t.Errorf("the redirect target was called %d times", n)
	}
}

// TestUnreachable: a server that isn't there is said plainly, with the address
// and never the token.
func TestUnreachable(t *testing.T) {
	f := apitest.NewFake(t)
	c := newClient(f)
	f.Srv.Close()

	_, err := c.Do(context.Background(), getApp)
	if err == nil || !strings.HasPrefix(err.Error(), "couldn't reach Caravana at "+f.URL()+": ") {
		t.Errorf("error = %v", err)
	}
	if err != nil && strings.Contains(err.Error(), apitest.Token) {
		t.Errorf("error holds the token: %v", err)
	}
}

// TestCallTimeout: a call that gets no answer in time is an error, not a hang;
// a stream's headers have the same limit.
func TestCallTimeout(t *testing.T) {
	f := apitest.NewFake(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.On("GET /v1/apps/web", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	c := newClient(f)
	c.Timeout = 50 * time.Millisecond

	for name, call := range map[string]func() error{
		"Do":     func() error { _, err := c.Do(context.Background(), getApp); return err },
		"Stream": func() error { _, err := c.Stream(context.Background(), getApp); return err },
	} {
		err := call()
		if err == nil || !strings.HasPrefix(err.Error(), "couldn't reach Caravana at ") || !strings.Contains(err.Error(), "no answer within 50ms") {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

// TestUserAgent: the header names the program and the version, and "dev" when
// there is none.
func TestUserAgent(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 200, `{}`)
	for _, tt := range []struct {
		cfg  apiclient.Config
		want string
	}{
		{apiclient.Config{URL: f.URL(), Agent: "caravana-cli", Version: "1.2.3"}, "caravana-cli/1.2.3"},
		{apiclient.Config{URL: f.URL(), Agent: "caravana-mcp"}, "caravana-mcp/dev"},
	} {
		if _, err := apiclient.New(tt.cfg, nil).Do(context.Background(), getApp); err != nil {
			t.Fatal(err)
		}
		reqs := f.Requests()
		if got := reqs[len(reqs)-1].Header.Get("User-Agent"); got != tt.want {
			t.Errorf("User-Agent = %q, want %q", got, tt.want)
		}
	}
}

// TestStreamReadsUntilTheCallerStops: a stream is read as it comes, sends the
// event-stream Accept header, and ends with the caller's context.
func TestStreamReadsUntilTheCallerStops(t *testing.T) {
	f := apitest.NewFake(t)
	f.On("GET /v1/apps/web", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: log\ndata: one\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	c := newClient(f)
	c.Timeout = 5 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	body, err := c.Stream(ctx, getApp)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("event: log\ndata: one\n\n"))
	if _, err := io.ReadFull(body, buf); err != nil || string(buf) != "event: log\ndata: one\n\n" {
		t.Fatalf("read %q, %v", buf, err)
	}
	if got := f.Requests()[0].Header.Get("Accept"); got != "text/event-stream" {
		t.Errorf("Accept = %q", got)
	}
	cancel()
	if _, err := io.ReadAll(body); err == nil {
		t.Error("the read didn't end with the caller's context")
	}
	body.Close()
}

// TestRedact: the token echoed by a server is replaced.
func TestRedact(t *testing.T) {
	f := apitest.NewFake(t)
	c := newClient(f)
	if got := c.Redact("x " + apitest.Token + " y"); got != "x [redacted] y" {
		t.Errorf("Redact = %q", got)
	}
	f.On("GET /v1/apps/web", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(422)
		io.WriteString(w, `{"error":{"code":"invalid_field","message":"`+r.Header.Get("Authorization")+`"}}`)
	})
	_, err := c.Do(context.Background(), getApp)
	if err == nil || strings.Contains(err.Error(), apitest.Token) || !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("error = %v", err)
	}
}

// TestExpandEscapes: a value can never add a path segment.
func TestExpandEscapes(t *testing.T) {
	if got := apiclient.OpGetApp.Expand("id", "a/b?c"); got != "/v1/apps/a%2Fb%3Fc" {
		t.Errorf("Expand = %q", got)
	}
}

// A call with a file body sends it as it is with its own Content-Type, and may have a longer timeout than
// the client's.
func TestCallWithAFileBody(t *testing.T) {
	f := apitest.NewFake(t)
	var slow atomic.Bool
	f.On("PUT /v1/apps/web/site", func(w http.ResponseWriter, _ *http.Request) {
		if slow.Load() {
			time.Sleep(150 * time.Millisecond)
		}
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, `{}`)
	})
	c := newClient(f)
	c.Timeout = 50 * time.Millisecond
	data := []byte("PK\x03\x04 not really a zip")
	call := apiclient.Call{Op: apiclient.OpDeploySite, Params: []string{"id", "web"}, Bytes: data, ContentType: "application/zip",
		Header: map[string]string{"If-None-Match": "*"}}
	if _, err := c.Do(context.Background(), call); err != nil {
		t.Fatalf("upload: %v", err)
	}
	got := f.Requests()[0]
	if got.Body != string(data) || got.Header.Get("Content-Type") != "application/zip" || got.Header.Get("If-None-Match") != "*" {
		t.Errorf("request = %+v", got)
	}

	// The client's timeout cuts a slow answer; the call's own, longer one doesn't, and names its own length.
	slow.Store(true)
	_, err := c.Do(context.Background(), call)
	if err == nil || !strings.Contains(err.Error(), "no answer within 50ms") {
		t.Errorf("with the client's timeout: %v", err)
	}
	call.Timeout = 2 * time.Second
	if _, err := c.Do(context.Background(), call); err != nil {
		t.Errorf("with the call's own timeout: %v", err)
	}
	call.Timeout = 20 * time.Millisecond
	if _, err := c.Do(context.Background(), call); err == nil || !strings.Contains(err.Error(), "no answer within 20ms") {
		t.Errorf("a shorter call timeout: %v", err)
	}
}
