package nomadjob

import (
	"reflect"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
)

func TestWithSecurity(t *testing.T) {
	tests := []struct {
		name     string
		security *app.Security
		hardened bool
		want     map[string]any // the keys withSecurity adds
	}{
		{"hardening off, nothing asked", nil, false, nil},
		{"hardening off, empty security", &app.Security{}, false, nil},
		{"hardening off, capabilities of Docker's set", &app.Security{CapAdd: []string{"chown"}}, false, nil},
		{"hardening off, new privileges is already so", &app.Security{NewPrivileges: true}, false, nil},
		{"hardening off, a drop", &app.Security{CapDrop: []string{"mknod"}}, false, map[string]any{
			"cap_drop": []string{"all"},
			"cap_add":  []string{"audit_write", "chown", "dac_override", "fowner", "fsetid", "kill", "net_bind_service", "setfcap", "setgid", "setpcap", "setuid", "sys_chroot"},
		}},
		{"hardening off, drop all", &app.Security{CapDrop: []string{"all"}}, false, map[string]any{"cap_drop": []string{"all"}}},
		{"hardening off, limit and read-only root", &app.Security{PidsLimit: 100, ReadOnlyRoot: true}, false,
			map[string]any{"pids_limit": 100, "readonly_rootfs": true}},
		{"hardened, nothing asked", nil, true, map[string]any{
			"cap_drop":     []string{"all"},
			"cap_add":      app.DefaultCapabilities,
			"security_opt": []string{"no-new-privileges"},
			"pids_limit":   app.DefaultPidsLimit,
		}},
		{"hardened, drop all", &app.Security{CapDrop: []string{"all"}}, true, map[string]any{
			"cap_drop":     []string{"all"},
			"security_opt": []string{"no-new-privileges"},
			"pids_limit":   app.DefaultPidsLimit,
		}},
		{"hardened, new privileges", &app.Security{NewPrivileges: true, PidsLimit: 9000, ReadOnlyRoot: true}, true, map[string]any{
			"cap_drop":        []string{"all"},
			"cap_add":         app.DefaultCapabilities,
			"pids_limit":      9000,
			"readonly_rootfs": true,
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := withSecurity(map[string]any{"image": "x"}, app.Service{Name: "s", Security: tc.security}, tc.hardened)
			delete(cfg, "image")
			if len(tc.want) == 0 {
				tc.want = map[string]any{}
			}
			if !reflect.DeepEqual(cfg, tc.want) {
				t.Errorf("config = %#v, want %#v", cfg, tc.want)
			}
		})
	}
}

func TestHelperSecurity(t *testing.T) {
	got := helperSecurity(map[string]any{"image": "x"}, filesCapabilities...)
	want := map[string]any{
		"image":        "x",
		"cap_drop":     []string{"all"},
		"cap_add":      []string{"chown", "dac_override", "fowner", "fsetid"},
		"security_opt": []string{"no-new-privileges"},
		"pids_limit":   1024,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("helperSecurity = %#v, want %#v", got, want)
	}
	if _, ok := helperSecurity(map[string]any{})["cap_add"]; ok {
		t.Error("a helper that needs no capability has cap_add")
	}
}

// A run has the security its service's copies have (feature 067).
func TestScheduleRunJobSecurity(t *testing.T) {
	one := scheduleApp()
	svc := one.Services[0]
	svc.Security = &app.Security{CapAdd: []string{"sys_chroot"}, PidsLimit: 8192}
	config := func(hardened bool) map[string]any {
		j := ScheduleRunJob(one, "r1", svc, pinnedWorker, []string{"x"}, 256, labSettings(), nil, hardened)
		return j.TaskGroups[0].Tasks[0].Config
	}

	h := config(true)
	if want := svc.Security.Effective(true); !reflect.DeepEqual(h["cap_add"], want) {
		t.Errorf("hardened cap_add = %v, want %v", h["cap_add"], want)
	}
	if !reflect.DeepEqual(h["cap_drop"], []string{"all"}) || !reflect.DeepEqual(h["security_opt"], []string{"no-new-privileges"}) || h["pids_limit"] != 8192 {
		t.Errorf("hardened config = %#v", h)
	}

	o := config(false)
	for _, k := range []string{"cap_add", "cap_drop", "security_opt"} {
		if _, ok := o[k]; ok {
			t.Errorf("hardening off: config has %s = %v", k, o[k])
		}
	}
	if o["pids_limit"] != 8192 {
		t.Errorf("hardening off: pids_limit = %v, want the service's 8192", o["pids_limit"])
	}
}

// The export writes the security keys as the docker driver reads them: lists of strings, a number, a bool.
func TestHCLSecurityKeys(t *testing.T) {
	var found bool
	for _, tc := range goldenCases() {
		if tc.name != "hardened-lowered" {
			continue
		}
		found = true
		res, err := Translate(tc.app, tc.deployment, tc.settings, tc.private)
		if err != nil {
			t.Fatal(err)
		}
		hcl := string(HCL(res.Job, ""))
		for _, want := range []string{
			`cap_add = ["net_bind_service"]`,
			`cap_drop = ["all"]`,
			`security_opt = ["no-new-privileges"]`,
			`pids_limit = 100` + "\n",
			`readonly_rootfs = true`,
		} {
			if !strings.Contains(hcl, want) {
				t.Errorf("export lacks %q:\n%s", want, hcl)
			}
		}
	}
	if !found {
		t.Fatal("no hardened-lowered case")
	}
}
