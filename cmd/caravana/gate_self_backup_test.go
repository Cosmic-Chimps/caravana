package main

// The gate step of feature 063 (specs/063-self-backup): Caravana backs itself up to the gate's bucket, the whole
// installation is lost (Caravana stopped, an app's job and its secret variable purged, the data folder moved
// aside), `caravana admin restore --latest` brings the database and the variables back from the bucket with the
// recovery key, and Caravana starts on them and redeploys the app, whose secret is rendered again. It lives in its
// own file only because gate_test.go is long; runGate lists it after the steps that use the bucket.
//
// Lab only: the step stops the in-process Caravana (WhileCaravanaStopped) and reaches the bucket through the
// forwarder the static-site step also uses, so a real host (which has no such hooks) skips it.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// gateSelfBackups is the part of schema SelfBackups this step reads.
type gateSelfBackups struct {
	Running *struct{} `json:"running"`
	Last    *struct {
		ID      string `json:"id"`
		Status  string `json:"status"`
		Trigger string `json:"trigger"`
		Object  string `json:"object"`
		Error   string `json:"error"`
	} `json:"last"`
}

// gateSelfRestore is the part of schema SelfRestore this step reads.
type gateSelfRestore struct {
	Status string `json:"status"`
	Object string `json:"object"`
	Items  []struct {
		Kind, App, Status, Reason, Ref string
	} `json:"items"`
}

func (g *gate) selfBackupStep(t *testing.T) {
	if g.target.WhileCaravanaStopped == nil || g.target.RouteS3 == nil {
		t.Skip("the self-backup step stops and restarts the lab's own Caravana and reaches its bucket through the lab's forwarder: a real host skips it")
	}
	const appID = "gate-selfbak"
	secretValue := "s3cret-sentinel-063-gate-" + g.run
	nomad := g.target.Nomad
	g.send(t, "DELETE", "/v1/apps/"+appID, "") // a leftover from an aborted run, if any

	g.startBucket(t)
	g.routeBucketToTheMac(t)
	bucketSecret := "gate-" + g.run // the bucket job's key (startBucket)

	// An app with a secret, deployed and healthy.
	quoted, _ := json.Marshal(secretValue)
	resp := g.api(t, "POST", "/v1/apps/"+appID+"/deployments", "application/json", fmt.Sprintf(secretsApp, quoted))
	var dep gateDeployment
	if err := json.NewDecoder(resp.Body).Decode(&dep); err != nil || resp.StatusCode != 202 {
		t.Fatalf("deploy %s: %d %v", appID, resp.StatusCode, err)
	}
	resp.Body.Close()
	if final := g.waitFinalOf(t, appID, dep.ID, 3*time.Minute); final.Status != "healthy" {
		t.Fatalf("deploy %s ended %s: %s", appID, final.Status, final.Error)
	}
	t.Cleanup(func() { g.send(t, "DELETE", "/v1/apps/"+appID, "") })

	// The recovery key: shown once, in the answer; the backup it makes at once, and one asked for now.
	var made struct {
		RecoveryKey string `json:"recoveryKey"`
		Fingerprint string `json:"fingerprint"`
	}
	resp = g.api(t, "POST", "/v1/self-backups/recovery-key", "application/json", `{"replace": true}`)
	if err := json.NewDecoder(resp.Body).Decode(&made); err != nil || resp.StatusCode != 201 || !strings.HasPrefix(made.RecoveryKey, "cvrk_") {
		t.Fatalf("createRecoveryKey: %d %v", resp.StatusCode, err)
	}
	resp.Body.Close()
	key := made.RecoveryKey
	idle := func() gateSelfBackups {
		var st gateSelfBackups
		waitFor(t, "the backup of Caravana to end", 3*time.Minute, func() bool {
			st = gateSelfBackups{}
			g.getJSON(t, "/v1/self-backups", &st)
			return st.Running == nil && st.Last != nil && st.Last.Status != "running"
		})
		return st
	}
	if st := idle(); st.Last.Status != "succeeded" {
		t.Fatalf("the backup the key made: %+v", st.Last)
	}
	resp = g.api(t, "POST", "/v1/self-backups/runs", "application/json", "")
	var run struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&run); err != nil || resp.StatusCode != 202 {
		t.Fatalf("startSelfBackup: %d %v", resp.StatusCode, err)
	}
	resp.Body.Close()
	st := idle()
	if st.Last.ID != run.ID || st.Last.Status != "succeeded" || st.Last.Trigger != "owner" || !strings.Contains(st.Last.Object, "/_caravana/") {
		t.Fatalf("Back up now: %+v", st.Last)
	}
	// The bucket holds the file, and nothing in it is readable: neither the app's secret nor the bucket's key.
	// Nomad's exec can report the exit before the output has arrived, so an empty answer is asked again.
	var listed string
	var listErr error
	waitUntil(20*time.Second, func() bool {
		listed, listErr = g.bucketExec("find", "/data/backups/gate/_caravana", "-name", "*.cvbackup")
		return listErr == nil && strings.Contains(listed, ".cvbackup")
	})
	if !strings.Contains(listed, ".cvbackup") {
		t.Fatalf("no .cvbackup in the bucket: %q, %v", listed, listErr)
	}
	for _, s := range []string{secretValue, bucketSecret, key} {
		if out, _ := g.bucketExec("sh", "-c", "grep -rlF -e '"+s+"' /data/backups || true"); strings.TrimSpace(out) != "" {
			t.Fatalf("the bucket holds a secret in the clear, in %s", out)
		}
	}

	// The installation is lost: Caravana stopped, the app's job and the variables Nomad kept for it purged, the
	// data folder moved aside. The restore runs through the same entry point the host's command does, with the
	// secrets only in its environment.
	aside := g.target.DataDir + ".before-restore"
	var stdout, stderr bytes.Buffer
	var exit int
	g.target.WhileCaravanaStopped(t, func() {
		if _, _, err := nomad.Jobs().Deregister(appID, true, nil); err != nil {
			t.Fatalf("purge the app's job: %v", err)
		}
		for _, prefix := range []string{"nomad/jobs/" + appID, "caravana/backup-destination"} {
			metas, _, err := nomad.Variables().PrefixList(prefix, nil)
			if err != nil {
				t.Fatalf("list %s: %v", prefix, err)
			}
			for _, m := range metas {
				if _, err := nomad.Variables().Delete(m.Path, nil); err != nil {
					t.Fatalf("delete the variable %s: %v", m.Path, err)
				}
			}
		}
		_ = os.RemoveAll(aside)
		if err := os.Rename(g.target.DataDir, aside); err != nil {
			t.Fatalf("move the data folder aside: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(aside) })
		if err := os.Mkdir(g.target.DataDir, 0o700); err != nil {
			t.Fatal(err)
		}
		api, err := url.Parse(g.target.API)
		if err != nil {
			t.Fatal(err)
		}
		env := map[string]string{
			"CARAVANA_RESTORE_SECRET_KEY": bucketSecret,
			"CARAVANA_RECOVERY_KEY":       key,
			"NOMAD_ADDR":                  os.Getenv("NOMAD_ADDR"),
			"NOMAD_TOKEN":                 os.Getenv("NOMAD_TOKEN"),
			"CARAVANA_LISTEN":             net.JoinHostPort(api.Hostname(), api.Port()),
		}
		probeListen = func(addr string) bool {
			c, err := net.DialTimeout("tcp", addr, time.Second)
			if err != nil {
				return false
			}
			c.Close()
			return true
		}
		exit = runAdmin(context.Background(), []string{"restore", "--latest", "--endpoint", fmt.Sprintf("http://127.0.0.1:%d", siteForwardPort),
			"--region", "us-east-1", "--bucket", "backups", "--prefix", "gate", "--access-key-id", "GATEKEY", "--data-dir", g.target.DataDir},
			func(k string) string { return env[k] }, strings.NewReader(""), &stdout, &stderr)
	})
	if exit != exitOK {
		t.Fatalf("caravana admin restore exited %d:\n%s\n%s", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Restored ") || !strings.Contains(stdout.String(), "variables written to Nomad") {
		t.Errorf("the restore said:\n%s", stdout.String())
	}

	// Caravana is back, on the restored database: the gate's own token (made before the backup) still works, the
	// restore ends, and the app is deployed again with its secret rendered.
	var restore gateSelfRestore
	waitFor(t, "the restore to end", 5*time.Minute, func() bool {
		restore = gateSelfRestore{}
		g.getJSON(t, "/v1/self-restores/latest", &restore)
		return restore.Status == "done"
	})
	var item struct{ Status, Reason, Ref string }
	for _, it := range restore.Items {
		if it.Kind == "redeploy" && it.App == appID {
			item.Status, item.Reason, item.Ref = it.Status, it.Reason, it.Ref
		}
	}
	if item.Status != "done" || item.Ref == "" {
		t.Fatalf("the app's redeploy item = %+v (items: %+v)", item, restore.Items)
	}
	final := g.waitFinalOf(t, appID, item.Ref, 3*time.Minute)
	if final.Status != "healthy" {
		t.Fatalf("the restore's deployment ended %s: %s", final.Status, final.Error)
	}
	if nomad2, _, err := nomad.Jobs().Info(appID, nil); err != nil || nomad2 == nil {
		t.Fatalf("Nomad has no job %s after the restore: %v", appID, err)
	}
	if got := g.execEnv(t, appID, "worker", "GATE_SECRET", item.Ref); got != secretValue {
		t.Fatalf("after the restore the container sees GATE_SECRET = %q, want the secret", got)
	}
	var vars struct{ Items map[string]string }
	if v, _, err := nomad.Variables().Peek("caravana/backup-destinations/main", nil); err == nil && v != nil {
		vars.Items = v.Items
	}
	if len(vars.Items) > 0 && vars.Items["secretAccessKey"] != bucketSecret {
		t.Errorf("the destination's key came back as something else")
	}
	// The app's redeploy deployment says why it happened.
	var d struct {
		Trigger string `json:"trigger"`
	}
	g.getJSON(t, "/v1/apps/"+appID+"/deployments/"+item.Ref, &d)
	if d.Trigger != "restore" {
		t.Errorf("the deployment's trigger = %q, want restore", d.Trigger)
	}
	// No false "backup failed" item: the database was copied while its own run was running.
	var att struct {
		Items []struct {
			Kind string `json:"kind"`
		} `json:"items"`
	}
	g.getJSON(t, "/v1/attention", &att)
	for _, it := range att.Items {
		if strings.HasPrefix(it.Kind, "self_backup_") {
			t.Errorf("a needs-you item %q after the restore", it.Kind)
		}
	}

	// Nothing secret in what the restore printed, Caravana's log or the data folder.
	hay := map[string]string{"stdout": stdout.String(), "stderr": stderr.String(), "Caravana's log": g.target.ServerLog()}
	files, _ := os.ReadDir(g.target.DataDir)
	for _, f := range files {
		if b, err := os.ReadFile(g.target.DataDir + "/" + f.Name()); err == nil {
			hay["data file "+f.Name()] = string(b)
		}
	}
	for name, text := range hay {
		for _, s := range []string{key, strings.TrimPrefix(key, "cvrk_"), secretValue} {
			if strings.Contains(text, s) {
				t.Errorf("%s holds a secret", name)
			}
		}
	}
}
