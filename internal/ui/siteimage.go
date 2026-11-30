package ui

import (
	"strings"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The redeploy Caravana makes of a static site after an update (feature 065, the designer's ruling R6). The
// service records what it did as a warning on the deployment, for the API; the console draws it as the entry's
// note line, never with a warning mark, since nothing is wrong. A deploy of another trigger that moved a site's
// image (an upload, a rollback) keeps the warning as any warning is drawn.

// siteImageField is the field of the warning the service records when a site's image moves.
const siteImageField = "services[0].image"

// siteImageNote is the note of a deployment made by trigger update, from the service's own sentence: the names
// between backticks are drawn in mono. rest are the deployment's other warnings. For any other deployment it
// is nil and rest are all the warnings.
func siteImageNote(rec store.DeploymentRecord) (note sentence, rest []app.Warning) {
	if rec.Deployment.Trigger != app.TriggerUpdate {
		return nil, rec.Warnings
	}
	for _, w := range rec.Warnings {
		if w.Field != siteImageField || note != nil {
			rest = append(rest, w)
			continue
		}
		for i, piece := range strings.Split(w.Message, "`") {
			switch {
			case piece == "":
			case i%2 == 1:
				note = append(note, mono(piece))
			default:
				note = append(note, plain(piece))
			}
		}
	}
	return note, rest
}
