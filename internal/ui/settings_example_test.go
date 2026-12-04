package ui

import (
	"testing"

	"github.com/cosmic-chimps/caravana/internal/service"
)

// exampleOf names an environment the project has: the token's, else the first that isn't a preview,
// else a placeholder.
func TestExampleOf(t *testing.T) {
	projects := []service.Project{
		{ID: "shop", Environments: []service.Environment{{Name: "pr-1"}, {Name: "staging"}, {Name: "production"}}},
		{ID: "empty"},
	}
	cases := []struct {
		name string
		sc   *service.TokenScope
		want string
	}{
		{"a full token", nil, "/v1/tokens"},
		{"the token's own environment", &service.TokenScope{Project: "shop", Environment: "production", App: "web"}, "/v1/apps/shop--production--web"},
		{"the first environment that isn't a preview", &service.TokenScope{Project: "shop", App: "web"}, "/v1/apps/shop--staging--web"},
		{"a project with no environment", &service.TokenScope{Project: "empty", App: "web"}, "/v1/apps/empty--<environment>--web"},
		{"a project nobody knows", &service.TokenScope{Project: "gone", App: "web"}, "/v1/apps/gone--<environment>--web"},
		{"a project token", &service.TokenScope{Project: "shop"}, "/v1/apps?project=shop"},
		{"an environment token", &service.TokenScope{Project: "shop", Environment: "staging"}, "/v1/apps?project=shop&environment=staging"},
	}
	for _, c := range cases {
		if got := exampleOf(c.sc, projects); got != c.want {
			t.Errorf("%s: exampleOf = %q, want %q", c.name, got, c.want)
		}
	}
}
