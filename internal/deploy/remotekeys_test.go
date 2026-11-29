package deploy

import "testing"

// Google Cloud Storage gets rclone's GCS provider and an unsigned
// Accept-Encoding; every other endpoint keeps the provider Other.
func TestRemoteKeysProvider(t *testing.T) {
	tests := []struct {
		endpoint string
		gcs      bool
	}{
		{"https://storage.googleapis.com", true},
		{"storage.googleapis.com", true},
		{"HTTPS://Storage.GoogleAPIs.com/", true},
		{"https://storage.googleapis.com:443", true},
		{" https://storage.googleapis.com ", true},
		{"https://storage.googleapis.com.example.com", false},
		{"https://notstorage.googleapis.com", false},
		{"https://abc.r2.cloudflarestorage.com", false},
		{"http://127.0.0.1:9000", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.endpoint, func(t *testing.T) {
			items := remoteKeys("DEST", BackupDestination{Endpoint: tt.endpoint, Region: "auto"})
			wantProvider := "Other"
			if tt.gcs {
				wantProvider = "GCS"
			}
			if got := items["RCLONE_CONFIG_DEST_PROVIDER"]; got != wantProvider {
				t.Errorf("PROVIDER = %q, want %q", got, wantProvider)
			}
			sign, hasSign := items["RCLONE_CONFIG_DEST_SIGN_ACCEPT_ENCODING"]
			gzip, hasGzip := items["RCLONE_CONFIG_DEST_USE_ACCEPT_ENCODING_GZIP"]
			if tt.gcs {
				if sign != "false" || gzip != "false" {
					t.Errorf("SIGN_ACCEPT_ENCODING = %q, USE_ACCEPT_ENCODING_GZIP = %q, want both false", sign, gzip)
				}
			} else if hasSign || hasGzip {
				t.Errorf("a non-GCS endpoint got the GCS settings: %v", items)
			}
			if items["RCLONE_CONFIG_DEST_ENDPOINT"] != tt.endpoint {
				t.Errorf("ENDPOINT = %q, want it as typed", items["RCLONE_CONFIG_DEST_ENDPOINT"])
			}
		})
	}
}
