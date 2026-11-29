package site

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// --- Test archives.

// item is one entry of a test archive.
type item struct {
	name string
	data string
	mode fs.FileMode // zip: 0 means a regular file; tar: see typeflag
	tar  byte        // tar typeflag; 0 means a regular file
}

func zipOf(t *testing.T, items ...item) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, it := range items {
		h := &zip.FileHeader{Name: it.name, Method: zip.Deflate}
		if it.mode != 0 {
			h.SetMode(it.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(it.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func tarGzOf(t *testing.T, items ...item) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, it := range items {
		h := &tar.Header{Name: it.name, Size: int64(len(it.data)), Mode: 0o755, Typeflag: tar.TypeReg, ModTime: time.Unix(1700000000, 0), Uname: "someone"}
		if it.tar != 0 {
			h.Typeflag = it.tar
			h.Size = 0
			h.Linkname = it.data
		}
		if strings.HasSuffix(it.name, "/") && it.tar == 0 {
			h.Typeflag, h.Size = tar.TypeDir, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(it.data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func normalize(t *testing.T, data []byte, contentType string) (Archive, error) {
	t.Helper()
	return Normalize(bytes.NewReader(data), contentType)
}

// unpack reads a normalized archive back: the names in order and their content.
func unpack(t *testing.T, a Archive) (names []string, content map[string]string, headers []*tar.Header) {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(a.Bytes))
	if err != nil {
		t.Fatalf("the archive is not gzip: %v", err)
	}
	tr := tar.NewReader(zr)
	content = map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names, content, headers
		}
		if err != nil {
			t.Fatalf("the archive is not a tar: %v", err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		content[h.Name] = string(b)
		headers = append(headers, h)
	}
}

// refused asserts err is a *Error about entry, whose message names it.
func refused(t *testing.T, err error, entry string) *Error {
	t.Helper()
	var se *Error
	if !errors.As(err, &se) {
		t.Fatalf("error = %v (%T), want a *site.Error", err, err)
	}
	if se.Entry != entry {
		t.Errorf("entry = %q, want %q (%v)", se.Entry, entry, se)
	}
	if entry != "" && !strings.Contains(se.Error(), fmt.Sprintf("%q", entry)) {
		t.Errorf("message %q doesn't name the entry %q", se.Error(), entry)
	}
	return se
}

// --- A single HTML file.

func TestNormalizeHTML(t *testing.T) {
	const page = "<!DOCTYPE html>\n<html><body>Hotel</body></html>\n"
	for name, contentType := range map[string]string{
		"with a content type":    "text/html; charset=utf-8",
		"with no content type":   "",
		"with a wrong type":      "application/octet-stream",
		"with a byte-order mark": "",
	} {
		t.Run(name, func(t *testing.T) {
			data := page
			if name == "with a byte-order mark" {
				data = "\xEF\xBB\xBF  \n" + page
			}
			a, err := normalize(t, []byte(data), contentType)
			if err != nil {
				t.Fatal(err)
			}
			names, content, _ := unpack(t, a)
			if !slices.Equal(names, []string{"index.html"}) || content["index.html"] != data {
				t.Errorf("archive holds %v", names)
			}
			if !a.HasIndex || a.Files != 1 || len(a.Warnings) != 0 {
				t.Errorf("HasIndex=%v Files=%d Warnings=%v", a.HasIndex, a.Files, a.Warnings)
			}
		})
	}
}

func TestNormalizeRefusesWhatIsNotASite(t *testing.T) {
	tests := []struct {
		name        string
		data        string
		contentType string
	}{
		{"plain text", "just some words", ""},
		{"json", `{"a": 1}`, "application/json"},
		{"binary", "\x00\x01\x02\x03 PNG", "text/html"},
		{"empty", "", "text/html"},
		{"a bare tar", strings.Repeat("x", 512) + "ustar", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := normalize(t, []byte(tt.data), tt.contentType)
			refused(t, err, "")
		})
	}
	t.Run("text with an html content type is taken as html", func(t *testing.T) {
		if _, err := normalize(t, []byte("hello"), "text/html"); err != nil {
			t.Errorf("a file the client says is HTML is refused: %v", err)
		}
	})
}

func TestNormalizeUploadTooLarge(t *testing.T) {
	_, err := Normalize(io.LimitReader(zeroReader{}, MaxUpload+1), "text/html")
	se := refused(t, err, "")
	if !strings.Contains(se.Error(), "50 MB") {
		t.Errorf("message = %q", se)
	}
	// Exactly the limit is fine to read; what is in it decides the rest.
	_, err = Normalize(io.LimitReader(zeroReader{}, MaxUpload), "")
	refused(t, err, "") // zeros are not a site, but not "too large" either
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestNormalizeReadError(t *testing.T) {
	boom := errors.New("boom")
	_, err := Normalize(io.MultiReader(strings.NewReader("<html>"), errReader{boom}), "")
	if !errors.Is(err, boom) {
		t.Errorf("error = %v, want the reader's error wrapped", err)
	}
	var se *Error
	if errors.As(err, &se) {
		t.Errorf("a failing reader is not a refused site: %v", err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// --- Zip and tar.gz.

// both runs a case for the same files as a zip and as a tar.gz.
func both(t *testing.T, items []item, check func(t *testing.T, a Archive, err error)) {
	t.Helper()
	t.Run("zip", func(t *testing.T) {
		a, err := normalize(t, zipOf(t, items...), "application/zip")
		check(t, a, err)
	})
	t.Run("tar.gz", func(t *testing.T) {
		a, err := normalize(t, tarGzOf(t, items...), "application/gzip")
		check(t, a, err)
	})
}

func TestNormalizeArchive(t *testing.T) {
	files := []item{
		{name: "index.html", data: "<h1>home</h1>"},
		{name: "css/site.css", data: "body{}"},
		{name: "img/logo.svg", data: "<svg/>"},
		{name: "about/index.html", data: "about"},
	}
	both(t, files, func(t *testing.T, a Archive, err error) {
		if err != nil {
			t.Fatal(err)
		}
		names, content, headers := unpack(t, a)
		want := []string{"about/index.html", "css/site.css", "img/logo.svg", "index.html"}
		if !slices.Equal(names, want) {
			t.Errorf("names = %v, want them in byte order: %v", names, want)
		}
		if content["css/site.css"] != "body{}" {
			t.Errorf("content = %v", content)
		}
		if a.Files != 4 || !a.HasIndex || len(a.Warnings) != 0 {
			t.Errorf("Files=%d HasIndex=%v Warnings=%v", a.Files, a.HasIndex, a.Warnings)
		}
		if a.Size != int64(len(a.Bytes)) || len(a.SHA256) != 64 || a.SHA256 != sum(a.Bytes) {
			t.Errorf("Size=%d SHA256=%s", a.Size, a.SHA256)
		}
		// Nothing about where the files came from is in the headers.
		for _, h := range headers {
			if h.Typeflag != tar.TypeReg || h.Mode != 0o644 || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" || !h.ModTime.Equal(time.Unix(0, 0)) {
				t.Errorf("header %+v isn't the normalized one", h)
			}
			if h.Format == tar.FormatPAX || len(h.PAXRecords) != 0 {
				t.Errorf("%s has PAX records %v", h.Name, h.PAXRecords)
			}
		}
	})
}

// The same files are the same archive, whatever order, format or metadata they arrive with (plan D3).
func TestNormalizeIsDeterministic(t *testing.T) {
	a := []item{{name: "index.html", data: "home"}, {name: "css/a.css", data: "a"}, {name: "css/b.css", data: strings.Repeat("b", 5000)}}
	b := []item{a[2], a[0], a[1]}

	var first Archive
	for i, data := range [][]byte{zipOf(t, a...), zipOf(t, b...), tarGzOf(t, a...), tarGzOf(t, b...), tarGzOf(t, a...)} {
		got, err := normalize(t, data, "")
		if err != nil {
			t.Fatalf("input %d: %v", i, err)
		}
		if i == 0 {
			first = got
			continue
		}
		if got.SHA256 != first.SHA256 || !bytes.Equal(got.Bytes, first.Bytes) {
			t.Errorf("input %d gives %s, input 0 gives %s", i, got.SHA256, first.SHA256)
		}
	}
	// A different file is a different archive.
	other, err := normalize(t, zipOf(t, a[0], a[1], item{name: "css/b.css", data: "changed"}), "")
	if err != nil {
		t.Fatal(err)
	}
	if other.SHA256 == first.SHA256 {
		t.Error("a changed file gives the same archive")
	}
}

func TestNormalizeGzipHeader(t *testing.T) {
	a, err := normalize(t, []byte("<html>"), "")
	if err != nil {
		t.Fatal(err)
	}
	b := a.Bytes
	// ID1 ID2, CM deflate, FLG none (no name, no comment, no extra), MTIME 0, OS unknown.
	if b[0] != 0x1f || b[1] != 0x8b || b[2] != 8 || b[3] != 0 || !bytes.Equal(b[4:8], []byte{0, 0, 0, 0}) || b[9] != 255 {
		t.Errorf("gzip header = % x", b[:10])
	}
}

func TestNormalizeLongAndUnicodeNames(t *testing.T) {
	long := strings.Repeat("deep/", 30) + "page.html" // 159 bytes, splits as a USTAR prefix
	veryLong := strings.Repeat("d", 120) + "/" + strings.Repeat("e", 120) + ".html"
	files := []item{
		{name: "index.html", data: "x"},
		{name: "café/ünï.html", data: "unicode"},
		{name: long, data: "long"},
		{name: veryLong, data: "very long"},
	}
	both(t, files, func(t *testing.T, a Archive, err error) {
		if err != nil {
			t.Fatal(err)
		}
		_, content, headers := unpack(t, a)
		for _, f := range files {
			if content[f.name] != f.data {
				t.Errorf("%q = %q, want %q", f.name, content[f.name], f.data)
			}
		}
		for _, h := range headers {
			if h.Format == tar.FormatPAX {
				t.Errorf("%q was written with PAX", h.Name)
			}
		}
	})
}

func TestNormalizeUnwrapsOneFolder(t *testing.T) {
	tests := []struct {
		name  string
		items []item
		want  []string
	}{
		{"one folder", []item{{name: "dist/index.html", data: "a"}, {name: "dist/a/b.css", data: "b"}}, []string{"a/b.css", "index.html"}},
		{"with its folder entry", []item{{name: "dist/"}, {name: "dist/index.html", data: "a"}}, []string{"index.html"}},
		{"with a dot-slash root", []item{{name: "./"}, {name: "./dist/index.html", data: "a"}}, []string{"index.html"}},
		{"only one level", []item{{name: "a/b/index.html", data: "a"}}, []string{"b/index.html"}},
		{"two folders", []item{{name: "a/index.html", data: "a"}, {name: "b/x.html", data: "b"}}, []string{"a/index.html", "b/x.html"}},
		{"a file beside the folder", []item{{name: "index.html", data: "a"}, {name: "css/a.css", data: "b"}}, []string{"css/a.css", "index.html"}},
		{"a single file in the root", []item{{name: "index.html", data: "a"}}, []string{"index.html"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			both(t, tt.items, func(t *testing.T, a Archive, err error) {
				if err != nil {
					t.Fatal(err)
				}
				names, _, _ := unpack(t, a)
				if !slices.Equal(names, tt.want) {
					t.Errorf("names = %v, want %v", names, tt.want)
				}
			})
		})
	}
}

func TestNormalizeWarnsWithoutIndex(t *testing.T) {
	both(t, []item{{name: "about.html", data: "a"}, {name: "css/index.html", data: "not the root"}}, func(t *testing.T, a Archive, err error) {
		if err != nil {
			t.Fatal(err)
		}
		if a.HasIndex {
			t.Error("HasIndex = true for a site with no index.html at its root")
		}
		if len(a.Warnings) != 1 || !strings.Contains(a.Warnings[0].Message, "index.html") || a.Warnings[0].Field != "site" {
			t.Errorf("Warnings = %v", a.Warnings)
		}
	})
}

func TestNormalizeLeavesOutMacMetadata(t *testing.T) {
	both(t, []item{
		{name: "site/index.html", data: "a"},
		{name: "__MACOSX/site/._index.html", data: "fork"},
		{name: "__MACOSX/", data: ""},
	}, func(t *testing.T, a Archive, err error) {
		if err != nil {
			t.Fatal(err)
		}
		names, _, _ := unpack(t, a)
		if !slices.Equal(names, []string{"index.html"}) {
			t.Errorf("names = %v, want the folder unwrapped and __MACOSX gone", names)
		}
		if len(a.Warnings) != 1 || !strings.Contains(a.Warnings[0].Message, "__MACOSX") {
			t.Errorf("Warnings = %v, want one that says what was left out", a.Warnings)
		}
	})
}

func TestNormalizeRefusesEmpty(t *testing.T) {
	both(t, []item{{name: "css/"}, {name: "empty/"}}, func(t *testing.T, a Archive, err error) {
		refused(t, err, "")
	})
	t.Run("empty zip", func(t *testing.T) {
		_, err := normalize(t, zipOf(t), "")
		refused(t, err, "")
	})
}

// Every refusal names the entry (plan D4).
func TestNormalizeRefusals(t *testing.T) {
	ok := item{name: "index.html", data: "fine"}
	tests := []struct {
		name  string
		items []item
		entry string
		// skipZip and skipTar leave out a format that can't hold the entry.
		skipZip, skipTar bool
	}{
		{"absolute path", []item{ok, {name: "/etc/passwd", data: "x"}}, "/etc/passwd", false, false},
		{"parent directory", []item{ok, {name: "../evil.html", data: "x"}}, "../evil.html", false, false},
		{"parent in the middle", []item{ok, {name: "a/../../evil.html", data: "x"}}, "a/../../evil.html", false, false},
		{"parent only", []item{ok, {name: "..", data: "x"}}, "..", false, false},
		{"backslash", []item{ok, {name: `a\b.html`, data: "x"}}, `a\b.html`, false, false},
		{"windows drive", []item{ok, {name: `C:\evil.html`, data: "x"}}, `C:\evil.html`, false, false},
		{"empty part", []item{ok, {name: "a//b.html", data: "x"}}, "a//b.html", false, false},
		{"dot part", []item{ok, {name: "a/./b.html", data: "x"}}, "a/./b.html", false, false},
		{"NUL", []item{ok, {name: "a\x00b.html", data: "x"}}, "a\x00b.html", false, true}, // Go's tar writer can't encode it
		{"not UTF-8", []item{ok, {name: "caf\xe9.html", data: "x"}}, "caf\xe9.html", false, false},
		{"line break", []item{ok, {name: "a\nb.html", data: "x"}}, "a\nb.html", false, false},
		{"escape", []item{ok, {name: "a\x1b[31mb.html", data: "x"}}, "a\x1b[31mb.html", false, false},
		{"DEL", []item{ok, {name: "a\x7fb.html", data: "x"}}, "a\x7fb.html", false, false},
		{"symlink", []item{ok, {name: "link.html", mode: fs.ModeSymlink | 0o777, data: "/etc/passwd", tar: tar.TypeSymlink}}, "link.html", false, false},
		{"hardlink", []item{ok, {name: "hard.html", data: "index.html", tar: tar.TypeLink}}, "hard.html", true, false},
		{"device", []item{ok, {name: "tty", mode: fs.ModeDevice | fs.ModeCharDevice | 0o666, tar: tar.TypeChar}}, "tty", false, false},
		{"fifo", []item{ok, {name: "pipe", mode: fs.ModeNamedPipe | 0o666, tar: tar.TypeFifo}}, "pipe", false, false},
		{"same path twice", []item{ok, {name: "a.css", data: "1"}, {name: "a.css", data: "2"}}, "a.css", false, false},
		{"same path twice after the dot-slash is dropped", []item{ok, {name: "a.css", data: "1"}, {name: "./a.css", data: "2"}}, "a.css", false, false},
		{"same path twice after unwrapping", []item{{name: "dist/a.css", data: "1"}, {name: "dist/a.css", data: "2"}}, "a.css", false, false},
		{"a file inside a file", []item{ok, {name: "a", data: "1"}, {name: "a/b.html", data: "2"}}, "a/b.html", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.skipZip {
				_, err := normalize(t, zipOf(t, tt.items...), "")
				t.Run("zip", func(t *testing.T) { refused(t, err, tt.entry) })
			}
			if !tt.skipTar {
				_, err := normalize(t, tarGzOf(t, tt.items...), "")
				t.Run("tar.gz", func(t *testing.T) { refused(t, err, tt.entry) })
			}
		})
	}
}

func TestNormalizeRefusesAnEncryptedZipEntry(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "secret.html", Method: zip.Store, Flags: 1})
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("x"))
	zw.Close()
	_, err = normalize(t, buf.Bytes(), "")
	refused(t, err, "secret.html")
}

func TestNormalizeRefusesTooManyEntries(t *testing.T) {
	var items []item
	for i := range MaxEntries + 1 {
		items = append(items, item{name: fmt.Sprintf("f/%05d.html", i), data: "x"})
	}
	both(t, items, func(t *testing.T, a Archive, err error) {
		se := refused(t, err, "")
		if !strings.Contains(se.Error(), "entries") {
			t.Errorf("message = %q", se)
		}
	})
	// Exactly the limit is accepted.
	a, err := normalize(t, zipOf(t, items[:MaxEntries]...), "")
	if err != nil || a.Files != MaxEntries {
		t.Errorf("%d entries: Files=%d, err=%v", MaxEntries, a.Files, err)
	}
}

// A file that unpacks to far more than it took is refused where the ratio is passed, and the entry is named.
func TestNormalizeRefusesAZipBomb(t *testing.T) {
	bomb := item{name: "bomb.bin", data: strings.Repeat("\x00", 8<<20)}
	both(t, []item{{name: "index.html", data: "x"}, bomb}, func(t *testing.T, a Archive, err error) {
		se := refused(t, err, "bomb.bin")
		if !strings.Contains(se.Error(), "100 times") {
			t.Errorf("message = %q", se)
		}
	})
	// Under the floor, the same ratio is fine: a small repetitive file isn't a bomb.
	if _, err := normalize(t, zipOf(t, item{name: "index.html", data: strings.Repeat("a", 512<<10)}), ""); err != nil {
		t.Errorf("a repetitive file under 1 MB is refused: %v", err)
	}
}

func TestUnpackerCounts(t *testing.T) {
	t.Run("total", func(t *testing.T) {
		u := unpacker{total: MaxUnpacked - 10}
		_, err := u.read("big.bin", bytes.NewReader(make([]byte, 100)), func() int64 { return 1 << 30 })
		se := refused(t, err, "big.bin")
		if !strings.Contains(se.Error(), "200 MB") {
			t.Errorf("message = %q", se)
		}
	})
	t.Run("a header that lies is not believed", func(t *testing.T) {
		// 2 MB of zeros that claim to have taken 2 MB: the ratio would pass if it trusted the claim, but the
		// claim is what the archive says it took, which is the only number there is. A claim of 1 byte fails.
		u := unpacker{}
		_, err := u.read("zeros", bytes.NewReader(make([]byte, 2<<20)), func() int64 { return 1 })
		refused(t, err, "zeros")
	})
	t.Run("fine", func(t *testing.T) {
		u := unpacker{}
		b, err := u.read("ok", strings.NewReader("hello"), func() int64 { return 5 })
		if err != nil || string(b) != "hello" || u.total != 5 {
			t.Errorf("read = %q, %v, total %d", b, err, u.total)
		}
	})
	t.Run("a read error", func(t *testing.T) {
		u := unpacker{}
		_, err := u.read("broken", errReader{errors.New("x")}, func() int64 { return 1 })
		refused(t, err, "broken")
	})
}

func TestNormalizeBadArchives(t *testing.T) {
	t.Run("truncated zip", func(t *testing.T) {
		z := zipOf(t, item{name: "index.html", data: "x"})
		_, err := normalize(t, z[:len(z)-10], "")
		refused(t, err, "")
	})
	t.Run("gzip that is not a tar", func(t *testing.T) {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		zw.Write([]byte("<html>just a gzipped page"))
		zw.Close()
		_, err := normalize(t, buf.Bytes(), "")
		refused(t, err, "")
	})
	t.Run("garbage after the gzip magic", func(t *testing.T) {
		_, err := normalize(t, []byte{0x1f, 0x8b, 0x08, 0x00, 1, 2, 3}, "")
		refused(t, err, "")
	})
	t.Run("tar.gz cut short", func(t *testing.T) {
		z := tarGzOf(t, item{name: "index.html", data: strings.Repeat("abcdefghij", 5000)})
		_, err := normalize(t, z[:len(z)-30], "")
		if err == nil {
			t.Fatal("a truncated archive is accepted")
		}
	})
}

func TestErrorMessage(t *testing.T) {
	tests := []struct {
		err  *Error
		want string
	}{
		{&Error{Reason: "The upload is empty."}, "The upload is empty."},
		{&Error{Entry: "a/../b", Reason: "climbs out of the site's folder."}, `"a/../b" climbs out of the site's folder.`},
		{&Error{Entry: "line\nbreak\x00", Reason: "x"}, `"line\nbreak\x00" x`},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("Error() = %q, want %q", got, tt.want)
		}
	}
	long := (&Error{Entry: strings.Repeat("é", 200), Reason: "x"}).Error()
	if len(long) > 140 || !strings.Contains(long, "…") {
		t.Errorf("a long entry isn't cut: %d bytes", len(long))
	}
}

// --- Purity.

// internal/site reads bytes and nothing else (plan A1): no network, no files, and nothing of the layers that
// do I/O.
func TestImports(t *testing.T) {
	forbidden := []string{
		"net", "net/http", "os", "io/ioutil", "os/exec", "syscall",
		"github.com/cosmic-chimps/caravana/internal/store",
		"github.com/cosmic-chimps/caravana/internal/service",
		"github.com/cosmic-chimps/caravana/internal/deploy",
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if slices.Contains(forbidden, path) {
				t.Errorf("%s imports %s", name, path)
			}
		}
	}
	_ = os.Getenv // the test itself may use os; the package may not
}
