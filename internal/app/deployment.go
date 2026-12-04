package app

// Trigger says what started a deployment.
type Trigger string

// The triggers Caravana knows: the API, a webhook, and the web console.
const (
	TriggerManual  Trigger = "manual"
	TriggerWebhook Trigger = "webhook"
	// TriggerConsole is a deploy started from the web console.
	TriggerConsole Trigger = "console"
	// TriggerSchedule is what an action's record says when a schedule started
	// it (feature 040: a schedule's run in a running copy). It is not a way to
	// start a deployment: Deployment.Trigger is still one of the three above.
	TriggerSchedule Trigger = "schedule"
	// TriggerAutoscale is what an action's record says when Caravana's
	// autoscaler made it (feature 043: a scale step). Like TriggerSchedule it
	// is not a way to start a deployment.
	TriggerAutoscale Trigger = "autoscale"
	// TriggerRestore is what a deployment records when Caravana redeployed the app after it was
	// restored from its own backup (feature 063).
	TriggerRestore Trigger = "restore"
	// TriggerUpdate is what a deployment records when Caravana redeployed a static site itself after an update
	// moved the image it serves sites with (feature 065). The history says "by Caravana".
	TriggerUpdate Trigger = "update"
	// TriggerAutoUpdate is what a deployment records when Caravana updated an app's images by itself
	// because the owner turned automatic image updates on (feature 066). It has no principal.
	TriggerAutoUpdate Trigger = "autoupdate"
)

// Deployment is one go-live event for an App. Image tags are resolved to
// digests before translation, so Nomad always sees an exact image and every
// deploy that changes something is a new, revertable job version.
//
// Status, timing and the Nomad job version belong to the deploy flow, which
// records them; they are not part of the translator's input.
type Deployment struct {
	// ID is unique per deploy. It goes into the meta of each task group the deploy
	// changes (nomadjob.MetaDeployment), which is how Nomad knows to replace that
	// group's copies; a group the deploy leaves as it was keeps the ID of the
	// deployment that last changed it. A deploy that changes nothing makes no job
	// version.
	ID string `json:"id"`
	// Trigger is TriggerManual, TriggerWebhook, TriggerConsole, TriggerRestore, TriggerUpdate or TriggerAutoUpdate.
	Trigger Trigger `json:"trigger"`
	// Digests maps each service name to its resolved image, in the form
	// "repo@sha256:<64 hex>". Exactly one entry per service.
	Digests map[string]string `json:"digests"`
	// Origin says where the deploy came from (a CI run); nil when nobody said.
	// The translator ignores it: it is recorded with the deployment only.
	Origin *Origin `json:"origin,omitempty"`
	// TokenName is the name of the API token that made the deploy (feature 021);
	// "" for a session, the webhook and a deploy that wasn't asked for. Like
	// Origin it is recorded with the deployment only.
	TokenName string `json:"tokenName,omitempty"`
	// Actor is the email of the person who made the deploy, or whose token did (feature 053);
	// "" for the webhook, a schedule, a rollout Caravana started itself and a deployment from
	// before people. Recorded with the deployment only.
	Actor string `json:"actor,omitempty"`
	// Refresh is true for a deployment made by Refresh secrets (feature 037):
	// the live version rolled out again because a value changed in a secret
	// provider. Recorded with the deployment only.
	Refresh bool `json:"refresh,omitempty"`
	// Hardened says the deploy ran the app's services with the documented default (feature 067). false for an
	// app with hardening off, and for every deployment recorded before 067, which ran with Docker's defaults.
	Hardened bool `json:"hardened,omitempty"`
}
