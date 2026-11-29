// Package apiclient is the client of Caravana's public HTTP API that runs on
// the owner's machine: the one behind `caravana mcp` (feature 026.5) and the
// remote commands (`caravana deploy`, `wait`, `logs`, ...). It calls the API
// with the owner's token and nothing else: it must not import the service,
// store, deploy or Nomad packages (a test checks that).
package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// CallTimeout is how long one API call may take, from connecting to the end of
// the answer. A wait makes several calls and has its own limit.
const CallTimeout = 30 * time.Second

// UploadTimeout is how long a call that uploads a file may take (Call.Timeout): a static site
// is up to 50 MB, which a slow link needs more than CallTimeout to send.
const UploadTimeout = 10 * time.Minute

// maxAnswerBytes bounds what one API answer may hold. The largest real answer
// is a list of 500 log lines; this is far above it and keeps a misbehaving
// address from filling memory.
const maxAnswerBytes = 16 << 20

// Operation is one API operation: its ID in api/openapi.yaml, its method and
// its path with {name} placeholders. A test checks each one against the
// contract.
type Operation struct {
	ID     string
	Method string
	Path   string
}

// Expand fills the path's placeholders from pairs of name and value. Values are
// path-escaped, so an ID can never add a path segment.
func (o Operation) Expand(pairs ...string) string {
	p := o.Path
	for i := 0; i+1 < len(pairs); i += 2 {
		p = strings.ReplaceAll(p, "{"+pairs[i]+"}", url.PathEscape(pairs[i+1]))
	}
	return p
}

// Call is one request to the API.
type Call struct {
	Op     Operation
	Params []string   // name, value, name, value: the path's placeholders
	Query  url.Values // may be nil
	Body   any        // marshalled as JSON; nil for none
	Raw    []byte     // a body already in JSON; used instead of Body when set
	Header map[string]string
	// Bytes is a body that is not JSON (a file to upload), sent with ContentType; used instead of Body and Raw
	// when set.
	Bytes       []byte
	ContentType string
	// Timeout replaces the client's for this call alone when it is longer than zero.
	Timeout time.Duration
}

// Reply is what a successful (2xx) call answered.
type Reply struct {
	Status int
	Body   []byte
	Header http.Header
}

// Error is a failed call. Text is the whole message, in Caravana's words, and
// never holds the token. Code is a short name for a log (the API's error code,
// or "unreachable", "redirect", "invalid_input" and so on), and Status the HTTP
// status when there was one.
type Error struct {
	Text   string
	Code   string
	Status int
}

func (e *Error) Error() string { return e.Text }

// InvalidInputf is the Error for an input a caller got wrong before any call.
func InvalidInputf(format string, args ...any) *Error {
	return &Error{Code: "invalid_input", Text: fmt.Sprintf(format, args...)}
}

// BadAnswerf is the Error for an answer that was not what the contract says.
func BadAnswerf(format string, args ...any) *Error {
	return &Error{Code: "bad_answer", Text: fmt.Sprintf(format, args...)}
}

// Config is what the client needs.
type Config struct {
	// URL is the console's address, checked and without a trailing "/".
	URL string
	// Token is the API token. It is never logged, never put in a URL and never
	// shown in an answer.
	Token string
	// Version is the binary's version, sent in the User-Agent.
	Version string
	// Agent names the program in the User-Agent: "caravana-mcp" or
	// "caravana-cli". The header is "<agent>/<version>".
	Agent string
}

// Client calls Caravana's API with the owner's token.
type Client struct {
	baseURL   string
	token     string
	userAgent string
	http      *http.Client
	// Timeout is how long one call may take (Stream: until the headers).
	Timeout time.Duration
}

// New makes the client. It works on a copy of hc (the default client when nil)
// with redirects switched off: a redirect would send the token wherever the
// answer says, so a 3xx is reported instead.
func New(cfg Config, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{}
	}
	c := *hc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	version := cfg.Version
	if version == "" {
		version = "dev"
	}
	agent := cfg.Agent
	if agent == "" {
		agent = "caravana"
	}
	return &Client{
		baseURL:   cfg.URL,
		token:     cfg.Token,
		userAgent: agent + "/" + version,
		http:      &c,
		Timeout:   CallTimeout,
	}
}

// Redact replaces the token in s. The token is never meant to be in a
// message; this is the last line of defence if an address or a server ever
// echoes it back.
func (c *Client) Redact(s string) string {
	if c.token == "" {
		return s
	}
	return strings.ReplaceAll(s, c.token, "[redacted]")
}

// request builds the HTTP request of a call.
func (c *Client) request(ctx context.Context, cl Call, accept string) (*http.Request, error) {
	var body io.Reader
	contentType := "application/json"
	switch {
	case cl.Bytes != nil:
		body = bytes.NewReader(cl.Bytes)
		contentType = cl.ContentType
	case cl.Raw != nil:
		body = bytes.NewReader(cl.Raw)
	case cl.Body != nil:
		data, err := json.Marshal(cl.Body)
		if err != nil {
			return nil, fmt.Errorf("encode the %s request: %w", cl.Op.ID, err)
		}
		body = bytes.NewReader(data)
	}

	target := c.baseURL + cl.Op.Expand(cl.Params...)
	if len(cl.Query) > 0 {
		target += "?" + cl.Query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, cl.Op.Method, target, body)
	if err != nil {
		return nil, fmt.Errorf("build the %s request: %w", cl.Op.ID, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range cl.Header {
		req.Header.Set(k, v)
	}
	return req, nil
}

// Do makes the call. A 2xx answer is returned; everything else is an *Error
// that says what happened.
func (c *Client) Do(ctx context.Context, cl Call) (*Reply, error) {
	timeout := c.Timeout
	if cl.Timeout > 0 {
		timeout = cl.Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := c.request(ctx, cl, "application/json")
	if err != nil {
		return nil, err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.unreachable(ctx.Err(), timeout, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
	if err != nil {
		return nil, c.unreachable(ctx.Err(), timeout, err)
	}
	if len(data) > maxAnswerBytes {
		return nil, &Error{Code: "too_large", Status: resp.StatusCode,
			Text: fmt.Sprintf("Caravana's answer to %s is larger than %d MiB; not read", cl.Op.ID, maxAnswerBytes>>20)}
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return &Reply{Status: resp.StatusCode, Body: data, Header: resp.Header}, nil
	}
	return nil, c.failure(cl.Op, resp.StatusCode, data)
}

// Stream makes a call whose answer is an event stream (text/event-stream) and
// returns the body to read it from; the caller closes it. There is no limit on
// how long the stream lasts (the caller's ctx ends it), but the answer's
// headers must arrive within Timeout. A non-2xx answer is an *Error, as for Do.
func (c *Client) Stream(ctx context.Context, cl Call) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	req, err := c.request(ctx, cl, "text/event-stream")
	if err != nil {
		cancel()
		return nil, err
	}

	var late atomic.Bool
	timer := time.AfterFunc(c.Timeout, func() { late.Store(true); cancel() })
	resp, err := c.http.Do(req)
	timer.Stop()
	if err != nil {
		ctxErr := ctx.Err()
		if late.Load() {
			ctxErr = context.DeadlineExceeded
		}
		cancel()
		return nil, c.unreachable(ctxErr, c.Timeout, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer cancel()
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
		if err != nil || len(data) > maxAnswerBytes {
			data = nil // the status alone says what happened
		}
		return nil, c.failure(cl.Op, resp.StatusCode, data)
	}
	return &cancelCloser{ReadCloser: resp.Body, cancel: cancel}, nil
}

// cancelCloser closes a body and releases the request's context with it.
type cancelCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// unreachable is the error for a call that got no answer: the address is
// wrong, the host is down, TLS failed, or the call timed out. ctxErr is why the
// call's context ended, if it did, and timeout how long the call was given.
func (c *Client) unreachable(ctxErr error, timeout time.Duration, err error) error {
	switch {
	case errors.Is(ctxErr, context.DeadlineExceeded):
		return &Error{Code: "unreachable",
			Text: fmt.Sprintf("couldn't reach Caravana at %s: no answer within %s", c.baseURL, timeout)}
	case errors.Is(ctxErr, context.Canceled):
		// The caller gave up on the call; it will not read this.
		return ctxErr
	}
	// *url.Error quotes the method and the whole address; keep what went wrong.
	var uerr *url.Error
	if errors.As(err, &uerr) {
		err = uerr.Err
	}
	return &Error{Code: "unreachable",
		Text: c.Redact(fmt.Sprintf("couldn't reach Caravana at %s: %v", c.baseURL, err))}
}

// apiErrorBody is the API's error: {"error": {"code", "message", "field"}}.
type apiErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Field   string `json:"field"`
	} `json:"error"`
}

// isUnknownRoute says whether e is the answer Caravana gives to a path it has
// no route for, as opposed to "no such app" and the like.
func isUnknownRoute(e apiErrorBody) bool {
	return e.Error.Code == "not_found" && e.Error.Message == "no such endpoint"
}

// failure turns a non-2xx answer into the message the caller shows. The API's
// own refusals keep their code, message and field; the answers that have no
// JSON error (an older Caravana, a proxy in between) are described by status.
func (c *Client) failure(op Operation, status int, data []byte) *Error {
	var e apiErrorBody
	hasError := json.Unmarshal(data, &e) == nil && e.Error.Code != ""

	switch {
	case status >= 300 && status < 400:
		return &Error{Code: "redirect", Status: status, Text: fmt.Sprintf(
			"Caravana answered with a redirect (HTTP %d) and it was not followed, so the token is not sent elsewhere: check CARAVANA_URL", status)}
	case status == http.StatusUnauthorized:
		return &Error{Code: "unauthorized", Status: status, Text: "Caravana refused the token (401 unauthorized): " +
			"check CARAVANA_TOKEN, or make a new token in Settings › API tokens"}
	case status == http.StatusNotFound && (!hasError || isUnknownRoute(e)):
		// A route an older Caravana lacks. Caravana itself answers those with
		// its JSON "no such endpoint"; a proxy in between may answer without
		// a JSON error at all.
		return &Error{Code: "not_offered", Status: status, Text: fmt.Sprintf(
			"this Caravana doesn't offer %s; it is older than this binary", op.ID)}
	case hasError:
		text := fmt.Sprintf("Caravana refused: %s: %s", e.Error.Code, e.Error.Message)
		if e.Error.Field != "" {
			text += fmt.Sprintf(" (field %s)", e.Error.Field)
		}
		text += fmt.Sprintf(" (HTTP %d)", status)
		return &Error{Code: e.Error.Code, Status: status, Text: c.Redact(text)}
	}
	return &Error{Code: "http_error", Status: status, Text: fmt.Sprintf(
		"Caravana answered HTTP %d to %s without an error message", status, op.ID)}
}
