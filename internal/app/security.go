package app

import (
	"fmt"
	"slices"
	"strings"
)

// DefaultCapabilities are the Linux capabilities every service of a hardened app runs with (feature 067).
var DefaultCapabilities = []string{"chown", "dac_override", "fowner", "fsetid", "kill", "net_bind_service", "setgid", "setuid"}

// DockerCapabilities are Docker's default capabilities minus net_raw, which is also Nomad's default allow_caps:
// what an app with hardening off runs with, and the only capabilities a service may ask for (the docker driver
// refuses any other).
var DockerCapabilities = []string{"audit_write", "chown", "dac_override", "fowner", "fsetid", "kill", "mknod",
	"net_bind_service", "setfcap", "setgid", "setpcap", "setuid", "sys_chroot"}

const (
	// DefaultPidsLimit is the process limit of a hardened app's service that asks for none.
	DefaultPidsLimit = 4096
	// MaxPidsLimit is the most processes a service may ask to run.
	MaxPidsLimit = 65536
)

// Security is what a service asks for beyond or below the default its app runs with (feature 067). A nil
// Service.Security asks nothing; an empty one reads back the same and also means nothing.
type Security struct {
	// CapAdd lists capabilities to add to the base set. Each is one of DockerCapabilities.
	CapAdd []string `json:"capAdd,omitempty"`
	// CapDrop lists capabilities to remove from the base set: some of DockerCapabilities, or exactly ["all"].
	CapDrop []string `json:"capDrop,omitempty"`
	// NewPrivileges lets setuid binaries gain privileges (hardened apps run with no-new-privileges).
	NewPrivileges bool `json:"newPrivileges,omitzero"`
	// PidsLimit is the most processes the service may run. 0 means DefaultPidsLimit in a hardened app and
	// no limit of Caravana's otherwise.
	PidsLimit int `json:"pidsLimit,omitzero"`
	// ReadOnlyRoot mounts the container's root filesystem read-only.
	ReadOnlyRoot bool `json:"readOnlyRoot,omitzero"`
}

// baseCapabilities is the capability set a service's own lists change.
func baseCapabilities(hardened bool) []string {
	if hardened {
		return DefaultCapabilities
	}
	return DockerCapabilities
}

// Effective is the capabilities the service runs with: the base set (DefaultCapabilities for a hardened
// app, DockerCapabilities otherwise) without CapDrop, plus CapAdd, sorted. A nil Security is the base.
func (s *Security) Effective(hardened bool) []string {
	base := baseCapabilities(hardened)
	if s == nil {
		return slices.Clone(base)
	}
	var out []string
	if !slices.Contains(s.CapDrop, "all") {
		for _, c := range base {
			if !slices.Contains(s.CapDrop, c) {
				out = append(out, c)
			}
		}
	}
	for _, c := range s.CapAdd {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out
}

// Exceptions says in words what the service asks for that goes beyond the default of its app: the
// capabilities it adds, new privileges, and a process limit above DefaultPidsLimit. Lowering things (drops,
// a read-only root, a lower limit) is not an exception. Only a hardened app has any: an app with hardening
// off already runs with Docker's defaults.
func (s *Security) Exceptions(hardened bool) []string {
	if s == nil || !hardened {
		return nil
	}
	var out []string
	var adds []string
	for _, c := range s.CapAdd {
		if !slices.Contains(DefaultCapabilities, c) {
			adds = append(adds, c)
		}
	}
	slices.Sort(adds)
	if len(adds) > 0 {
		out = append(out, "adds "+strings.Join(adds, ", "))
	}
	if s.NewPrivileges {
		out = append(out, "allows new privileges")
	}
	if s.PidsLimit > DefaultPidsLimit {
		out = append(out, fmt.Sprintf("process limit %d", s.PidsLimit))
	}
	return out
}

// validateSecurity checks a service's security. field is the service's path, e.g. "services[0]".
func validateSecurity(field string, s *Security) error {
	if s == nil {
		return nil
	}
	if err := checkCapabilities(field+".security.capAdd", s.CapAdd, false); err != nil {
		return err
	}
	if err := checkCapabilities(field+".security.capDrop", s.CapDrop, true); err != nil {
		return err
	}
	for i, c := range s.CapAdd {
		if slices.Contains(s.CapDrop, c) {
			return NewFieldError(fmt.Sprintf("%s.security.capAdd[%d]", field, i), "%q is also in capDrop", c)
		}
	}
	if s.PidsLimit < 0 || s.PidsLimit > MaxPidsLimit {
		return NewFieldError(field+".security.pidsLimit", "is %d; it must be 1 to %d (leave it out for the default)", s.PidsLimit, MaxPidsLimit)
	}
	return nil
}

// checkCapabilities checks a list of capability names. field is the list's path; an error names
// field[i]. drop lists accept exactly ["all"] besides the names.
func checkCapabilities(field string, caps []string, drop bool) error {
	if drop && slices.Contains(caps, "all") && len(caps) != 1 {
		return NewFieldError(field, `"all" can't be combined with other capabilities`)
	}
	seen := map[string]bool{}
	for i, c := range caps {
		f := fmt.Sprintf("%s[%d]", field, i)
		if drop && c == "all" {
			continue
		}
		if canonical := strings.ToLower(strings.TrimPrefix(strings.ToLower(c), "cap_")); canonical != c {
			return NewFieldError(f, "%q must be written in lower case without CAP_: %q", c, canonical)
		}
		if c == "all" {
			return NewFieldError(f, `"all" can't be added`)
		}
		if err := CheckCapability(c); err != nil {
			return NewFieldError(f, "%s", err.Error())
		}
		if seen[c] {
			return NewFieldError(f, "%q is listed twice", c)
		}
		seen[c] = true
	}
	return nil
}

// CheckCapability reports why name, already in the model's form, isn't one a service may add or drop: it is
// none of DockerCapabilities, which are all the docker driver of Caravana's servers accepts.
func CheckCapability(name string) error {
	if slices.Contains(DockerCapabilities, name) {
		return nil
	}
	return fmt.Errorf("%q isn't allowed on Caravana's servers; a service may add audit_write, mknod, setfcap, setpcap or sys_chroot, and drop any of %s", name, strings.Join(DefaultCapabilities, ", "))
}
