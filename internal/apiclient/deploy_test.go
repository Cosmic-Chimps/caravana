package apiclient

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const twoServices = `{"app":{"id":"shop","source":{"kind":"image"},"futureField":{"x":[1,2]},"services":[` +
	`{"name":"web","image":"ghcr.io/o/web:1","extra":true},{"name":"worker","image":"ghcr.io/o/worker:1"}]},"revision":"0123456789abcdef"}`

const oneService = `{"app":{"id":"web","services":[{"name":"web","image":"a:1"}]},"revision":"fedcba9876543210"}`

func TestServiceNames(t *testing.T) {
	names, err := ServiceNames([]byte(twoServices))
	if err != nil || !reflect.DeepEqual(names, []string{"web", "worker"}) {
		t.Errorf("names = %v, %v", names, err)
	}
	for _, bad := range []string{`{}`, `{"app":{},"revision":""}`, `not json`, `{"app":{"services":[1]},"revision":"x"}`, `{"app":{"services":[{}]},"revision":"x"}`} {
		if _, err := ServiceNames([]byte(bad)); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

// TestWithImage: only the named images change; every other member of the app
// is kept as it came, even one this binary has never heard of.
func TestWithImage(t *testing.T) {
	tests := []struct {
		name    string
		record  string
		images  map[string]string
		want    map[string]string // service -> image after
		wantErr string
	}{
		{"one named", twoServices, map[string]string{"web": "ghcr.io/o/web:2"}, map[string]string{"web": "ghcr.io/o/web:2", "worker": "ghcr.io/o/worker:1"}, ""},
		{"two named", twoServices, map[string]string{"web": "w:2", "worker": "k:2"}, map[string]string{"web": "w:2", "worker": "k:2"}, ""},
		{"the only service, unnamed", oneService, map[string]string{"": "a:2"}, map[string]string{"web": "a:2"}, ""},
		{"unnamed with two services", twoServices, map[string]string{"": "a:2"}, nil, "has 2 services (web, worker)"},
		{"unknown service", twoServices, map[string]string{"db": "a:2"}, nil, `has no service "db"; its services are: web, worker`},
		{"unnamed beside named", twoServices, map[string]string{"": "a", "web": "b"}, nil, "can't be combined"},
		{"nothing to deploy", twoServices, nil, nil, "no image to deploy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			def, rev, err := WithImage([]byte(tt.record), "shop", tt.images)
			if tt.wantErr != "" {
				var e *Error
				if !errors.As(err, &e) || e.Code != "invalid_input" || !strings.Contains(e.Text, tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				ID          string          `json:"id"`
				FutureField json.RawMessage `json:"futureField"`
				Services    []struct {
					Name  string          `json:"name"`
					Image string          `json:"image"`
					Extra json.RawMessage `json:"extra"`
				} `json:"services"`
			}
			if err := json.Unmarshal(def, &got); err != nil {
				t.Fatal(err)
			}
			images := map[string]string{}
			for _, s := range got.Services {
				images[s.Name] = s.Image
			}
			if !reflect.DeepEqual(images, tt.want) {
				t.Errorf("images = %v, want %v", images, tt.want)
			}
			if tt.record == twoServices {
				if string(got.FutureField) != `{"x":[1,2]}` || string(got.Services[0].Extra) != "true" {
					t.Errorf("members the binary doesn't know were changed: %s", def)
				}
				if rev != "0123456789abcdef" {
					t.Errorf("revision = %q", rev)
				}
			}
		})
	}
}

func TestIfMatchHeaderIsQuoted(t *testing.T) {
	if got := IfMatchHeader("0123456789abcdef")["If-Match"]; got != `"0123456789abcdef"` {
		t.Errorf("If-Match = %s", got)
	}
}

func TestIsAppChanged(t *testing.T) {
	if !IsAppChanged(&Error{Status: http.StatusPreconditionFailed, Code: "app_changed"}) {
		t.Error("a 412 app_changed is not recognised")
	}
	for _, err := range []error{nil, errors.New("x"), &Error{Status: 412, Code: "other"}, &Error{Status: 409, Code: "app_changed"}} {
		if IsAppChanged(err) {
			t.Errorf("%v recognised as app_changed", err)
		}
	}
}
