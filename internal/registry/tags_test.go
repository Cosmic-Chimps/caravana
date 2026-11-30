package registry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/registry/registrytest"
)

func TestTags(t *testing.T) {
	ctx := context.Background()

	t.Run("lists a repository's tags", func(t *testing.T) {
		fake := registrytest.New(t)
		fake.AddTags("library/postgres", "17", "17.2", "17.2-alpine", "latest")
		got, err := newClient(fake).Tags(ctx, mustParse(t, "postgres:17"))
		if want := []string{"17", "17.2", "17.2-alpine", "latest"}; err != nil || !slices.Equal(got, want) {
			t.Errorf("Tags() = %v, %v; want %v", got, err, want)
		}
	})

	t.Run("a tag or digest in the reference is ignored", func(t *testing.T) {
		fake := registrytest.New(t)
		fake.AddTags("acme/shop", "v1", "v2")
		got, err := newClient(fake).Tags(ctx, mustParse(t, fake.Host()+"/acme/shop:v1@"+testDigest))
		if err != nil || !slices.Equal(got, []string{"v1", "v2"}) {
			t.Errorf("Tags() = %v, %v", got, err)
		}
	})

	t.Run("a repository with no tags is an empty list", func(t *testing.T) {
		fake := registrytest.New(t)
		fake.AddTags("acme/empty")
		got, err := newClient(fake).Tags(ctx, mustParse(t, fake.Host()+"/acme/empty"))
		if err != nil || len(got) != 0 {
			t.Errorf("Tags() = %v, %v; want none", got, err)
		}
	})

	t.Run("follows the Link header's pages", func(t *testing.T) {
		fake := registrytest.New(t)
		var all []string
		for i := range 25 {
			all = append(all, fmt.Sprintf("1.%d.0", i))
		}
		fake.AddTags("acme/shop", all...)
		fake.SetTagsPageSize(10)
		got, err := newClient(fake).Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
		if err != nil || !slices.Equal(got, all) {
			t.Errorf("Tags() = %v, %v; want all 25 in order", got, err)
		}
		if n := fake.TagsRequests(); n != 3 {
			t.Errorf("tags requests = %d, want 3 pages", n)
		}
	})

	t.Run("a link to another host is not followed", func(t *testing.T) {
		fake := registrytest.New(t)
		other := registrytest.New(t) // would answer the next page, if it were asked
		other.AddTags("acme/shop", "evil")
		fake.AddTags("acme/shop", "1.0.0", "1.0.1", "1.0.2")
		fake.SetTagsPageSize(2)
		fake.SetTagsLinkBase(other.URL())
		got, err := newClient(fake).Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
		if err != nil || !slices.Equal(got, []string{"1.0.0", "1.0.1"}) {
			t.Errorf("Tags() = %v, %v; want the first page only", got, err)
		}
		if n := other.TagsRequests(); n != 0 {
			t.Errorf("the other host was asked %d times, want 0", n)
		}
	})

	t.Run("stops at 20 pages", func(t *testing.T) {
		fake := registrytest.New(t)
		var all []string
		for i := range 30 {
			all = append(all, fmt.Sprintf("t%d", i))
		}
		fake.AddTags("acme/shop", all...)
		fake.SetTagsPageSize(1)
		got, err := newClient(fake).Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
		if err != nil || !slices.Equal(got, all[:20]) {
			t.Errorf("Tags() = %d tags, %v; want the first 20", len(got), err)
		}
		if n := fake.TagsRequests(); n != 20 {
			t.Errorf("tags requests = %d, want 20", n)
		}
	})

	t.Run("asks for pages of 1000", func(t *testing.T) {
		fake := registrytest.New(t)
		var all []string
		for i := range 1500 {
			all = append(all, fmt.Sprintf("1.%d.0", i))
		}
		fake.AddTags("acme/shop", all...)
		got, err := newClient(fake).Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
		if err != nil || len(got) != 1500 || fake.TagsRequests() != 2 {
			t.Errorf("Tags() = %d tags, %v after %d requests; want 1500 in 2", len(got), err, fake.TagsRequests())
		}
	})

	t.Run("token handshake with the repository's scope, once", func(t *testing.T) {
		fake := registrytest.New(t)
		fake.RequireToken(true)
		fake.AddTags("traefik/whoami", "v1.0.0", "v1.1.0", "v1.2.0")
		fake.SetTagsPageSize(2)
		got, err := newClient(fake).Tags(ctx, mustParse(t, "traefik/whoami"))
		if err != nil || !slices.Equal(got, []string{"v1.0.0", "v1.1.0", "v1.2.0"}) {
			t.Fatalf("Tags() = %v, %v", got, err)
		}
		if scopes := fake.TokenScopes(); len(scopes) != 1 || scopes[0] != "repository:traefik/whoami:pull" {
			t.Errorf("token scopes = %q, want one pull scope", scopes)
		}
		if n := fake.TagsRequests(); n != 3 { // challenged, then two pages with the token
			t.Errorf("tags requests = %d, want 3", n)
		}
	})

	t.Run("tags that can't be tags are left out", func(t *testing.T) {
		fake := registrytest.New(t)
		fake.AddTags("acme/shop", "ok", "-bad", "has space", "fine-1")
		got, err := newClient(fake).Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
		if err != nil || !slices.Equal(got, []string{"ok", "fine-1"}) {
			t.Errorf("Tags() = %v, %v", got, err)
		}
	})
}

func TestTagsWithCredentials(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []struct {
		name   string
		bearer bool
	}{{"bearer", true}, {"basic", false}} {
		t.Run(mode.name+": stored credentials list the tags", func(t *testing.T) {
			fake := loginFake(t, mode.bearer)
			fake.AddTags("acme/shop", "v1", "v2")
			c := newClient(fake)
			var asked *[]string
			c.Credentials, asked = storedCredentials("deploy", sentinelPass)
			got, err := c.Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
			if err != nil || !slices.Equal(got, []string{"v1", "v2"}) {
				t.Fatalf("Tags() = %v, %v", got, err)
			}
			if len(*asked) != 1 || (*asked)[0] != fake.Host() {
				t.Errorf("credentials asked for %v, want the host once", *asked)
			}
		})

		t.Run(mode.name+": wrong credentials are ErrUnauthorized and keep the secret out", func(t *testing.T) {
			fake := loginFake(t, mode.bearer)
			fake.AddTags("acme/shop", "v1")
			c := newClient(fake)
			c.Credentials, _ = storedCredentials("deploy", "wrong-"+sentinelPass)
			_, err := c.Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
			if !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("Tags() error = %v, want ErrUnauthorized", err)
			}
			assertNoSecret(t, err, "deploy", "wrong-"+sentinelPass)
		})

		t.Run(mode.name+": no stored credentials say where to add them", func(t *testing.T) {
			fake := loginFake(t, mode.bearer)
			fake.AddTags("acme/shop", "v1")
			c := newClient(fake)
			c.Credentials = noCredentials
			_, err := c.Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
			if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "add credentials for "+fake.Host()) {
				t.Errorf("Tags() error = %v, want ErrNotFound naming where to add credentials", err)
			}
		})
	}
}

func TestTagsErrors(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name         string
		setup        func(fake *registrytest.Server)
		want         error
		wantRequests int
	}{
		{"unknown repository", func(f *registrytest.Server) {}, ErrNotFound, 1},
		{"429", func(f *registrytest.Server) {
			f.AddTags("acme/shop", "v1")
			f.Fail("acme/shop", "tags/list", http.StatusTooManyRequests)
		}, ErrUnavailable, 1},
		{"500 is retried twice", func(f *registrytest.Server) {
			f.AddTags("acme/shop", "v1")
			f.Fail("acme/shop", "tags/list", http.StatusInternalServerError)
		}, ErrUnavailable, 3},
		{"403", func(f *registrytest.Server) {
			f.AddTags("acme/shop", "v1")
			f.Fail("acme/shop", "tags/list", http.StatusForbidden)
		}, ErrNotFound, 1},
		{"token refused", func(f *registrytest.Server) {
			f.AddTags("acme/shop", "v1")
			f.RequireToken(true)
			f.FailToken(http.StatusUnauthorized)
		}, ErrNotFound, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := registrytest.New(t)
			tc.setup(fake)
			tags, err := newClient(fake).Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
			if !errors.Is(err, tc.want) || tags != nil {
				t.Fatalf("Tags() = %v, %v; want %v", tags, err, tc.want)
			}
			if n := fake.TagsRequests(); n != tc.wantRequests {
				t.Errorf("tags requests = %d, want %d", n, tc.wantRequests)
			}
			if strings.Contains(err.Error(), "scripted failure") || strings.Contains(err.Error(), "repository name not known") {
				t.Errorf("error %q quotes the registry's body", err)
			}
		})
	}

	t.Run("an unreadable list never quotes the body", func(t *testing.T) {
		fake := registrytest.New(t)
		fake.AddTags("acme/shop", "v1")
		c := newClient(fake)
		c.HTTP = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: readCloser("<html>BODY-SENTINEL</html>")}, nil
		})}
		_, err := c.Tags(ctx, mustParse(t, fake.Host()+"/acme/shop"))
		if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "BODY-SENTINEL") {
			t.Errorf("Tags() error = %v, want ErrUnavailable without the body", err)
		}
	})
}

func TestNextLink(t *testing.T) {
	tests := map[string]string{
		``: ``,
		`</v2/a/tags/list?last=x&n=2>; rel="next"`:           `/v2/a/tags/list?last=x&n=2`,
		`</v2/a/tags/list?last=x>; rel=next`:                 `/v2/a/tags/list?last=x`,
		`</v2/a/tags/list?last=x>; REL="Next"; title="more"`: `/v2/a/tags/list?last=x`,
		`</v2/prev>; rel="prev", </v2/next>; rel="next"`:     `/v2/next`,
		`</v2/a>; rel="last"`:                                ``,
		`https://example.com/v2/a; rel="next"`:               ``,
		`<https://elsewhere.example/v2/a>; rel="next"`:       `https://elsewhere.example/v2/a`,
		`</v2/a`: ``,
	}
	for header, want := range tests {
		if got := nextLink(header); got != want {
			t.Errorf("nextLink(%q) = %q, want %q", header, got, want)
		}
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func readCloser(s string) *bodyString { return &bodyString{Reader: strings.NewReader(s)} }

type bodyString struct{ *strings.Reader }

func (*bodyString) Close() error { return nil }
