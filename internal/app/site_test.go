package app

import (
	"encoding/json"
	"strings"
	"testing"
)

// siteApp is an app made from a static site: one Caddy service with a Site.
func siteApp() App {
	return App{
		ID:     "landing",
		Source: Source{Kind: SourceSite},
		Services: []Service{{
			Name:    "web",
			Image:   "caddy@sha256:" + strings.Repeat("c", 64),
			Ports:   []Port{{Name: "http", ContainerPort: 80}},
			Domains: []Domain{{Host: "landing.example.com", Port: "http"}},
			Health:  &HealthCheck{Path: "/"},
			Files:   []File{{Path: "/etc/caddy/Caddyfile", Content: ":80 {\n}\n"}},
			Site: &Site{
				Archive:     strings.Repeat("a", 64),
				Size:        1234,
				Files:       3,
				Destination: "main",
			},
		}},
	}
}

func TestValidateSite(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(a *App)
		wantField string // empty means valid
	}{
		{"valid", func(a *App) {}, ""},
		{"valid single page", func(a *App) { a.Services[0].Site.SinglePage = true }, ""},
		{"valid at the limits", func(a *App) {
			a.Services[0].Site.Size = MaxSiteBytes
			a.Services[0].Site.Files = MaxSiteFiles
		}, ""},
		{"archive too short", func(a *App) { a.Services[0].Site.Archive = "abc" }, "services[0].site.archive"},
		{"archive uppercase", func(a *App) { a.Services[0].Site.Archive = strings.Repeat("A", 64) }, "services[0].site.archive"},
		{"archive not hex", func(a *App) { a.Services[0].Site.Archive = strings.Repeat("g", 64) }, "services[0].site.archive"},
		{"archive empty", func(a *App) { a.Services[0].Site.Archive = "" }, "services[0].site.archive"},
		{"size zero", func(a *App) { a.Services[0].Site.Size = 0 }, "services[0].site.size"},
		{"size too big", func(a *App) { a.Services[0].Site.Size = MaxSiteBytes + 1 }, "services[0].site.size"},
		{"no files", func(a *App) { a.Services[0].Site.Files = 0 }, "services[0].site.files"},
		{"too many files", func(a *App) { a.Services[0].Site.Files = MaxSiteFiles + 1 }, "services[0].site.files"},
		{"destination empty", func(a *App) { a.Services[0].Site.Destination = "" }, "services[0].site.destination"},
		{"destination uppercase", func(a *App) { a.Services[0].Site.Destination = "Main" }, "services[0].site.destination"},
		// The source kind only records where the app came from (constitution II): it isn't checked.
		{"site source without a site", func(a *App) { a.Services[0].Site = nil }, ""},
		{"site on an image app", func(a *App) { a.Source.Kind = SourceImage }, ""},
		{"second service in a site app", func(a *App) {
			a.Services = append(a.Services, Service{Name: "worker", Image: "acme/worker:1"})
		}, "services"},
		{"service named like the site task", func(a *App) { a.Services[0].Name = SiteTaskName }, "services[0].name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := siteApp()
			tt.mutate(&a)
			err := ValidateApp(a)
			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("ValidateApp = %v, want nil", err)
				}
				return
			}
			fe, ok := err.(*FieldError)
			if !ok {
				t.Fatalf("ValidateApp = %v (%T), want a *FieldError on %q", err, err, tt.wantField)
			}
			if fe.Field != tt.wantField {
				t.Errorf("field = %q, want %q (%v)", fe.Field, tt.wantField, fe)
			}
		})
	}
}

func TestSiteOmittedFromJSON(t *testing.T) {
	svc := siteApp().Services[0]
	svc.Site = nil
	b, err := json.Marshal(svc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "site") {
		t.Errorf("a service without a site encodes %s", b)
	}
	b, err = json.Marshal(siteApp().Services[0].Site)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "singlePage") {
		t.Errorf("singlePage false is encoded: %s", b)
	}
}

func TestWithoutSecretValuesKeepsTheSite(t *testing.T) {
	got := siteApp().WithoutSecretValues()
	if got.Services[0].Site == nil || got.Services[0].Site.Archive != strings.Repeat("a", 64) {
		t.Errorf("site lost: %+v", got.Services[0].Site)
	}
}

// A new archive is a deploy-level change (D7); where the archive lives and the single-page switch are not.
func TestImagesOnlyChangeForASite(t *testing.T) {
	tests := []struct {
		name   string
		change func(*App)
		field  string
		ok     bool
	}{
		{"the same site", func(*App) {}, "", true},
		{"a new archive", func(a *App) {
			s := a.Services[0].Site
			s.Archive, s.Size, s.Files = strings.Repeat("b", 64), 99, 7
		}, "", true},
		{"a new destination", func(a *App) { a.Services[0].Site.Destination = "offsite" }, "services[0].site", false},
		{"single page switched", func(a *App) { a.Services[0].Site.SinglePage = true }, "services[0].site", false},
		{"the site removed", func(a *App) { a.Services[0].Site = nil }, "services[0].site", false},
		{"the caddyfile changed", func(a *App) { a.Services[0].Files[0].Content = "other\n" }, "services[0].files", false},
		{"a domain changed", func(a *App) { a.Services[0].Domains[0].Host = "x.example.com" }, "services[0].domains", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stored, next := siteApp(), siteApp()
			tt.change(&next)
			field, ok := ImagesOnlyChange(stored, next)
			if ok != tt.ok || field != tt.field {
				t.Errorf("ImagesOnlyChange = %q, %v; want %q, %v", field, ok, tt.field, tt.ok)
			}
		})
	}

	t.Run("a site added to an app without one", func(t *testing.T) {
		stored, next := siteApp(), siteApp()
		stored.Services[0].Site = nil
		if field, ok := ImagesOnlyChange(stored, next); ok || field != "services[0].site" {
			t.Errorf("ImagesOnlyChange = %q, %v; want refused at services[0].site", field, ok)
		}
	})
}
