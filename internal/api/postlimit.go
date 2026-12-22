package api

// The writes that wait for Nomad as they did before every request had a limit (75bk, 7djc): the twins of the
// console's (internal/ui/postlimit.go). Each writes something a limit could leave half written, or does work
// that takes longer than the limit. Every other route has the request's clock.
const waitsForWork = "changes a server or a volume, or runs a backup, a restore or a destination's test: task cd8x"

var writesNotLimited = map[string]string{
	"PUT /v1/servers/{name}/labels":                 waitsForWork,
	"POST /v1/servers/{name}/drain":                 waitsForWork,
	"DELETE /v1/servers/{name}/drain":               waitsForWork,
	"POST /v1/volumes/{name}/deletions":             waitsForWork,
	"POST /v1/apps/{id}/backups":                    waitsForWork,
	"POST /v1/apps/{id}/backups/{backupId}/restore": waitsForWork,
	"POST /v1/backups/destinations/{name}/test":     waitsForWork,
}
