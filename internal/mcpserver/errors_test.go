package mcpserver

import (
	"net/http"
	"testing"
)

// TestErrorMapping: what the agent reads for a way the API can refuse. The
// whole mapping, and the redirect, unreachable and timeout cases, are tested
// in apiclient; this checks that a tool hands the text on.
func TestErrorMapping(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"refusal with a field", 422, `{"error":{"code":"invalid_field","message":"no such tag","field":"services[0].image"}}`,
			"Caravana refused: invalid_field: no such tag (field services[0].image) (HTTP 422)"},
		{"unauthorized", 401, `{"error":{"code":"unauthorized","message":"authentication required"}}`,
			"Caravana refused the token (401 unauthorized): check CARAVANA_TOKEN, or make a new token in Settings › API tokens"},
		{"route an older Caravana lacks", 404, ``,
			"this Caravana doesn't offer getApp; it is older than this binary"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAPI(t)
			f.reply("GET /v1/apps/web", tt.status, tt.body)
			cs := f.session(t, false, nil, fastTuning, nil)

			if got := mustFail(t, cs, "get_app", map[string]any{"app": "web"}); got != tt.want {
				t.Errorf("text = %q\nwant   %q", got, tt.want)
			}
		})
	}
}

// TestAnswerWithoutABody: a 204 reads as a confirmation, not as an empty tool
// result.
func TestAnswerWithoutABody(t *testing.T) {
	f := newFakeAPI(t)
	f.on("POST /v1/apps/web/stop", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	cs := f.session(t, true, nil, fastTuning, nil)

	if got := mustCall(t, cs, "stop_app", map[string]any{"app": "web"}); got != "done (HTTP 204, no body)" {
		t.Errorf("text = %q", got)
	}
}
