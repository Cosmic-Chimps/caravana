package apiclient

import "net/http"

// The API operations the client calls (the MCP tools and the remote commands):
// the ID in api/openapi.yaml, the method and the path. Nothing else of Caravana's API is reachable from here. A test
// checks each one against the contract, and the tests of its users that every
// request they make is one the contract has.
var (
	OpGetHealth             = Operation{"getHealth", http.MethodGet, "/v1/health"}
	OpGetMe                 = Operation{"getMe", http.MethodGet, "/v1/me"}
	OpListProjects          = Operation{"listProjects", http.MethodGet, "/v1/projects"}
	OpGetProject            = Operation{"getProject", http.MethodGet, "/v1/projects/{project}"}
	OpListApps              = Operation{"listApps", http.MethodGet, "/v1/apps"}
	OpGetApp                = Operation{"getApp", http.MethodGet, "/v1/apps/{id}"}
	OpListRecentDeployments = Operation{"listRecentDeployments", http.MethodGet, "/v1/deployments"}
	OpListDeployments       = Operation{"listDeployments", http.MethodGet, "/v1/apps/{id}/deployments"}
	OpGetDeployment         = Operation{"getDeployment", http.MethodGet, "/v1/apps/{id}/deployments/{deploymentId}"}
	OpListCopies            = Operation{"listCopies", http.MethodGet, "/v1/apps/{id}/copies"}
	OpGetLogs               = Operation{"getLogs", http.MethodGet, "/v1/apps/{id}/logs"}
	OpListVolumes           = Operation{"listVolumes", http.MethodGet, "/v1/apps/{id}/volumes"}
	OpListBackups           = Operation{"listBackups", http.MethodGet, "/v1/apps/{id}/backups"}
	OpListAppActions        = Operation{"listAppActions", http.MethodGet, "/v1/apps/{id}/actions"}
	OpListAttention         = Operation{"listAttention", http.MethodGet, "/v1/attention"}
	OpPreviewPromotion      = Operation{"previewPromotion", http.MethodPost, "/v1/apps/{id}/promote/preview"}
	OpExportApp             = Operation{"exportApp", http.MethodGet, "/v1/apps/{id}/jobspec"}
	OpExportDeployment      = Operation{"exportDeployment", http.MethodGet, "/v1/apps/{id}/deployments/{deploymentId}/jobspec"}
	OpGetCompose            = Operation{"getCompose", http.MethodGet, "/v1/apps/{id}/compose"}
	OpGetDeploymentCompose  = Operation{"getDeploymentCompose", http.MethodGet, "/v1/apps/{id}/deployments/{deploymentId}/compose"}
	OpListTemplates         = Operation{"listTemplates", http.MethodGet, "/v1/templates"}
	OpGetTemplate           = Operation{"getTemplate", http.MethodGet, "/v1/templates/{name}"}
	OpGetAppScan            = Operation{"getAppScan", http.MethodGet, "/v1/apps/{id}/scan"}
	OpGetServerSpace        = Operation{"getServerSpace", http.MethodGet, "/v1/servers/{name}/space"}

	OpDeployApp          = Operation{"deployApp", http.MethodPost, "/v1/apps/{id}/deployments"}
	OpDeployCompose      = Operation{"deployCompose", http.MethodPost, "/v1/apps/{id}/compose"}
	OpDeploySite         = Operation{"deploySite", http.MethodPut, "/v1/apps/{id}/site"}
	OpRedeployDeployment = Operation{"redeployDeployment", http.MethodPost, "/v1/apps/{id}/deployments/{deploymentId}/redeploy"}
	OpPromoteApp         = Operation{"promoteApp", http.MethodPost, "/v1/apps/{id}/promote"}
	OpRestartApp         = Operation{"restartApp", http.MethodPost, "/v1/apps/{id}/restart"}
	OpStopApp            = Operation{"stopApp", http.MethodPost, "/v1/apps/{id}/stop"}
	OpStartApp           = Operation{"startApp", http.MethodPost, "/v1/apps/{id}/start"}
	OpCreateBackup       = Operation{"createBackup", http.MethodPost, "/v1/apps/{id}/backups"}
)

// AllOperations lists every operation above, for the contract test.
var AllOperations = []Operation{
	OpGetHealth, OpGetMe, OpListProjects, OpGetProject, OpListApps, OpGetApp,
	OpListRecentDeployments, OpListDeployments, OpGetDeployment, OpListCopies,
	OpGetLogs, OpListVolumes, OpListBackups, OpListAppActions, OpListAttention,
	OpPreviewPromotion, OpExportApp, OpExportDeployment, OpGetCompose,
	OpGetDeploymentCompose, OpListTemplates, OpGetTemplate, OpGetAppScan, OpGetServerSpace,
	OpDeployApp, OpDeployCompose, OpDeploySite, OpRedeployDeployment, OpPromoteApp, OpRestartApp, OpStopApp,
	OpStartApp, OpCreateBackup,
}
