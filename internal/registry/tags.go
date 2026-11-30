package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// tagsPageSize is the page size asked for (n=). Registries may answer with
	// fewer.
	tagsPageSize = 1000
	// maxTagPages bounds the pages read, so a repository with a runaway tag list
	// (or a registry that never ends its Link chain) costs at most this many
	// requests: 20 pages of 1000 tags.
	maxTagPages = 20
	// maxTagsBytes bounds one page's body.
	maxTagsBytes = 4 << 20
)

// Tags lists the tags of ref's repository: GET /v2/<repository>/tags/list,
// following the Link header's rel="next" pages (only to the registry's own
// host, at most 20 pages), with the same login flow as Resolve: a Bearer token
// scoped to the repository, Basic, and the stored credentials through
// Credentials. The order is the registry's. A repository with 20 full pages is
// cut there and the tags read are returned without an error. Errors wrap
// ErrNotFound, ErrUnauthorized or ErrUnavailable, and never quote a response
// body. ref's tag and digest are ignored.
func (c *Client) Tags(ctx context.Context, ref Reference) ([]string, error) {
	tags, err := c.tags(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: list tags: %w", ref.Registry, ref.Name, err)
	}
	return tags, nil
}

func (c *Client) tags(ctx context.Context, ref Reference) ([]string, error) {
	base, err := url.Parse(c.endpoint(ref.Registry))
	if err != nil {
		return nil, fmt.Errorf("%w: bad registry address", ErrUnavailable)
	}
	s := c.newSession(ref.Registry, ref.Repository)
	scope := "repository:" + ref.Repository + ":pull"
	next := c.endpoint(ref.Registry) + "/v2/" + ref.Repository + "/tags/list?n=" + fmt.Sprint(tagsPageSize)

	var tags []string
	authorization := ""
	for page := 0; page < maxTagPages && next != ""; page++ {
		got, link, auth, err := c.tagsPage(ctx, s, next, authorization, scope)
		if err != nil {
			return nil, err
		}
		authorization = auth
		for _, tag := range got {
			if tagRE.MatchString(tag) {
				tags = append(tags, tag)
			}
		}
		next = sameHostLink(base, next, link)
	}
	return tags, nil
}

// tagsPage reads one page, retrying network errors and 5xx as Resolve does. It
// answers the registry's login challenge, and returns the Authorization value
// that worked so the next page reuses it. link is the page's Link header.
func (c *Client) tagsPage(ctx context.Context, s *session, target, authorization, scope string) (tags []string, link, auth string, err error) {
	delays := c.retryDelays
	if delays == nil {
		delays = []time.Duration{500 * time.Millisecond, time.Second}
	}
	for attempt := 0; ; attempt++ {
		var retry bool
		tags, link, auth, retry, err = c.tagsTry(ctx, s, target, authorization, scope)
		if err == nil || !retry || attempt >= len(delays) {
			return tags, link, auth, err
		}
		select {
		case <-time.After(delays[attempt]):
		case <-ctx.Done():
			return nil, "", "", err
		}
	}
}

func (c *Client) tagsTry(ctx context.Context, s *session, target, authorization, scope string) (tags []string, link, auth string, retry bool, err error) {
	const accept = "application/json"
	resp, err := c.get(ctx, http.MethodGet, target, authorization, accept)
	if err != nil {
		return nil, "", "", retryable(err), err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		authorization, retry, err = c.authorize(ctx, s, resp, scope)
		if errors.Is(err, errLoginRequired) {
			err = notFoundOrPrivate(s.host)
		}
		if err != nil {
			return nil, "", "", retry, err
		}
		if resp, err = c.get(ctx, http.MethodGet, target, authorization, accept); err != nil {
			return nil, "", "", retryable(err), err
		}
	}
	defer resp.Body.Close()

	switch code := resp.StatusCode; {
	case code == http.StatusOK:
	case code == http.StatusUnauthorized, code == http.StatusForbidden:
		return nil, "", "", false, refused(s, code)
	case code == http.StatusNotFound:
		return nil, "", "", false, notFound(s)
	default:
		retry, err := statusError(code, "the registry")
		return nil, "", "", retry, err
	}

	var body struct {
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxTagsBytes)).Decode(&body); err != nil {
		return nil, "", "", false, fmt.Errorf("%w: the tag list is unreadable", ErrUnavailable)
	}
	return body.Tags, resp.Header.Get("Link"), authorization, false, nil
}

// sameHostLink returns the rel="next" target of a Link header, resolved against
// the page it came with, or "" when there is none or it points to another
// scheme or host than the registry's own: the login travels with the request,
// so a registry can't send it elsewhere by a link.
func sameHostLink(base *url.URL, from, header string) string {
	target := nextLink(header)
	if target == "" {
		return ""
	}
	cur, err := url.Parse(from)
	if err != nil {
		return ""
	}
	u, err := cur.Parse(target)
	if err != nil || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) {
		return ""
	}
	return u.String()
}

// nextLink reads the target of the rel="next" entry of a Link header
// (`<…>; rel="next"`), "" when there is none.
func nextLink(header string) string {
	for header != "" {
		start := strings.Index(header, "<")
		if start < 0 {
			return ""
		}
		end := strings.Index(header[start:], ">")
		if end < 0 {
			return ""
		}
		target := header[start+1 : start+end]
		rest := header[start+end+1:]
		// The entry's parameters run to the next "<", which starts the next entry.
		params, after := rest, ""
		if i := strings.Index(rest, "<"); i >= 0 {
			params, after = rest[:i], rest[i:]
		}
		for _, p := range strings.Split(params, ";") {
			key, value, ok := strings.Cut(strings.TrimSpace(p), "=")
			if ok && strings.EqualFold(strings.TrimSpace(key), "rel") &&
				strings.EqualFold(strings.Trim(strings.TrimSpace(value), `"`), "next") {
				return target
			}
		}
		header = after
	}
	return ""
}
