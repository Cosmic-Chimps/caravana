package ui

import (
	"slices"

	"github.com/cosmic-chimps/caravana/internal/store"
)

// What a deployment replaced (task sg56). A deploy rolls only the services that
// changed, and one that changes nothing makes no new Nomad version, so a history
// entry says which services' copies it replaced once Nomad has accepted the job
// (store.DeploymentRecord.Replaced). Everything here is pure.

// replacedNothing says a deployment is known to have replaced no service. It is
// said only for a deployment that is running or ended healthy: for a failed one
// the words would be beside the point.
func replacedNothing(rec store.DeploymentRecord) bool {
	if rec.Status != store.StatusHealthy && rec.Status != store.StatusRunning {
		return false
	}
	replaced, known := rec.Replaced()
	return known && len(replaced) == 0
}

// replacedSentence is the one line under a history entry that says what the
// deployment replaced, or nil when there is nothing worth saying:
//
//   - it replaced nothing: "No copy was replaced: the copies already running match
//     this version. Restart restarts them." It says what the markers know: no
//     service was replaced, which is also true of a deploy that only changed a
//     number of copies (the new ones start beside those that match), so it never
//     claims nothing changed. Restart is words here: the button is in the app's
//     header;
//   - it replaced some of an app's services and not all: "Replaced the copies of
//     weblate; the copies of postgres and valkey kept running.";
//   - it replaced every service (a first deploy, or an app of one service): the
//     usual case, so nothing.
func replacedSentence(rec store.DeploymentRecord) sentence {
	if replacedNothing(rec) {
		return plainS("No copy was replaced: the copies already running match this version. Restart restarts them.")
	}
	if rec.Status != store.StatusHealthy && rec.Status != store.StatusRunning {
		return nil
	}
	replaced, known := rec.Replaced()
	if !known || len(replaced) == 0 || len(replaced) == len(rec.Markers) {
		return nil
	}
	var kept []string
	for name := range rec.Markers {
		if !slices.Contains(replaced, name) {
			kept = append(kept, name)
		}
	}
	slices.Sort(kept)
	return join(plainS("Replaced the copies of "), monoNames(replaced), plainS("; the copies of "), monoNames(kept), plainS(" kept running."))
}

// monoNames is names in mono, joined as "a", "a and b" or "a, b and c".
func monoNames(names []string) sentence {
	var out sentence
	for i, name := range names {
		switch {
		case i == 0:
		case i == len(names)-1:
			out = append(out, plain(" and "))
		default:
			out = append(out, plain(", "))
		}
		out = append(out, mono(name))
	}
	return out
}
