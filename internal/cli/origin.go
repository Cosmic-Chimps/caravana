package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// originFromCI builds the origin of a deploy (feature 020) from the variables
// the CI system sets, or an empty origin outside one. The first system that
// matches wins: GitHub Actions, GitLab CI, Bitbucket Pipelines.
func originFromCI(getenv func(string) string) app.Origin {
	switch {
	case getenv("GITHUB_ACTIONS") == "true":
		o := app.Origin{
			Commit:     getenv("GITHUB_SHA"),
			Ref:        getenv("GITHUB_REF_NAME"),
			Actor:      getenv("GITHUB_ACTOR"),
			Repository: getenv("GITHUB_REPOSITORY"),
		}
		if server, repo, run := getenv("GITHUB_SERVER_URL"), getenv("GITHUB_REPOSITORY"), getenv("GITHUB_RUN_ID"); server != "" && repo != "" && run != "" {
			o.Run = strings.TrimRight(server, "/") + "/" + repo + "/actions/runs/" + run
		}
		return o
	case getenv("GITLAB_CI") == "true":
		return app.Origin{
			Commit:     getenv("CI_COMMIT_SHA"),
			Ref:        getenv("CI_COMMIT_REF_NAME"),
			Actor:      getenv("GITLAB_USER_LOGIN"),
			Run:        getenv("CI_PIPELINE_URL"),
			Repository: getenv("CI_PROJECT_PATH"),
		}
	case getenv("BITBUCKET_BUILD_NUMBER") != "":
		// Bitbucket gives only a UUID for the person, so there is no actor.
		o := app.Origin{
			Commit:     getenv("BITBUCKET_COMMIT"),
			Ref:        getenv("BITBUCKET_BRANCH"),
			Repository: getenv("BITBUCKET_REPO_FULL_NAME"),
		}
		if o.Ref == "" {
			o.Ref = getenv("BITBUCKET_TAG")
		}
		if repo := getenv("BITBUCKET_REPO_FULL_NAME"); repo != "" {
			o.Run = "https://bitbucket.org/" + repo + "/pipelines/results/" + getenv("BITBUCKET_BUILD_NUMBER")
		}
		return o
	}
	return app.Origin{}
}

// originHeaders are the Caravana-Origin-* headers of a deploy, from the CI
// variables. A variable the API would refuse (a commit that isn't hexadecimal,
// a run that isn't an https address) is dropped with one line on stderr naming
// the header: a CI variable must never be the reason a deploy fails. With
// --no-origin there are none.
func (x *invocation) originHeaders(disabled bool) map[string]string {
	if disabled {
		return nil
	}
	o := originFromCI(x.Getenv).Normalized()
	for range 5 { // at most one drop per part
		err := o.Validate()
		if err == nil {
			break
		}
		var fe *app.FieldError
		if !errors.As(err, &fe) {
			return nil
		}
		fmt.Fprintf(x.Stderr, "caravana %s: not sending %s: %s\n", x.cmd.name, fe.Field, fe.Message)
		switch fe.Field {
		case app.HeaderOriginCommit:
			o.Commit = ""
		case app.HeaderOriginRef:
			o.Ref = ""
		case app.HeaderOriginActor:
			o.Actor = ""
		case app.HeaderOriginRun:
			o.Run = ""
		case app.HeaderOriginRepository:
			o.Repository = ""
		default:
			return nil
		}
	}
	h := map[string]string{}
	for name, value := range map[string]string{
		app.HeaderOriginCommit:     o.Commit,
		app.HeaderOriginRef:        o.Ref,
		app.HeaderOriginActor:      o.Actor,
		app.HeaderOriginRun:        o.Run,
		app.HeaderOriginRepository: o.Repository,
	} {
		if value != "" {
			h[name] = value
		}
	}
	return h
}

// merged returns the headers of all the maps given.
func merged(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}
