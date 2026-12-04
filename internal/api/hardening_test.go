package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAppHardening(t *testing.T) {
	e := newTestEnv(t, "")
	doc := loadContract(t)
	deployHealthy(t, e)
	url := e.URL + "/v1/apps/whoami/hardening"

	// A new app is hardened.
	status, _, raw := call(t, http.MethodGet, url, "", "")
	if status != http.StatusOK {
		t.Fatalf("GET = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "AppHardening")
	if got := decodeAs[appHardeningJSON](t, raw); !got.Hardened {
		t.Errorf("GET = %s, want hardened", raw)
	}

	// The deployment says it ran hardened.
	status, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/deployments", "", "")
	if status != http.StatusOK {
		t.Fatalf("GET deployments = %d %s", status, raw)
	}
	var list struct {
		Deployments []map[string]any `json:"deployments"`
	}
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Deployments) == 0 || list.Deployments[0]["hardened"] != true {
		t.Errorf("deployments = %s (%v), want the newest hardened", raw, err)
	}

	// Turning it off answers the setting as saved and deploys nothing.
	status, _, raw = call(t, http.MethodPut, url, "application/json", `{"hardened": false}`)
	if status != http.StatusOK {
		t.Fatalf("PUT = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "AppHardening")
	if got := decodeAs[appHardeningJSON](t, raw); got.Hardened {
		t.Errorf("PUT = %s, want Docker's defaults", raw)
	}
	if _, _, raw = call(t, http.MethodGet, url, "", ""); decodeAs[appHardeningJSON](t, raw).Hardened {
		t.Errorf("read back = %s, want Docker's defaults", raw)
	}
	// The same body again changes nothing, and still answers it.
	if status, _, raw = call(t, http.MethodPut, url, "application/json", `{"hardened": false}`); status != http.StatusOK {
		t.Errorf("PUT again = %d %s", status, raw)
	}

	// With a charset on the media type, as every JSON body of the API.
	if status, _, raw = call(t, http.MethodPut, url, "application/json; charset=UTF-8", `{"hardened": true}`); status != http.StatusOK ||
		!decodeAs[appHardeningJSON](t, raw).Hardened {
		t.Errorf("PUT on = %d %s", status, raw)
	}

	t.Run("a bad body is a JSON error", func(t *testing.T) {
		for name, body := range map[string]string{"an unknown field": `{"hardened": true, "extra": 1}`, "not JSON": `nope`} {
			status, _, raw := call(t, http.MethodPut, url, "application/json", body)
			if status != http.StatusBadRequest {
				t.Errorf("%s: PUT = %d %s, want 400", name, status, raw)
			}
		}
		// A body without the setting is refused, not read as false: it would turn hardening off.
		for name, body := range map[string]string{"an empty object": `{}`, "null": `{"hardened": null}`} {
			status, _, raw := call(t, http.MethodPut, url, "application/json", body)
			if status != http.StatusBadRequest || !strings.Contains(string(raw), `"field":"hardened"`) {
				t.Errorf("%s: PUT = %d %s, want 400 naming hardened", name, status, raw)
			}
		}
		if _, _, raw := call(t, http.MethodGet, url, "", ""); !decodeAs[appHardeningJSON](t, raw).Hardened {
			t.Errorf("a refused PUT changed the setting: %s", raw)
		}
		if status, _, raw := call(t, http.MethodPut, url, "text/plain", `{"hardened": true}`); status != http.StatusUnsupportedMediaType {
			t.Errorf("PUT as text = %d %s, want 415", status, raw)
		}
	})

	t.Run("an app that doesn't exist is 404", func(t *testing.T) {
		if status, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/ghost/hardening", "", ""); status != http.StatusNotFound {
			t.Errorf("GET = %d %s, want 404", status, raw)
		}
		if status, _, raw := call(t, http.MethodPut, e.URL+"/v1/apps/ghost/hardening", "application/json", `{"hardened": false}`); status != http.StatusNotFound {
			t.Errorf("PUT = %d %s, want 404", status, raw)
		}
	})

	t.Run("the audit log has one entry per change", func(t *testing.T) {
		status, _, raw := getAudit(t, e, "?resource=whoami")
		if status != http.StatusOK {
			t.Fatalf("GET audit = %d %s", status, raw)
		}
		changes := 0
		for _, ev := range decodeAudit(t, raw).Events {
			if op, _ := ev["operation"].(string); op == "PUT /v1/apps/{id}/hardening" {
				changes++
				if ev["action"] != "updated" || ev["fallback"] != false {
					t.Errorf("entry = %v, want updated and no fallback", ev)
				}
			}
		}
		// Off, and on again: the repeated off changed nothing.
		if changes != 2 {
			t.Errorf("%d entries for the PUT, want 2", changes)
		}
	})
}
