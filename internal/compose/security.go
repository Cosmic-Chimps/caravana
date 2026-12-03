package compose

import (
	"fmt"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// security maps the Compose attributes cap_add, cap_drop, read_only, security_opt and pids_limit to the
// model's Security (feature 067). It returns nil when the file sets none of them. An error names the
// attribute as written, services.<name>.cap_add and so on; a name the model refuses (one the Nomad driver
// would) is refused at its index in the file's list.
//
// no-new-privileges asks for nothing: it is the default of a hardened app, and an app with hardening off
// can't ask for it per service. It still warns, so the line in an app with hardening off isn't dropped
// without a word.
func security(field string, sc types.ServiceConfig, warn func(string, string, ...any)) (*app.Security, error) {
	s := app.Security{ReadOnlyRoot: sc.ReadOnly}
	set := sc.ReadOnly

	for i, c := range sc.CapAdd {
		name := capabilityName(c)
		if name == "all" {
			return nil, app.NewFieldError(field+".cap_add", "ALL isn't allowed: a service may add audit_write, mknod, setfcap, setpcap or sys_chroot")
		}
		s.CapAdd = append(s.CapAdd, name)
		set = true
		if err := app.CheckCapability(name); err != nil {
			return nil, app.NewFieldError(fmt.Sprintf("%s.cap_add[%d]", field, i), "%s", err.Error())
		}
	}
	for i, c := range sc.CapDrop {
		name := capabilityName(c)
		s.CapDrop = append(s.CapDrop, name)
		set = true
		if name == "all" {
			continue
		}
		if err := app.CheckCapability(name); err != nil {
			return nil, app.NewFieldError(fmt.Sprintf("%s.cap_drop[%d]", field, i), "%s", err.Error())
		}
	}

	for i, opt := range sc.SecurityOpt {
		switch strings.TrimSpace(opt) {
		case "no-new-privileges", "no-new-privileges:true", "no-new-privileges=true":
			warn(fmt.Sprintf(".security_opt[%d]", i), "no-new-privileges is what a hardened app's services always run with; an app with hardening off runs without it until its owner turns hardening on")
		case "no-new-privileges:false", "no-new-privileges=false":
			s.NewPrivileges = true
			set = true
		default:
			return nil, app.NewFieldError(fmt.Sprintf("%s.security_opt[%d]", field, i),
				"%q isn't supported: only no-new-privileges (and no-new-privileges:false) is; Caravana doesn't change a container's seccomp, AppArmor or SELinux profile", opt)
		}
	}

	pids := sc.PidsLimit
	if sc.Deploy != nil && sc.Deploy.Resources.Limits != nil && sc.Deploy.Resources.Limits.Pids != 0 {
		pids = sc.Deploy.Resources.Limits.Pids
	}
	switch {
	case pids < 0:
		return nil, app.NewFieldError(field+".pids_limit", "is %d (unlimited): a service always has a process limit; ask for a larger one, up to %d", pids, app.MaxPidsLimit)
	case pids > app.MaxPidsLimit:
		return nil, app.NewFieldError(field+".pids_limit", "is %d; at most %d is allowed", pids, app.MaxPidsLimit)
	case pids > 0:
		s.PidsLimit = int(pids)
		set = true
	}

	if !set {
		return nil, nil
	}
	return &s, nil
}

// capabilityName writes a Compose capability the way the model does: lower case, without a CAP_ prefix.
// Compose files write SYS_CHROOT and CAP_SYS_CHROOT alike.
func capabilityName(c string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c)), "cap_")
}
