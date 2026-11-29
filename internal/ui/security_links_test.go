package ui

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoLinkToTheOldSecurityPanel guards a move: an app's image findings are the Security tab
// (/apps/{id}/security), no longer a panel on the Deployments tab. No Go file or template of the console may
// link to the old place, so a new page can't bring the address back.
func TestNoLinkToTheOldSecurityPanel(t *testing.T) {
	old := "deployments" + "#security" // written in two pieces so this file doesn't hold it
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !(strings.HasSuffix(path, ".go") || strings.HasSuffix(path, ".html")) {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), old) {
			t.Errorf("%s links to the Deployments tab's Security panel; the findings are at /apps/{id}/security", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
