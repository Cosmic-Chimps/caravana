package api

// The writes that wait for Nomad as they did before every request had a limit (75bk, 7djc): the twins of the
// console's (internal/ui/postlimit.go). Each writes something a limit could leave half written, or does work
// that takes longer than the limit. Every other route has the request's clock.
const (
	waitsForCredentials = "writes credentials or certificates, or points backups elsewhere: task 7vjm"
	waitsForWork        = "changes a server or a volume, or runs a backup, a restore or a destination's test: task cd8x"
)

var writesNotLimited = map[string]string{
	"POST /v1/apps/{id}/domains/{host}/team-password":             waitsForCredentials,
	"PUT /v1/projects/{project}/previews/settings":                waitsForCredentials,
	"PATCH /v1/projects/{project}":                                waitsForCredentials,
	"PUT /v1/apps/{id}/backups/{backupId}/pin":                    waitsForCredentials,
	"DELETE /v1/apps/{id}/backups/{backupId}/pin":                 waitsForCredentials,
	"POST /v1/apps/{id}/services/{service}/git-access/deploy-key": waitsForCredentials,
	"PUT /v1/apps/{id}/services/{service}/git-access/token":       waitsForCredentials,
	"DELETE /v1/apps/{id}/services/{service}/git-access":          waitsForCredentials,
	"PUT /v1/backups/destination":                                 waitsForCredentials,
	"PUT /v1/backups/destinations/{name}":                         waitsForCredentials,
	"DELETE /v1/backups/destinations/{name}":                      waitsForCredentials,
	"POST /v1/certificates/uploaded":                              waitsForCredentials,
	"DELETE /v1/certificates/uploaded/{id}":                       waitsForCredentials,
	"PUT /v1/settings/certificates/issuer":                        waitsForCredentials,
	"DELETE /v1/settings/certificates/issuer":                     waitsForCredentials,
	"PUT /v1/dns/zones/{zone}":                                    waitsForCredentials,
	"DELETE /v1/dns/zones/{zone}":                                 waitsForCredentials,
	"PUT /v1/registries/{host}":                                   waitsForCredentials,
	"DELETE /v1/registries/{host}":                                waitsForCredentials,
	"PUT /v1/secret-providers/{name}":                             waitsForCredentials,
	"DELETE /v1/secret-providers/{name}":                          waitsForCredentials,
	"POST /v1/notifications/channels":                             waitsForCredentials,
	"PATCH /v1/notifications/channels/{id}":                       waitsForCredentials,
	"DELETE /v1/notifications/channels/{id}":                      waitsForCredentials,
	"POST /v1/notifications/channels/{id}/secret":                 waitsForCredentials,
	"PUT /v1/servers/{name}/labels":                               waitsForWork,
	"POST /v1/servers/{name}/drain":                               waitsForWork,
	"DELETE /v1/servers/{name}/drain":                             waitsForWork,
	"POST /v1/volumes/{name}/deletions":                           waitsForWork,
	"POST /v1/apps/{id}/backups":                                  waitsForWork,
	"POST /v1/apps/{id}/backups/{backupId}/restore":               waitsForWork,
	"POST /v1/backups/destinations/{name}/test":                   waitsForWork,
}
