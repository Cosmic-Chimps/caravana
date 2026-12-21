package ui

// The posts that wait for Nomad as they did before every request had a limit (75bk, 7djc): each writes
// something a limit could leave half written, or does work that takes longer than the limit, and needs words
// of its own for a Nomad that doesn't answer. Every other route that isn't a stream has the request's clock;
// a domain's Try again has it for its reads only, until 7vjm limits deploy.OrderCertificates.
const (
	waitsForCredentials = "writes credentials or certificates, or points backups elsewhere: task 7vjm"
	waitsForWork        = "changes a server or a volume, or runs a backup, a restore or a destination's test: task cd8x"
)

var postsNotLimited = map[string]string{
	"POST /domains/{host}/team-password":                       waitsForCredentials,
	"POST /projects/{project}/previews/settings":               waitsForCredentials,
	"POST /projects/{project}/backups":                         waitsForCredentials,
	"POST /apps/{id}/backups/{backupId}/pin":                   waitsForCredentials,
	"POST /apps/{id}/backups/{backupId}/unpin":                 waitsForCredentials,
	"POST /apps/{id}/services/{service}/git-access/deploy-key": waitsForCredentials,
	"POST /apps/{id}/services/{service}/git-access/token":      waitsForCredentials,
	"POST /apps/{id}/services/{service}/git-access/remove":     waitsForCredentials,
	"POST /settings/backups":                                   waitsForCredentials,
	"POST /settings/backups/default":                           waitsForCredentials,
	"POST /settings/backups/remove":                            waitsForCredentials,
	"POST /settings/certificates/upload":                       waitsForCredentials,
	"POST /settings/certificates/uploaded/{id}/remove":         waitsForCredentials,
	"POST /settings/certificates/issuer":                       waitsForCredentials,
	"POST /settings/dns":                                       waitsForCredentials,
	"POST /settings/dns/remove":                                waitsForCredentials,
	"POST /settings/registries":                                waitsForCredentials,
	"POST /settings/registries/remove":                         waitsForCredentials,
	"POST /settings/secret-providers":                          waitsForCredentials,
	"POST /settings/secret-providers/remove":                   waitsForCredentials,
	"POST /settings/notifications":                             waitsForCredentials,
	"POST /settings/notifications/{id}":                        waitsForCredentials,
	"POST /settings/notifications/{id}/secret":                 waitsForCredentials,
	"POST /settings/notifications/{id}/remove":                 waitsForCredentials,
	"POST /ops/servers/{name}/labels":                          waitsForWork,
	"POST /ops/servers/{name}/move":                            waitsForWork,
	"POST /ops/servers/{name}/accept":                          waitsForWork,
	"POST /ops/servers/{name}/volumes/{volume}/delete":         waitsForWork,
	"POST /apps/{id}/backups":                                  waitsForWork,
	"POST /apps/{id}/backups/{backupId}/restore":               waitsForWork,
	"POST /settings/backups/test":                              waitsForWork,
}
