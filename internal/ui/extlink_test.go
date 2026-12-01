package ui

import (
	"bytes"
	"html/template"
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestExtKeepsTheIconWithTheTextsEnd(t *testing.T) {
	for _, c := range []struct{ text, lead, tail string }{
		{"run", "", "run"},
		{"how", "", "how"},
		{"abcd", "", "abcd"},
		{"lacalabaza.xyz", "lacalabaza", ".xyz"},
		{"CVE-2024-0001", "CVE-2024-", "0001"},
		{"Release notes on GitHub", "Release notes on ", "GitHub"},
		{"héllo-wörld", "héllo-w", "örld"},
		{"", "", ""},
	} {
		l := ext("https://x.example", c.text)
		if l.Lead != c.lead || l.Tail != c.tail {
			t.Errorf("ext(%q) = %q + %q, want %q + %q", c.text, l.Lead, l.Tail, c.lead, c.tail)
		}
		if l.Lead+l.Tail != c.text {
			t.Errorf("ext(%q) lost text: %q", c.text, l.Lead+l.Tail)
		}
	}
	l := ext("https://x.example", "x", "cv-domain", "a title")
	if l.Class != "cv-domain" || l.Title != "a title" {
		t.Errorf("class and title = %q, %q", l.Class, l.Title)
	}
}

// The partial draws a new tab with no opener and no referrer, the icon inside the span that
// keeps it with the text's end, and the words for screen readers.
func TestExtPartial(t *testing.T) {
	tmpl := template.Must(template.New("t").Funcs(template.FuncMap{"icon": icon, "ext": ext}).ParseFS(templatesFS, "templates/parts.html"))
	template.Must(tmpl.Parse(`{{define "page"}}{{template "ext" (ext "https://www.lacalabaza.xyz" "www.lacalabaza.xyz" "cv-domain")}}{{end}}`))
	var b bytes.Buffer
	if err := tmpl.ExecuteTemplate(&b, "page", nil); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	want := `<a href="https://www.lacalabaza.xyz" class="cv-ext cv-domain" target="_blank" rel="noopener noreferrer"><span class="cv-ext-lead">www.lacalabaza</span><span class="cv-ext-end">.xyz` + string(icon("external-link", 12)) + `</span><span class="sr-only"> (opens in a new tab)</span></a>`
	if got != want {
		t.Errorf("ext partial:\n got %s\nwant %s", got, want)
	}
}

// Every link whose target is outside the console goes through the "ext" partial: a literal
// http(s) address, an app's address ({{.URL}}), a CI run ({{.Run}}) or any link that opens a new
// tab. Links inside the console keep opening in place, so only these are checked.
func TestLinksOutOfTheConsoleGoThroughExt(t *testing.T) {
	// Links already drawn as an icon or a button that names what it opens: the designer's ruling
	// keeps them as they are (the icon is the whole link, or the button's own).
	kept := map[string]string{
		`<a href="{{.URL}}" class="cv-iconlink" aria-label="Open {{.URL}} (opens in a new tab)" target="_blank" rel="noopener noreferrer">`: "domains.html: the row's open icon",
		`<a href="{{.}}" class="cv-btn cv-btn-ghost cv-btn-sm" target="_blank" rel="noopener noreferrer">`:                                  "previews.html: the Open button",
	}
	tag := regexp.MustCompile(`<a\b[^>]*>`)
	outside := regexp.MustCompile(`href="(https?://|\{\{\s*[$\w.]*\.(URL|Run|Upstream|GuideHref)\s*\}\})`)
	define := regexp.MustCompile(`\{\{define "ext"\}\}.*?\{\{end\}\}`)
	seen := map[string]bool{}
	err := fs.WalkDir(templatesFS, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		raw, err := fs.ReadFile(templatesFS, path)
		if err != nil {
			return err
		}
		src := define.ReplaceAllString(string(raw), "")
		for _, a := range tag.FindAllString(src, -1) {
			if !outside.MatchString(a) && !strings.Contains(a, `target="_blank"`) {
				continue
			}
			if _, ok := kept[a]; ok {
				seen[a] = true
				continue
			}
			t.Errorf("%s: %s leaves the console without the \"ext\" partial", path, a)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for a, why := range kept {
		if !seen[a] {
			t.Errorf("kept link no longer found (%s): %s", why, a)
		}
	}
}

// extHTML is the "ext" partial's markup for a link, as the pages draw it, for the tests that look
// for one. The texts and addresses tests pass hold nothing an attribute would escape differently.
func extHTML(href, text string, opts ...string) string {
	l := ext(href, text, opts...)
	class := "cv-ext"
	if l.Class != "" {
		class += " " + l.Class
	}
	var b strings.Builder
	b.WriteString(`<a href="` + template.HTMLEscapeString(href) + `" class="` + class + `"`)
	if l.Title != "" {
		b.WriteString(` title="` + template.HTMLEscapeString(l.Title) + `"`)
	}
	b.WriteString(` target="_blank" rel="noopener noreferrer">`)
	if l.Lead != "" {
		b.WriteString(`<span class="cv-ext-lead">` + template.HTMLEscapeString(l.Lead) + `</span>`)
	}
	b.WriteString(`<span class="cv-ext-end">` + template.HTMLEscapeString(l.Tail) + string(icon("external-link", 12)) + `</span><span class="sr-only"> (opens in a new tab)</span></a>`)
	return b.String()
}
