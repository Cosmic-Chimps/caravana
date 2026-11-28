package apiclient

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestImports: the client is an API client only (constitution V). It may not
// import the service, the store, the deploy engine, the translator or anything
// of Nomad's. The one Caravana package it may use is internal/app.
func TestImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	const module = "github.com/cosmic-chimps/caravana/"
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(path, "nomad") {
				t.Errorf("%s imports %s: Nomad is reached through the API only", name, path)
			}
			if rest, ok := strings.CutPrefix(path, module); ok && rest != "internal/app" {
				t.Errorf("%s imports %s: this package is an API client only", name, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("found no source files to check")
	}
}
