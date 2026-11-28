package mcpserver

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
)

// The action tools send no Caravana-Origin-* header on purpose: a deploy the
// agent starts is not from CI, and an origin with only an actor would read
// "From CI: by mcp" in notifications. Caravana records it as started by the
// API, like any token's.

// addActionTools registers the tools that change things. They are offered only
// with --allow-actions; without it they don't exist, so calling one by name
// fails like any unknown tool.
func (h *handler) addActionTools(srv *mcp.Server) {
	act := func(name, description string, destructive bool) toolSpec {
		return toolSpec{name: name, description: description, action: true, destructive: destructive}
	}

	addTool(h, srv, act("redeploy_app",
		"Deploys the app again as it is stored: every image tag is resolved again, so a moving tag such as "+
			"latest picks up a new image. Changes a running app. Answers the new deployment; follow it with "+
			"wait_for_deployment. API operation deployApp with an empty body.", false),
		func(ctx context.Context, _ *mcp.CallToolRequest, in appInput) (string, error) {
			return h.answer(ctx, apiclient.Call{Op: apiclient.OpDeployApp, Params: []string{"id", in.App}})
		})

	addTool(h, srv, act("deploy_image",
		"Deploys a new image to one service of an app and keeps everything else in the stored app. Reads the "+
			"app (getApp), replaces only that service's image, and deploys it (deployApp) only if nobody "+
			"changed the app meanwhile (If-Match with the revision it read; retried once if the app changed). "+
			"`service` is needed when the app has more than one. An app deployed from a Compose file loses "+
			"its kept file (the answer's warnings say so). Changes a running app. Answers the new deployment; "+
			"follow it with wait_for_deployment.", true),
		h.deployImage)

	addTool(h, srv, act("redeploy_version",
		"Deploys a past healthy deployment of the app again (a rollback), with the images it pinned. Changes a "+
			"running app. Answers the new deployment; follow it with wait_for_deployment. API operation "+
			"redeployDeployment.", true),
		func(ctx context.Context, _ *mcp.CallToolRequest, in deploymentInput) (string, error) {
			return h.answer(ctx, apiclient.Call{Op: apiclient.OpRedeployDeployment, Params: []string{"id", in.App, "deploymentId", in.Deployment}})
		})

	addTool(h, srv, act("promote_app",
		"Promotes the app's newest healthy deployment into another environment of its project (for example "+
			"staging to production), where the same app must already exist. Previews it first "+
			"(previewPromotion), then promotes (promoteApp) only if the target is still as the preview saw "+
			"it. Changes a running app in another environment. Answers the target's new deployment; follow it "+
			"with wait_for_deployment using the target app's ID.", true),
		h.promoteApp)

	addTool(h, srv, act("restart_app",
		"Restarts the app's copies one at a time. Each copy is down while it restarts, so the app may be "+
			"unavailable for a while if it has one copy. Answers at once; the restart goes on in the "+
			"background (see list_app_actions). API operation restartApp.", true),
		func(ctx context.Context, _ *mcp.CallToolRequest, in appInput) (string, error) {
			return h.answer(ctx, apiclient.Call{Op: apiclient.OpRestartApp, Params: []string{"id", in.App}})
		})

	addTool(h, srv, act("stop_app",
		"Stops the app: it serves nothing until start_app, and deploys are refused meanwhile. Its data and "+
			"settings are kept. API operation stopApp.", true),
		func(ctx context.Context, _ *mcp.CallToolRequest, in appInput) (string, error) {
			return h.answer(ctx, apiclient.Call{Op: apiclient.OpStopApp, Params: []string{"id", in.App}})
		})

	addTool(h, srv, act("start_app",
		"Starts a stopped app again, with the same job and images it had. API operation startApp.", false),
		func(ctx context.Context, _ *mcp.CallToolRequest, in appInput) (string, error) {
			return h.answer(ctx, apiclient.Call{Op: apiclient.OpStartApp, Params: []string{"id", in.App}})
		})

	addTool(h, srv, act("back_up_now",
		"Backs up one service that has a backup policy now. A backup of a volume stops the service while it "+
			"runs and starts it again. Runs in the background; list_backups shows it. API operation "+
			"createBackup.", true),
		func(ctx context.Context, _ *mcp.CallToolRequest, in backupInput) (string, error) {
			return h.answer(ctx, apiclient.Call{Op: apiclient.OpCreateBackup, Params: []string{"id", in.App}, Body: map[string]string{"service": in.Service}})
		})
}

// promoteApp previews the promotion and promotes with the target's revision
// from the preview, so a target that changed in between is refused (412) and
// not overwritten.
func (h *handler) promoteApp(ctx context.Context, _ *mcp.CallToolRequest, in promotionInput) (string, error) {
	body := map[string]string{"to": in.To}
	r, err := h.api.Do(ctx, apiclient.Call{Op: apiclient.OpPreviewPromotion, Params: []string{"id", in.App}, Body: body})
	if err != nil {
		return "", err
	}
	var preview struct {
		TargetRevision string `json:"targetRevision"`
	}
	if err := json.Unmarshal(r.Body, &preview); err != nil || preview.TargetRevision == "" {
		return "", apiclient.BadAnswerf("Caravana's promotion preview had no targetRevision")
	}

	text, err := h.answer(ctx, apiclient.Call{Op: apiclient.OpPromoteApp, Params: []string{"id", in.App}, Body: body,
		Header: apiclient.IfMatchHeader(preview.TargetRevision)})
	if apiclient.IsAppChanged(err) {
		var te *apiclient.Error
		errors.As(err, &te)
		return "", &apiclient.Error{Code: te.Code, Status: te.Status,
			Text: te.Text + ": the target changed after the preview; call preview_promotion and promote again"}
	}
	return text, err
}

// deployImage replaces one service's image in the stored app and deploys it
// with the revision it read. If the app changed in between (412), it reads
// again and tries once more.
func (h *handler) deployImage(ctx context.Context, _ *mcp.CallToolRequest, in deployImageInput) (string, error) {
	text, err := h.deployImageOnce(ctx, in)
	if apiclient.IsAppChanged(err) {
		return h.deployImageOnce(ctx, in)
	}
	return text, err
}

func (h *handler) deployImageOnce(ctx context.Context, in deployImageInput) (string, error) {
	r, err := h.api.Do(ctx, apiclient.Call{Op: apiclient.OpGetApp, Params: []string{"id", in.App}})
	if err != nil {
		return "", err
	}
	definition, revision, err := apiclient.WithImage(r.Body, in.App, map[string]string{in.Service: in.Image})
	if err != nil {
		return "", err
	}
	return h.answer(ctx, apiclient.Call{Op: apiclient.OpDeployApp, Params: []string{"id", in.App}, Raw: definition,
		Header: apiclient.IfMatchHeader(revision)})
}
