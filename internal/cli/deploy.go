package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
	"github.com/cosmic-chimps/caravana/internal/app"
)

// maxComposeBytes is the API's limit for a Compose file.
const maxComposeBytes = 524288

const defaultWait = 10 * time.Minute

// deployFlags are the flags the commands that start a deployment share.
type deployFlags struct {
	asJSON   *bool
	wait     *bool
	timeout  *time.Duration
	noOrigin *bool
}

func addDeployFlags(fs *flag.FlagSet) deployFlags {
	return deployFlags{
		asJSON:   fs.Bool("json", false, ""),
		wait:     fs.Bool("wait", false, ""),
		timeout:  fs.Duration("timeout", defaultWait, ""),
		noOrigin: fs.Bool("no-origin", false, ""),
	}
}

const deployUsage = `usage: caravana deploy <id> --image [service=]image [--image ...] [flags]
       caravana deploy <id> --compose file.yaml [--overlay overlay.json] [--name N] [flags]
       caravana deploy <id> --site file-or-folder [--domain host] [--single-page[=false]] [--destination name] [flags]

With --image, deploys new images to the app and keeps everything else in the
stored app: it reads the app, replaces the image of the service named (the
only one, when the app has one service and no name is given) and deploys,
only if nobody changed the app in between (retried once if somebody did).

With --compose, deploys the app from a Compose file ("-" reads it from standard
input), with the overlay for what Compose has no words for (domains, health
checks, secrets): a JSON file holding the "services" object of the API's
ComposeRequest.

With --site, deploys a static site that Caravana serves with Caddy, with no image
to build: one .html or .htm file, a .zip, a .tar.gz or .tgz, or a folder (packed
into a tar.gz here: files and folders only, a symbolic link is refused). The site
is kept in one of the installation's backup destinations, at most 50 MB. The app
is made if it doesn't exist; an app that exists must be a static site.

  --image [service=]image   the new image; repeat it for several services
  --compose file            deploy from this Compose file instead
  --overlay file            the overlay, with --compose
  --name N                  the app's display name, with --compose
  --site path               deploy this file or folder as a static site instead
  --domain host             with --site: the host the site is served at; added to a
                            stored site that doesn't have it yet (needs maintain)
  --single-page[=false]     with --site: every path with no file serves /index.html
                            (a single-page app); left out, a stored site keeps its choice
  --destination name        with --site: the backup destination to keep the site in
  --wait                    wait until the deployment ends; exit 0 only if it is healthy
  --timeout 10m             how long --wait waits
  --no-origin               don't send the CI run's commit, branch and link
  --json                    print the API's answer as it came (with --wait: the
                            last deployment read)

The CI run's commit, branch, actor, run and repository are sent with the deploy
when GitHub Actions, GitLab CI or Bitbucket Pipelines variables are present.

settings (from the environment): CARAVANA_URL, and CARAVANA_TOKEN or CARAVANA_TOKEN_FILE
`

func runDeploy(ctx context.Context, x *invocation, args []string) int {
	fs := newFlags("deploy")
	var images stringList
	fs.Var(&images, "image", "")
	composeFile := fs.String("compose", "", "")
	overlayFile := fs.String("overlay", "", "")
	name := fs.String("name", "", "")
	sitePath := fs.String("site", "", "")
	singlePage := fs.Bool("single-page", false, "")
	destination := fs.String("destination", "", "")
	domain := fs.String("domain", "", "")
	df := addDeployFlags(fs)
	pos, code, ok := x.parse(fs, args, 1, 1)
	if !ok {
		return code
	}
	appID := pos[0]
	singlePageGiven := false
	fs.Visit(func(f *flag.Flag) { singlePageGiven = singlePageGiven || f.Name == "single-page" })
	modes := 0
	for _, given := range []bool{len(images) > 0, *composeFile != "", *sitePath != ""} {
		if given {
			modes++
		}
	}
	switch {
	case modes > 1:
		return x.usageError("--image, --compose and --site can't be used together")
	case modes == 0:
		return x.usageError("say what to deploy: --image, --compose or --site")
	case *composeFile == "" && (*overlayFile != "" || *name != ""):
		return x.usageError("--overlay and --name go with --compose")
	case *sitePath == "" && (singlePageGiven || *destination != "" || *domain != ""):
		return x.usageError("--domain, --single-page and --destination go with --site")
	case *df.timeout <= 0:
		return x.usageError("--timeout must be longer than zero")
	}
	if err := checkApp(appID); err != nil {
		return x.fail(err)
	}
	if *destination != "" {
		if err := checkName("destination", *destination); err != nil {
			return x.fail(err)
		}
	}
	if *domain != "" && !app.ValidHost(strings.ToLower(*domain)) {
		return x.fail(apiclient.InvalidInputf("--domain: %q is not a host name", *domain))
	}
	for _, im := range images {
		if im == "" {
			return x.usageError("--image needs a value")
		}
	}

	var compose []byte
	var overlay json.RawMessage
	if *composeFile != "" {
		var err error
		if compose, err = x.readInput(*composeFile); err != nil {
			return x.usageError("%v", err)
		}
		if *overlayFile != "" {
			data, err := x.readInput(*overlayFile)
			if err != nil {
				return x.usageError("%v", err)
			}
			var obj map[string]json.RawMessage
			if json.Unmarshal(data, &obj) != nil || obj == nil {
				return x.usageError("%s: the overlay must be a JSON object, the \"services\" of a compose request", *overlayFile)
			}
			overlay = data
		}
	}
	var upload siteUpload
	if *sitePath != "" {
		var err error
		if upload, err = x.readSite(*sitePath); err != nil {
			return x.fail(err)
		}
	}
	if code, ok := x.connect(); !ok {
		return code
	}
	origin := x.originHeaders(*df.noOrigin)

	var r *apiclient.Reply
	var err error
	if *sitePath != "" {
		choices := siteChoices{destination: *destination, domain: *domain}
		if singlePageGiven {
			choices.singlePage = singlePage
		}
		r, err = x.deploySite(ctx, appID, upload, choices, origin)
	} else if *composeFile != "" {
		body := map[string]any{"compose": string(compose)}
		if overlay != nil {
			body["services"] = overlay
		}
		if *name != "" {
			body["name"] = *name
		}
		r, err = x.client.Do(ctx, apiclient.Call{Op: apiclient.OpDeployCompose, Params: []string{"id", appID}, Body: body, Header: origin})
	} else {
		r, err = x.deployImages(ctx, appID, images, origin)
	}
	if err != nil {
		return x.fail(err)
	}
	return x.afterDeploy(ctx, r, df)
}

// readInput reads a file the command is given; "-" is standard input.
func (x *invocation) readInput(path string) ([]byte, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(x.Stdin, maxComposeBytes+1))
	} else {
		data, err = x.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxComposeBytes {
		return nil, fmt.Errorf("%s is larger than %d KiB, the most the API takes", path, maxComposeBytes>>10)
	}
	return data, nil
}

// deployImages replaces the images in the stored app and deploys it with the
// revision it read. If the app changed in between (412), it reads again and
// tries once more.
func (x *invocation) deployImages(ctx context.Context, appID string, images []string, origin map[string]string) (*apiclient.Reply, error) {
	r, err := x.deployImagesOnce(ctx, appID, images, origin)
	if apiclient.IsAppChanged(err) {
		return x.deployImagesOnce(ctx, appID, images, origin)
	}
	return r, err
}

func (x *invocation) deployImagesOnce(ctx context.Context, appID string, images []string, origin map[string]string) (*apiclient.Reply, error) {
	rec, err := x.client.Do(ctx, apiclient.Call{Op: apiclient.OpGetApp, Params: []string{"id", appID}})
	if err != nil {
		return nil, err
	}
	names, err := apiclient.ServiceNames(rec.Body)
	if err != nil {
		return nil, err
	}
	byService, err := imagesByService(images, names)
	if err != nil {
		return nil, err
	}
	definition, revision, err := apiclient.WithImage(rec.Body, appID, byService)
	if err != nil {
		return nil, err
	}
	return x.client.Do(ctx, apiclient.Call{Op: apiclient.OpDeployApp, Params: []string{"id", appID}, Raw: definition,
		Header: merged(apiclient.IfMatchHeader(revision), origin)})
}

// imagesByService reads the --image values. "service=image" names the service,
// which must be one of the app's; a value without "=" is an image for the only
// service (the key ""). An image reference never holds an "=", so the two
// can't be mistaken for each other.
func imagesByService(values, services []string) (map[string]string, error) {
	out := map[string]string{}
	for _, v := range values {
		service, image := "", v
		if left, right, found := strings.Cut(v, "="); found {
			if !slices.Contains(services, left) {
				return nil, apiclient.InvalidInputf("the app has no service %q; its services are: %s", left, strings.Join(services, ", "))
			}
			service, image = left, right
		}
		if !imageRE.MatchString(image) {
			return nil, apiclient.InvalidInputf("%q is not an image reference: one value without spaces", image)
		}
		if _, dup := out[service]; dup {
			if service == "" {
				return nil, apiclient.InvalidInputf("two images without a service name: say which service each is for with service=image")
			}
			return nil, apiclient.InvalidInputf("two images for service %s", service)
		}
		out[service] = image
	}
	if _, unnamed := out[""]; unnamed && len(out) > 1 {
		return nil, apiclient.InvalidInputf("an image without a service name can't be given with others: write service=image for each")
	}
	return out, nil
}

// afterDeploy prints what a deploy, redeploy or promote answered (a
// deployment) and, with --wait, waits for it.
func (x *invocation) afterDeploy(ctx context.Context, r *apiclient.Reply, df deployFlags) int {
	var d deployment
	if err := decode(r, &d); err != nil {
		return x.fail(err)
	}
	if !*df.wait {
		if *df.asJSON {
			x.printJSON(r.Body)
		} else {
			x.printDeployment(d)
		}
		return ExitOK
	}
	if !*df.asJSON {
		x.printDeployment(d)
	}
	res, err := x.waitFor(ctx, d.AppID, d.ID, *df.timeout)
	if err != nil {
		return x.fail(err)
	}
	return x.reportWait(res, *df.asJSON)
}

const redeployUsage = `usage: caravana redeploy <id> [--version <deployment>] [flags]

Deploys the app again as it is stored: every image tag is resolved again, so a
moving tag such as latest picks up a new image. With --version, deploys a past
healthy deployment again, with the images it pinned (a rollback).

  --version ID   a past deployment's ID (what deploy and wait print, or the
                 console's history)
  --wait         wait until the deployment ends; exit 0 only if it is healthy
  --timeout 10m  how long --wait waits
  --no-origin    don't send the CI run's commit, branch and link
  --json         print the API's answer as it came (with --wait: the last
                 deployment read)

A rollback (--version) carries no origin: the API doesn't take one there.

settings (from the environment): CARAVANA_URL, and CARAVANA_TOKEN or CARAVANA_TOKEN_FILE
`

func runRedeploy(ctx context.Context, x *invocation, args []string) int {
	fs := newFlags("redeploy")
	version := fs.String("version", "", "")
	df := addDeployFlags(fs)
	pos, code, ok := x.parse(fs, args, 1, 1)
	if !ok {
		return code
	}
	if *df.timeout <= 0 {
		return x.usageError("--timeout must be longer than zero")
	}
	if err := checkApp(pos[0]); err != nil {
		return x.fail(err)
	}
	if *version != "" {
		if err := checkRef("deployment ID", *version); err != nil {
			return x.fail(err)
		}
	}
	if code, ok := x.connect(); !ok {
		return code
	}

	call := apiclient.Call{Op: apiclient.OpDeployApp, Params: []string{"id", pos[0]}, Header: x.originHeaders(*df.noOrigin)}
	if *version != "" {
		call = apiclient.Call{Op: apiclient.OpRedeployDeployment, Params: []string{"id", pos[0], "deploymentId", *version}}
	}
	r, err := x.client.Do(ctx, call)
	if err != nil {
		return x.fail(err)
	}
	return x.afterDeploy(ctx, r, df)
}

const promoteUsage = `usage: caravana promote <id> --to <environment> [flags]

Promotes the app's newest healthy deployment into another environment of its
project (for example staging to production), where the same app must already
exist. It previews the promotion first and promotes only if the target is
still as the preview saw it.

  --to E         the environment to promote into
  --wait         wait until the target's deployment ends; exit 0 only if it is healthy
  --timeout 10m  how long --wait waits
  --no-origin    don't send the CI run's commit, branch and link
  --json         print the API's answer as it came (with --wait: the last
                 deployment read)

settings (from the environment): CARAVANA_URL, and CARAVANA_TOKEN or CARAVANA_TOKEN_FILE
`

func runPromote(ctx context.Context, x *invocation, args []string) int {
	fs := newFlags("promote")
	to := fs.String("to", "", "")
	df := addDeployFlags(fs)
	pos, code, ok := x.parse(fs, args, 1, 1)
	if !ok {
		return code
	}
	switch {
	case *to == "":
		return x.usageError("--to is required: the environment to promote into")
	case *df.timeout <= 0:
		return x.usageError("--timeout must be longer than zero")
	}
	if err := firstError(checkApp(pos[0]), checkName("environment name", *to)); err != nil {
		return x.fail(err)
	}
	if code, ok := x.connect(); !ok {
		return code
	}

	body := map[string]string{"to": *to}
	pr, err := x.client.Do(ctx, apiclient.Call{Op: apiclient.OpPreviewPromotion, Params: []string{"id", pos[0]}, Body: body})
	if err != nil {
		return x.fail(err)
	}
	var preview struct {
		TargetRevision string `json:"targetRevision"`
	}
	if err := decode(pr, &preview); err != nil || preview.TargetRevision == "" {
		return x.fail(apiclient.BadAnswerf("Caravana's promotion preview had no targetRevision"))
	}
	r, err := x.client.Do(ctx, apiclient.Call{Op: apiclient.OpPromoteApp, Params: []string{"id", pos[0]}, Body: body,
		Header: merged(apiclient.IfMatchHeader(preview.TargetRevision), x.originHeaders(*df.noOrigin))})
	if apiclient.IsAppChanged(err) {
		var e *apiclient.Error
		errors.As(err, &e)
		return x.fail(&apiclient.Error{Code: e.Code, Status: e.Status,
			Text: e.Text + ": the target changed after the preview; run the promotion again"})
	}
	if err != nil {
		return x.fail(err)
	}
	return x.afterDeploy(ctx, r, df)
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
