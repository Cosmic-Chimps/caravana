package app

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestValidateSecurity(t *testing.T) {
	tests := []struct {
		name      string
		security  *Security
		wantField string
	}{
		{"nil", nil, ""},
		{"empty", &Security{}, ""},
		{"add the five", &Security{CapAdd: []string{"audit_write", "mknod", "setfcap", "setpcap", "sys_chroot"}}, ""},
		{"add a default one", &Security{CapAdd: []string{"chown"}}, ""},
		{"drop all", &Security{CapDrop: []string{"all"}}, ""},
		{"drop all, add one", &Security{CapDrop: []string{"all"}, CapAdd: []string{"chown"}}, ""},
		{"drop some", &Security{CapDrop: []string{"kill", "setuid"}}, ""},
		{"limits ok", &Security{PidsLimit: MaxPidsLimit, NewPrivileges: true, ReadOnlyRoot: true}, ""},
		{"add upper case", &Security{CapAdd: []string{"chown", "SYS_CHROOT"}}, "services[1].security.capAdd[1]"},
		{"add with CAP_", &Security{CapAdd: []string{"cap_sys_chroot"}}, "services[1].security.capAdd[0]"},
		{"add not allowed", &Security{CapAdd: []string{"sys_admin"}}, "services[1].security.capAdd[0]"},
		{"add net_raw", &Security{CapAdd: []string{"net_raw"}}, "services[1].security.capAdd[0]"},
		{"add all", &Security{CapAdd: []string{"all"}}, "services[1].security.capAdd[0]"},
		{"add twice", &Security{CapAdd: []string{"mknod", "mknod"}}, "services[1].security.capAdd[1]"},
		{"drop not allowed", &Security{CapDrop: []string{"sys_admin"}}, "services[1].security.capDrop[0]"},
		{"drop upper case", &Security{CapDrop: []string{"KILL"}}, "services[1].security.capDrop[0]"},
		{"drop all and more", &Security{CapDrop: []string{"all", "kill"}}, "services[1].security.capDrop"},
		{"drop twice", &Security{CapDrop: []string{"kill", "kill"}}, "services[1].security.capDrop[1]"},
		{"in both lists", &Security{CapAdd: []string{"mknod"}, CapDrop: []string{"mknod"}}, "services[1].security.capAdd[0]"},
		{"pids negative", &Security{PidsLimit: -1}, "services[1].security.pidsLimit"},
		{"pids too many", &Security{PidsLimit: MaxPidsLimit + 1}, "services[1].security.pidsLimit"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := validApp()
			a.Services[1].Security = tc.security
			err := ValidateApp(a)
			if tc.wantField == "" {
				if err != nil {
					t.Fatalf("ValidateApp() = %v, want nil", err)
				}
				return
			}
			var fe *FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("ValidateApp() = %v, want a *FieldError for %q", err, tc.wantField)
			}
			if fe.Field != tc.wantField {
				t.Errorf("Field = %q, want %q (error: %v)", fe.Field, tc.wantField, err)
			}
		})
	}
}

func TestSecurityNotAllowedMessageNamesTheFive(t *testing.T) {
	a := validApp()
	a.Services[0].Security = &Security{CapAdd: []string{"sys_admin"}}
	err := ValidateApp(a)
	if err == nil || !strings.Contains(err.Error(), "sys_chroot") {
		t.Fatalf("error = %v, want one naming the allowed capabilities", err)
	}
	a.Services[0].Security = &Security{CapAdd: []string{"SYS_CHROOT"}}
	if err := ValidateApp(a); err == nil || !strings.Contains(err.Error(), `"sys_chroot"`) {
		t.Fatalf("error = %v, want one saying to write sys_chroot", err)
	}
}

func TestSecurityEffective(t *testing.T) {
	tests := []struct {
		name     string
		security *Security
		hardened bool
		want     []string
	}{
		{"nil hardened", nil, true, DefaultCapabilities},
		{"nil docker", nil, false, DockerCapabilities},
		{"empty hardened", &Security{}, true, DefaultCapabilities},
		{"add one", &Security{CapAdd: []string{"sys_chroot"}}, true, append(slices.Clone(DefaultCapabilities), "sys_chroot")},
		{"add one already there", &Security{CapAdd: []string{"chown"}}, true, DefaultCapabilities},
		{"drop two", &Security{CapDrop: []string{"kill", "setuid"}}, true, []string{"chown", "dac_override", "fowner", "fsetid", "net_bind_service", "setgid"}},
		{"drop all", &Security{CapDrop: []string{"all"}}, true, nil},
		{"drop all add two", &Security{CapDrop: []string{"all"}, CapAdd: []string{"setuid", "chown"}}, true, []string{"chown", "setuid"}},
		{"docker drop one", &Security{CapDrop: []string{"mknod"}}, false, slices.DeleteFunc(slices.Clone(DockerCapabilities), func(c string) bool { return c == "mknod" })},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.security.Effective(tc.hardened)
			want := slices.Clone(tc.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("Effective(%v) = %v, want %v", tc.hardened, got, want)
			}
		})
	}
	// The base sets are not changed by asking for a result.
	s := &Security{CapAdd: []string{"mknod"}}
	_ = s.Effective(true)
	if slices.Contains(DefaultCapabilities, "mknod") {
		t.Error("Effective changed DefaultCapabilities")
	}
}

func TestSecurityExceptions(t *testing.T) {
	tests := []struct {
		name     string
		security *Security
		hardened bool
		want     []string
	}{
		{"nil", nil, true, nil},
		{"empty", &Security{}, true, nil},
		{"lowering is not an exception", &Security{CapDrop: []string{"all"}, ReadOnlyRoot: true, PidsLimit: 100}, true, nil},
		{"limit at the default", &Security{PidsLimit: DefaultPidsLimit}, true, nil},
		{"add in the default", &Security{CapAdd: []string{"kill"}}, true, nil},
		{"add one", &Security{CapAdd: []string{"sys_chroot"}}, true, []string{"adds sys_chroot"}},
		{"add two sorted", &Security{CapAdd: []string{"sys_chroot", "mknod"}}, true, []string{"adds mknod, sys_chroot"}},
		{"all three", &Security{CapAdd: []string{"sys_chroot"}, NewPrivileges: true, PidsLimit: 8192}, true,
			[]string{"adds sys_chroot", "allows new privileges", "process limit 8192"}},
		{"hardening off has none", &Security{CapAdd: []string{"sys_chroot"}, NewPrivileges: true, PidsLimit: 8192}, false, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.security.Exceptions(tc.hardened); !slices.Equal(got, tc.want) {
				t.Errorf("Exceptions(%v) = %q, want %q", tc.hardened, got, tc.want)
			}
		})
	}
}

func TestSecurityJSON(t *testing.T) {
	// A service without security marshals as it did before 067: no revision moves.
	b, err := json.Marshal(Service{Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "security") {
		t.Errorf("a service with no security marshals %s", b)
	}
	// A deployment of an app with hardening off marshals as before too.
	b, err = json.Marshal(Deployment{ID: "d1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "hardened") {
		t.Errorf("a deployment with Hardened false marshals %s", b)
	}

	// An empty object reads back the same; so does a full one.
	for _, in := range []string{`{"name":"web","image":"x","security":{}}`,
		`{"name":"web","image":"x","security":{"capAdd":["sys_chroot"],"capDrop":["kill"],"newPrivileges":true,"pidsLimit":8192,"readOnlyRoot":true}}`} {
		var svc Service
		if err := json.Unmarshal([]byte(in), &svc); err != nil {
			t.Fatal(err)
		}
		if svc.Security == nil {
			t.Fatalf("security of %s read as nil", in)
		}
		out, err := json.Marshal(svc)
		if err != nil {
			t.Fatal(err)
		}
		var again Service
		if err := json.Unmarshal(out, &again); err != nil {
			t.Fatal(err)
		}
		if again.Security == nil || !slices.Equal(again.Security.CapAdd, svc.Security.CapAdd) ||
			again.Security.PidsLimit != svc.Security.PidsLimit || again.Security.NewPrivileges != svc.Security.NewPrivileges ||
			again.Security.ReadOnlyRoot != svc.Security.ReadOnlyRoot || !slices.Equal(again.Security.CapDrop, svc.Security.CapDrop) {
			t.Errorf("round trip of %s gave %+v, then %+v", in, svc.Security, again.Security)
		}
	}
}
