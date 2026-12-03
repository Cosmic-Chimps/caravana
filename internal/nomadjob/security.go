package nomadjob

import (
	"slices"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// helperPidsLimit is the process limit of every helper task: none of them runs more than a handful of processes.
const helperPidsLimit = 1024

// Capability sets of the helper tasks (feature 067, D6). A helper keeps only what its script needs.
var (
	// filesCapabilities are the capabilities of a helper that copies files and sets their owner and mode:
	// the volumes, site, sqlite, archive, OpenSearch, upload and download tasks.
	filesCapabilities = []string{"chown", "dac_override", "fowner", "fsetid"}
	// dumpCapabilities are the capabilities of a helper that runs in the service's own (database) image: it may
	// switch to the database's user.
	dumpCapabilities = app.DefaultCapabilities
)

// withSecurity puts the service's capabilities, new privileges, process limit and read-only root in the docker
// driver's config (feature 067). hardened says the app runs with the documented default:
//
//   - hardened: every capability is dropped and the app.DefaultCapabilities the service doesn't drop (and the
//     ones it adds) are added back; no-new-privileges unless the service allows them; pids_limit is the
//     service's or app.DefaultPidsLimit.
//   - not hardened: Docker's own defaults, unless the service asks for another capability set, a process limit
//     or a read-only root. A service that asks for nothing gets config back unchanged, so its job is too.
func withSecurity(config map[string]any, svc app.Service, hardened bool) map[string]any {
	sec := svc.Security
	if hardened {
		config["cap_drop"] = []string{"all"}
		if caps := sec.Effective(true); len(caps) > 0 {
			config["cap_add"] = caps
		}
		if sec == nil || !sec.NewPrivileges {
			config["security_opt"] = []string{"no-new-privileges"}
		}
		config["pids_limit"] = app.DefaultPidsLimit
		if sec != nil && sec.PidsLimit > 0 {
			config["pids_limit"] = sec.PidsLimit
		}
	} else if sec != nil {
		if caps := sec.Effective(false); !slices.Equal(caps, app.DockerCapabilities) {
			config["cap_drop"] = []string{"all"}
			if len(caps) > 0 {
				config["cap_add"] = caps
			}
		}
		if sec.PidsLimit > 0 {
			config["pids_limit"] = sec.PidsLimit
		}
	}
	if sec != nil && sec.ReadOnlyRoot {
		config["readonly_rootfs"] = true
	}
	return config
}

// helperSecurity gives a helper task its own minimum whatever the app's setting (feature 067, D6): every
// capability dropped but caps, no new privileges, a process limit of helperPidsLimit.
func helperSecurity(config map[string]any, caps ...string) map[string]any {
	config["cap_drop"] = []string{"all"}
	if len(caps) > 0 {
		config["cap_add"] = slices.Clone(caps)
	}
	config["security_opt"] = []string{"no-new-privileges"}
	config["pids_limit"] = helperPidsLimit
	return config
}
