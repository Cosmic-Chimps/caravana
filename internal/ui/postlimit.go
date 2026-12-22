package ui

// The posts that wait for Nomad as they did before every request had a limit (75bk, 7djc): each writes
// something a limit could leave half written, or does work that takes longer than the limit, and needs words
// of its own for a Nomad that doesn't answer. Every other route that isn't a stream has the request's clock.
const waitsForWork = "changes a server or a volume, or runs a backup, a restore or a destination's test: task cd8x"

var postsNotLimited = map[string]string{
	"POST /ops/servers/{name}/labels":                  waitsForWork,
	"POST /ops/servers/{name}/move":                    waitsForWork,
	"POST /ops/servers/{name}/accept":                  waitsForWork,
	"POST /ops/servers/{name}/volumes/{volume}/delete": waitsForWork,
	"POST /apps/{id}/backups":                          waitsForWork,
	"POST /apps/{id}/backups/{backupId}/restore":       waitsForWork,
	"POST /settings/backups/test":                      waitsForWork,
}
