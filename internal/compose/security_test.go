package compose

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// The Compose attributes cap_add, cap_drop, read_only, security_opt and pids_limit become the service's
// security (feature 067).
func TestFileSecurity(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want *app.Security
	}{
		{"none", "", nil},
		{"cap_add upper case", "cap_add: [SYS_CHROOT, MKNOD]", &app.Security{CapAdd: []string{"sys_chroot", "mknod"}}},
		{"cap_add with CAP_", "cap_add: [CAP_SYS_CHROOT]", &app.Security{CapAdd: []string{"sys_chroot"}}},
		{"cap_add lower case", "cap_add: [setfcap]", &app.Security{CapAdd: []string{"setfcap"}}},
		{"cap_drop ALL", "cap_drop: [ALL]", &app.Security{CapDrop: []string{"all"}}},
		{"cap_drop names", "cap_drop: [KILL, NET_BIND_SERVICE]", &app.Security{CapDrop: []string{"kill", "net_bind_service"}}},
		{"drop all, add", "cap_drop: [ALL]\n    cap_add: [CHOWN]", &app.Security{CapAdd: []string{"chown"}, CapDrop: []string{"all"}}},
		{"read_only", "read_only: true", &app.Security{ReadOnlyRoot: true}},
		{"no-new-privileges", "security_opt: [no-new-privileges]", nil},
		{"no-new-privileges true", "security_opt: [\"no-new-privileges:true\"]", nil},
		{"no-new-privileges false", "security_opt: [\"no-new-privileges:false\"]", &app.Security{NewPrivileges: true}},
		{"pids_limit", "pids_limit: 8192", &app.Security{PidsLimit: 8192}},
		{"deploy pids", "deploy:\n      resources:\n        limits:\n          pids: 1000", &app.Security{PidsLimit: 1000}},
		{"max pids", "pids_limit: 65536", &app.Security{PidsLimit: 65536}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := "services:\n  web:\n    image: traefik/whoami:latest\n    " + tt.yaml + "\n"
			a, _, err := Translate("shop", Request{Compose: file})
			if err != nil {
				t.Fatalf("Translate: %v", err)
			}
			if got := a.Services[0].Security; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Security = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// no-new-privileges sets nothing, so it warns: an app with hardening off would otherwise drop the line silently.
func TestFileSecurityNoNewPrivilegesWarns(t *testing.T) {
	file := "services:\n  web:\n    image: traefik/whoami:latest\n    security_opt: [\"no-new-privileges:false\", no-new-privileges]\n"
	_, warnings, err := Translate("shop", Request{Compose: file})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	var got []app.Warning
	for _, w := range warnings {
		if strings.HasPrefix(w.Field, "services.web.security_opt") {
			got = append(got, w)
		}
	}
	if len(got) != 1 || got[0].Field != "services.web.security_opt[1]" || !strings.Contains(got[0].Message, "hardening off runs without it") {
		t.Errorf("warnings = %+v, want one on services.web.security_opt[1]", got)
	}
}

func TestFileSecurityRefusals(t *testing.T) {
	tests := []struct {
		name, yaml, field, text string
	}{
		{"cap_add ALL", "cap_add: [ALL]", "services.web.cap_add", "ALL"},
		{"cap_add not allowed", "cap_add: [CHOWN, SYS_ADMIN]", "services.web.cap_add[1]", "sys_chroot"},
		{"cap_add net_raw", "cap_add: [NET_RAW]", "services.web.cap_add[0]", "isn't allowed"},
		{"cap_drop unknown", "cap_drop: [SYS_ADMIN]", "services.web.cap_drop[0]", "isn't allowed"},
		{"seccomp", "security_opt: [\"seccomp=unconfined\"]", "services.web.security_opt[0]", "no-new-privileges"},
		{"apparmor", "security_opt: [\"apparmor=unconfined\", \"no-new-privileges\"]", "services.web.security_opt[0]", "AppArmor"},
		{"label", "security_opt: [\"label=disable\"]", "services.web.security_opt[0]", "isn't supported"},
		{"unlimited pids", "pids_limit: -1", "services.web.pids_limit", "65536"},
		{"too many pids", "pids_limit: 70000", "services.web.pids_limit", "65536"},
		{"privileged", "privileged: true", "services.web.privileged", "privileges"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := "services:\n  web:\n    image: traefik/whoami:latest\n    " + tt.yaml + "\n"
			_, _, err := Translate("shop", Request{Compose: file})
			fe, ok := err.(*app.FieldError)
			if !ok || fe.Field != tt.field {
				t.Fatalf("Translate = %v, want a field error on %s", err, tt.field)
			}
			if !strings.Contains(fe.Message, tt.text) {
				t.Errorf("message %q lacks %q", fe.Message, tt.text)
			}
		})
	}
}

// An overlay's security reaches the service, round-trips through JSON, survives WithoutSecretValues, and
// counts for Empty; it is refused when the file sets security too.
func TestOverlaySecurity(t *testing.T) {
	file := "services:\n  api:\n    image: traefik/whoami:latest\n  worker:\n    image: busybox:1\n"
	good := &app.Security{CapAdd: []string{"sys_chroot"}, NewPrivileges: true, PidsLimit: 8192, ReadOnlyRoot: true}
	req := Request{Compose: file, Services: map[string]Overlay{"api": {Security: good}}}

	if (Overlay{Security: good}).Empty() {
		t.Error("an overlay with security is Empty")
	}
	a, _, err := Translate("shop", req)
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if got := a.Services[0].Security; !reflect.DeepEqual(got, good) {
		t.Errorf("api security = %+v, want %+v", got, good)
	}
	if got := a.Services[1].Security; got != nil {
		t.Errorf("worker security = %+v, want none", got)
	}

	raw, err := json.Marshal(req.Services["api"])
	if err != nil {
		t.Fatal(err)
	}
	var back Overlay
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back.Security, good) {
		t.Errorf("JSON round trip = %+v (%v) of %s", back.Security, err, raw)
	}
	if kept := req.WithoutSecretValues().Services["api"].Security; !reflect.DeepEqual(kept, good) {
		t.Errorf("WithoutSecretValues security = %+v, want %+v", kept, good)
	}

	for _, tt := range []struct {
		name  string
		s     *app.Security
		field string
	}{
		{"a capability the driver refuses", &app.Security{CapAdd: []string{"sys_admin"}}, "services.api.security.capAdd[0]"},
		{"upper case", &app.Security{CapAdd: []string{"SYS_CHROOT"}}, "services.api.security.capAdd[0]"},
		{"too many processes", &app.Security{PidsLimit: 70000}, "services.api.security.pidsLimit"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := Translate("shop", Request{Compose: file, Services: map[string]Overlay{"api": {Security: tt.s}}})
			fe, ok := err.(*app.FieldError)
			if !ok || fe.Field != tt.field {
				t.Errorf("Translate = %v, want a field error on %s", err, tt.field)
			}
		})
	}

	both := "services:\n  api:\n    image: traefik/whoami:latest\n    read_only: true\n"
	_, _, err = Translate("shop", Request{Compose: both, Services: map[string]Overlay{"api": {Security: good}}})
	fe, ok := err.(*app.FieldError)
	if !ok || fe.Field != "services.api.security" {
		t.Errorf("security in the file and the overlay: Translate = %v, want a field error on services.api.security", err)
	}
}
