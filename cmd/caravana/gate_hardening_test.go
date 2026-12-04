package main

// The hardening gate step (feature 067): what a container really runs with, read
// from /proc/1/status and the pids cgroup of a BusyBox service. It is in its own
// file only because gate_test.go is long, and needs no earlier step.

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// hardeningApp is one BusyBox service that only sleeps; security is left out of
// the body when it is nil.
func hardeningApp(security map[string]any) string {
	svc := map[string]any{
		"name": "web", "image": "busybox:1.37", "command": "sh",
		"args":      []string{"-c", "while :; do sleep 1; done"},
		"resources": labResources,
	}
	if security != nil {
		svc["security"] = security
	}
	return labApp(svc)
}

// Capability sets as /proc/1/status prints them (CapEff).
const (
	capsDocumented = 0x4fb      // the documented minimum: chown, dac_override, fowner, fsetid, kill, net_bind_service, setgid, setuid
	capsChroot     = 0x404fb    // plus sys_chroot (bit 18)
	capsDocker     = 0xa80405fb // Docker's defaults without net_raw
)

// hardeningStep: a new app runs the documented minimum; asking for sys_chroot
// adds that one capability and a deploy warning; turning hardening off gives
// Docker's defaults; turning it on again goes back.
//
//  1. new app: CapEff 4fb, NoNewPrivs 1, pids.max 4096, deployment hardened;
//  2. security.capAdd [sys_chroot]: CapEff 404fb, a warning names sys_chroot;
//  3. hardening off, no security: CapEff a80405fb, NoNewPrivs 0, not hardened;
//  4. hardening on again: CapEff 4fb.
func (g *gate) hardeningStep(t *testing.T) {
	const appID = "harden"
	resp := g.api(t, http.MethodDelete, "/v1/apps/"+appID, "", "") // a leftover from an aborted run, if any
	resp.Body.Close()
	t.Cleanup(func() {
		resp, err := g.apiRequest(http.MethodDelete, "/v1/apps/"+appID, "", "")
		if err == nil {
			resp.Body.Close()
		}
	})

	// deploy sends the app and returns the deployment's ID, its warnings and
	// whether its record says hardened, once it is healthy.
	deploy := func(body string) (string, []string, bool) {
		t.Helper()
		resp := g.api(t, http.MethodPost, "/v1/apps/"+appID+"/deployments", "application/json", body)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var d struct {
			gateDeployment
			Warnings []struct{ Field, Message string } `json:"warnings"`
			Hardened bool                              `json:"hardened"`
		}
		if resp.StatusCode != http.StatusAccepted || json.Unmarshal(raw, &d) != nil {
			t.Fatalf("deploy %s: %d %s", appID, resp.StatusCode, raw)
		}
		if final := g.waitFinalOf(t, appID, d.ID, 4*time.Minute); final.Status != "healthy" {
			t.Fatalf("deploy %s ended %s: %s", appID, final.Status, final.Error)
		}
		var rec struct {
			Hardened bool `json:"hardened"`
		}
		g.getJSON(t, "/v1/apps/"+appID+"/deployments/"+d.ID, &rec)
		if rec.Hardened != d.Hardened {
			t.Errorf("deployment %s: the answer says hardened %v, the record %v", d.ID, d.Hardened, rec.Hardened)
		}
		var warnings []string
		for _, w := range d.Warnings {
			warnings = append(warnings, w.Field+": "+w.Message)
		}
		return d.ID, warnings, rec.Hardened
	}
	// read runs a command in the copy of the deployment and returns its output.
	// An empty answer is asked again: Nomad's exec can report the exit before
	// the output has arrived, and the copy may still be starting.
	read := func(deploymentID string, cmd ...string) string {
		t.Helper()
		var got string
		var lastErr error
		if !waitUntil(time.Minute, func() bool {
			got, lastErr = g.execOnce(t, appID, "web", deploymentID, cmd...)
			return lastErr == nil && got != ""
		}) {
			t.Fatalf("%s: %q (%v)", strings.Join(cmd, " "), got, lastErr)
		}
		return got
	}
	// status reads one field of /proc/1/status as its value text.
	status := func(deploymentID, field string) string {
		t.Helper()
		line := read(deploymentID, "grep", field+":", "/proc/1/status")
		return strings.TrimSpace(strings.TrimPrefix(line, field+":"))
	}
	// capEff checks the effective capabilities by value, so leading zeros don't matter.
	capEff := func(step, deploymentID string, want uint64) {
		t.Helper()
		text := status(deploymentID, "CapEff")
		got, err := strconv.ParseUint(text, 16, 64)
		if err != nil {
			t.Fatalf("%s: CapEff %q isn't hex: %v", step, text, err)
		}
		if got != want {
			t.Errorf("%s: CapEff %s, want %016x", step, text, want)
		}
		t.Logf("%s: CapEff %s (want %016x)", step, text, want)
	}
	noNewPrivs := func(step, deploymentID, want string) {
		t.Helper()
		got := status(deploymentID, "NoNewPrivs")
		if got != want {
			t.Errorf("%s: NoNewPrivs %s, want %s", step, got, want)
		}
		t.Logf("%s: NoNewPrivs %s (want %s)", step, got, want)
	}
	setHardening := func(on bool) {
		t.Helper()
		body, _ := json.Marshal(map[string]bool{"hardened": on})
		resp := g.api(t, http.MethodPut, "/v1/apps/"+appID+"/hardening", "application/json", string(body))
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT hardening %v: %d %s", on, resp.StatusCode, raw)
		}
		var got struct {
			Hardened bool `json:"hardened"`
		}
		g.getJSON(t, "/v1/apps/"+appID+"/hardening", &got)
		if got.Hardened != on {
			t.Fatalf("GET hardening after PUT %v says %v", on, got.Hardened)
		}
		t.Logf("hardening set to %v and read back", on)
	}

	// 1: a new app is hardened.
	id, warnings, hardened := deploy(hardeningApp(nil))
	if !hardened {
		t.Errorf("the first deployment of a new app isn't hardened")
	}
	if len(warnings) != 0 {
		t.Errorf("the first deployment has warnings %v, want none", warnings)
	}
	capEff("new app", id, capsDocumented)
	noNewPrivs("new app", id, "1")
	pids := read(id, "cat", "/sys/fs/cgroup/pids.max")
	if pids != "4096" {
		t.Errorf("new app: pids.max %s, want 4096", pids)
	}
	t.Logf("new app: hardened %v, pids.max %s, warnings %v", hardened, pids, warnings)

	// 2: asking for sys_chroot adds it and says so.
	id, warnings, hardened = deploy(hardeningApp(map[string]any{"capAdd": []string{"sys_chroot"}}))
	named := false
	for _, w := range warnings {
		if strings.Contains(w, "sys_chroot") {
			named = true
		}
	}
	if !named {
		t.Errorf("capAdd sys_chroot: the deploy's warnings %v don't name sys_chroot", warnings)
	}
	if !hardened {
		t.Errorf("capAdd sys_chroot: the deployment isn't hardened")
	}
	capEff("capAdd sys_chroot", id, capsChroot)
	t.Logf("capAdd sys_chroot: warnings %v", warnings)

	// 3: hardening off, no security: Docker's defaults.
	setHardening(false)
	id, warnings, hardened = deploy(hardeningApp(nil))
	if hardened {
		t.Errorf("hardening off: the deployment says hardened")
	}
	capEff("hardening off", id, capsDocker)
	noNewPrivs("hardening off", id, "0")
	t.Logf("hardening off: hardened %v, warnings %v", hardened, warnings)

	// 4: hardening on again.
	setHardening(true)
	id, warnings, hardened = deploy(hardeningApp(nil))
	if !hardened {
		t.Errorf("hardening on again: the deployment isn't hardened")
	}
	capEff("hardening on again", id, capsDocumented)
	noNewPrivs("hardening on again", id, "1")
	t.Logf("hardening on again: hardened %v, warnings %v", hardened, warnings)

	resp = g.api(t, http.MethodDelete, "/v1/apps/"+appID, "", "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete %s: %d", appID, resp.StatusCode)
	}
}
