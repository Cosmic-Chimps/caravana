package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// When an app runs one of Caravana's own images (feature 065), the scan views say so, each fixable finding says a
// Caravana update brings the fix, and the needs-you list has one item for the image and none for the app.
func TestCaravanaImageInTheAnswers(t *testing.T) {
	e := newTestEnvWith(t, "", func(s *service.Service) {
		s.SetOwnImageForTests(func(ref string) (nomadjob.OwnImage, bool) {
			if ref == whoamiImage {
				return nomadjob.OwnImage{Role: nomadjob.OwnRoleStatic, Name: "Caddy for static sites"}, true
			}
			return nomadjob.OwnImageOf(ref)
		})
	})
	doc := loadContract(t)
	deployHealthy(t, e)
	installScannerRecord(t, e)
	saveScan(t, e, time.Now().UTC().Truncate(time.Second))

	status, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/scan", "", "")
	if status != http.StatusOK {
		t.Fatalf("GET scan = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "AppScan")
	v := decodeAs[appScanJSON](t, raw)
	if len(v.Services) != 1 || v.Services[0].CaravanaImage != "Caddy for static sites" {
		t.Fatalf("app scan = %+v, want caravanaImage on the service", v)
	}
	for _, f := range v.Services[0].Scan.Findings {
		if f.Fixable && f.Remediation != service.CaravanaFix {
			t.Errorf("fixable %s's remediation = %q", f.Package, f.Remediation)
		}
		if !f.Fixable && f.Remediation == service.CaravanaFix {
			t.Errorf("unfixable %s says a Caravana update brings the fix", f.Package)
		}
	}

	status, _, raw = call(t, http.MethodGet, e.URL+"/v1/scans", "", "")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/scans = %d %s", status, raw)
	}
	if list := decodeAs[[]imageScanSummaryJSON](t, raw); len(list) != 1 || list[0].CaravanaImage != "Caddy for static sites" {
		t.Errorf("image scans = %+v", list)
	}
	checkSchema(t, doc, firstOf(t, raw), "ImageScanSummary")

	status, _, raw = call(t, http.MethodGet, e.URL+"/v1/attention", "", "")
	if status != http.StatusOK {
		t.Fatalf("GET attention = %d %s", status, raw)
	}
	got := decodeAs[struct {
		Items []attentionItemJSON `json:"items"`
	}](t, raw)
	var caravana []attentionItemJSON
	for _, it := range got.Items {
		if it.Kind == "image_vulnerable" {
			t.Errorf("the app has an image_vulnerable item: %+v", it)
		}
		if it.Kind == "caravana_image_vulnerable" {
			caravana = append(caravana, it)
		}
	}
	if len(caravana) != 1 {
		t.Fatalf("attention items = %+v, want one caravana_image_vulnerable", got.Items)
	}
	it := caravana[0]
	if it.AppID != "" || it.Level != "warning" || it.Image != whoamiImage || it.ImageName != "Caddy for static sites" || it.Fixable != 1 || it.UsedByCount != 1 ||
		!strings.HasPrefix(it.Detail, "Caravana's own image whoami@") || !strings.HasSuffix(it.Detail, "It clears when a Caravana update pins a fixed image.") {
		t.Errorf("item = %+v", it)
	}
	checkSchema(t, doc, caravanaItemOf(t, raw), "AttentionItem")
}

// caravanaItemOf is the caravana_image_vulnerable item of the attention answer, as JSON.
func caravanaItemOf(t *testing.T, raw []byte) []byte {
	t.Helper()
	wrapper := decodeAs[struct {
		Items []json.RawMessage `json:"items"`
	}](t, raw)
	for _, it := range wrapper.Items {
		if strings.Contains(string(it), "caravana_image_vulnerable") {
			return it
		}
	}
	t.Fatalf("no caravana_image_vulnerable item in %s", raw)
	return nil
}
