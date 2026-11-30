package app

// ImageUpdate is what a deployment that updated images changed (feature 066):
// the services it moved to a newer image. It is recorded beside the deployment,
// not in the app, and is nil for every other deployment.
type ImageUpdate struct {
	Services []ImageUpdateService `json:"services"`
}

// ImageUpdateService is one service an update moved.
type ImageUpdateService struct {
	Service string `json:"service"`
	// From and To are the pinned images before and after (repo@sha256:…).
	From string `json:"from"`
	To   string `json:"to"`
	// Ref is the image written in the app: the stored one when only the tag moved,
	// or the image with the newer version's tag.
	Ref string `json:"ref"`
	// Kind says what moved: "tag", "patch" or "minor".
	Kind string `json:"kind"`
	// FixesCritical and FixesHigh are the fixable critical and high findings of
	// From that To doesn't have, as the scans judged when the update was made.
	FixesCritical int `json:"fixesCritical,omitempty"`
	FixesHigh     int `json:"fixesHigh,omitempty"`
}
