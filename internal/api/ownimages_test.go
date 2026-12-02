package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/app/apptest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/s3/s3test"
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
	siteWhoamiHealthy(t, e)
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

// siteWhoamiHealthy is deployHealthy for whoami made a static site's service, the one placement of Caravana's own
// image (the test names whoami's image one of Caravana's static images). The app is stored and redeployed, since a
// first deploy of a definition would look for its archive in the bucket.
func siteWhoamiHealthy(t *testing.T, e *testEnv) {
	t.Helper()
	ctx := context.Background()
	srv := s3test.New()
	t.Cleanup(srv.Close)
	secret := srv.SecretAccessKey
	if _, err := e.Service.SaveBackupDestination(ctx, "main", service.DestinationInput{Endpoint: srv.URL, Region: srv.Region,
		Bucket: srv.Bucket, Prefix: "caravana", AccessKeyID: srv.AccessKeyID, SecretAccessKey: &secret}); err != nil {
		t.Fatal(err)
	}
	a := apptest.Whoami().App
	a.Services[0].Domains = nil
	a.Services[0].Site = &app.Site{Archive: strings.Repeat("a", 64), Size: 1, Files: 1, Destination: "main"}
	if _, err := e.Store.InsertApp(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	rec, err := e.Service.Redeploy(ctx, a.ID, app.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool {
		got, err := e.Store.GetDeployment(ctx, rec.Deployment.ID)
		return err == nil && got.Status == "healthy"
	})
	waitIdle(t, e, a.ID)
}

// The same image under an owner's service (no site) is the owner's: the answers say nothing of Caravana, and the app
// has its own image_vulnerable item.
func TestCaravanaImageUnderAnOwnersServiceIsTheOwners(t *testing.T) {
	e := newTestEnvWith(t, "", func(s *service.Service) {
		s.SetOwnImageForTests(func(ref string) (nomadjob.OwnImage, bool) {
			if ref == whoamiImage {
				return nomadjob.OwnImage{Role: nomadjob.OwnRoleStatic, Name: "Caddy for static sites"}, true
			}
			return nomadjob.OwnImageOf(ref)
		})
	})
	deployHealthy(t, e)
	installScannerRecord(t, e)
	saveScan(t, e, time.Now().UTC().Truncate(time.Second))

	status, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/scan", "", "")
	if status != http.StatusOK {
		t.Fatalf("GET scan = %d %s", status, raw)
	}
	v := decodeAs[appScanJSON](t, raw)
	if len(v.Services) != 1 || v.Services[0].CaravanaImage != "" {
		t.Fatalf("app scan = %+v, want no caravanaImage", v)
	}
	for _, f := range v.Services[0].Scan.Findings {
		if f.Remediation == service.CaravanaFix {
			t.Errorf("%s says %q for the owner's image", f.Package, f.Remediation)
		}
	}
	status, _, raw = call(t, http.MethodGet, e.URL+"/v1/attention", "", "")
	if status != http.StatusOK {
		t.Fatalf("GET attention = %d %s", status, raw)
	}
	var owners bool
	for _, it := range decodeAs[struct {
		Items []attentionItemJSON `json:"items"`
	}](t, raw).Items {
		if it.Kind == "caravana_image_vulnerable" {
			t.Errorf("a caravana_image_vulnerable item for an owner's app: %+v", it)
		}
		owners = owners || it.Kind == "image_vulnerable"
	}
	if !owners {
		t.Errorf("no image_vulnerable item in %s", raw)
	}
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
