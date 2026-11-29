// Package site turns an upload (one HTML file, a zip or a tar.gz) into the archive Caravana keeps for a
// static site (feature 064), and the app that serves it.
//
// It is pure: it reads the bytes it is given and nothing else (no disk, no network, no clock). The same
// files always give the same archive bytes, so the archive's SHA-256 can pin the site the way a digest pins
// an image (constitution III).
package site

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// Limits of an upload (plan D4).
const (
	// MaxUpload is the largest upload in bytes, and the largest packed archive.
	MaxUpload = app.MaxSiteBytes
	// MaxUnpacked is the most the files of a site may add up to, in bytes.
	MaxUnpacked = 200 << 20
	// MaxEntries is the most entries (files and folders) an archive may list.
	MaxEntries = app.MaxSiteFiles
	// MaxRatio is how many times its compressed size an entry may unpack to, once it is over ratioFloor.
	MaxRatio = 100
	// ratioFloor is the size under which the ratio isn't checked: a small, very repetitive file is fine.
	ratioFloor = 1 << 20
)

// IndexName is the file a single HTML upload becomes, and the one a site's address opens.
const IndexName = "index.html"

// Error is a refused upload: one plain sentence, naming the entry that is the problem when there is one.
type Error struct {
	// Entry is the archive entry at fault, as the archive wrote it. Empty when the whole upload is.
	Entry string
	// Reason says what is wrong, without the entry: "climbs out of the site's folder".
	Reason string
}

// Error words the refusal. The entry is quoted, so a name with control characters can't change the line, and
// cut when it is very long.
func (e *Error) Error() string {
	if e.Entry == "" {
		return e.Reason
	}
	return fmt.Sprintf("%s %s", quoteEntry(e.Entry), e.Reason)
}

func quoteEntry(s string) string {
	const max = 100
	if len(s) > max {
		cut := max
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return fmt.Sprintf("%q", s)
}

// Archive is a normalized upload: the bytes Caravana stores and what it knows about them.
type Archive struct {
	// Bytes is the tar.gz (see build): its content depends only on the files.
	Bytes []byte
	// SHA256 is the 64 lowercase hex digits of the SHA-256 of Bytes.
	SHA256 string
	// Size is len(Bytes).
	Size int64
	// Files is how many files the site holds.
	Files int
	// HasIndex says the site has index.html at its root.
	HasIndex bool
	// Warnings are things worth telling the owner that don't stop the deploy.
	Warnings []app.Warning
}

// entry is one file of the upload, with the cleaned path it will have in the site.
type entry struct {
	name string
	data []byte
}

// Normalize reads an upload and returns the archive of its files. contentType is the request's, a hint only:
// the first bytes decide what the upload is (a zip starts with "PK", a gzip with 0x1f 0x8b, and anything else
// has to be an HTML file). It returns a *Error for every refusal; an error from r comes back wrapped.
func Normalize(r io.Reader, contentType string) (Archive, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxUpload+1))
	if err != nil {
		return Archive{}, fmt.Errorf("read the upload: %w", err)
	}
	if len(data) > MaxUpload {
		return Archive{}, &Error{Reason: fmt.Sprintf("The upload is more than %d MB.", MaxUpload>>20)}
	}
	if len(data) == 0 {
		return Archive{}, &Error{Reason: "The upload is empty."}
	}

	var (
		files []entry
		notes []app.Warning
	)
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")) || bytes.HasPrefix(data, []byte("PK\x05\x06")):
		files, notes, err = readZip(data)
	case bytes.HasPrefix(data, []byte{0x1f, 0x8b}):
		files, notes, err = readTarGz(data)
	default:
		files, err = readHTML(data, contentType)
	}
	if err != nil {
		return Archive{}, err
	}
	return finish(files, notes)
}

// finish checks the paths against each other, unwraps a single top-level folder and builds the archive.
func finish(files []entry, notes []app.Warning) (Archive, error) {
	if len(files) == 0 {
		return Archive{}, &Error{Reason: "The upload holds no files."}
	}
	files = unwrap(files)
	if err := checkPaths(files); err != nil {
		return Archive{}, err
	}
	sortEntries(files)

	packed, err := build(files)
	if err != nil {
		return Archive{}, fmt.Errorf("pack the site: %w", err)
	}
	if len(packed) > MaxUpload {
		return Archive{}, &Error{Reason: fmt.Sprintf("The site is more than %d MB once packed.", MaxUpload>>20)}
	}
	a := Archive{Bytes: packed, SHA256: sum(packed), Size: int64(len(packed)), Files: len(files), Warnings: notes}
	for _, f := range files {
		if f.name == IndexName {
			a.HasIndex = true
		}
	}
	if !a.HasIndex {
		a.Warnings = append(a.Warnings, app.Warning{
			Field:   "site",
			Message: "The site has no index.html at its root: its address answers 404 until it has one.",
		})
	}
	return a, nil
}

// readHTML makes the one file of a single-HTML upload. The content type may say it is HTML, or the bytes
// must start like it.
func readHTML(data []byte, contentType string) ([]entry, error) {
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, &Error{Reason: "The upload is not an HTML file, a zip or a tar.gz."}
	}
	hint, _, _ := strings.Cut(strings.ToLower(contentType), ";")
	if strings.TrimSpace(hint) != "text/html" && !looksLikeHTML(data) {
		return nil, &Error{Reason: "The upload is not an HTML file, a zip or a tar.gz."}
	}
	return []entry{{name: IndexName, data: data}}, nil
}

// htmlStarts are what an HTML file may begin with, after a byte-order mark and spaces, in lower case.
var htmlStarts = []string{"<!doctype html", "<html", "<head", "<body", "<meta", "<title", "<!--"}

func looksLikeHTML(data []byte) bool {
	head := data[:min(len(data), 512)]
	head = bytes.TrimPrefix(head, []byte{0xEF, 0xBB, 0xBF})
	head = bytes.ToLower(bytes.TrimLeft(head, " \t\r\n"))
	for _, p := range htmlStarts {
		if bytes.HasPrefix(head, []byte(p)) {
			return true
		}
	}
	return false
}

// cleanName reads an archive entry's name: its path inside the site and whether it names a folder. skip is
// true for the archive's own root ("./"), which holds nothing.
func cleanName(raw string) (name string, dir, skip bool, err *Error) {
	switch {
	case raw == "":
		return "", false, false, &Error{Entry: raw, Reason: "has an empty name."}
	case strings.ContainsRune(raw, 0):
		return "", false, false, &Error{Entry: raw, Reason: "has a NUL byte in its name."}
	case strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		// A line break or an escape in a name would break anything that lists the files a line each.
		return "", false, false, &Error{Entry: raw, Reason: "has a control character (a line break, a tab, an escape) in its name."}
	case !utf8.ValidString(raw):
		return "", false, false, &Error{Entry: raw, Reason: "has a name that isn't UTF-8 text."}
	case strings.Contains(raw, `\`):
		return "", false, false, &Error{Entry: raw, Reason: "has a backslash in its name."}
	}
	name = raw
	for strings.HasPrefix(name, "./") {
		name = name[2:]
	}
	if name == "" || name == "." {
		return "", true, true, nil
	}
	if strings.HasPrefix(name, "/") {
		return "", false, false, &Error{Entry: raw, Reason: "has an absolute path: a site's files stay inside its folder."}
	}
	if strings.HasSuffix(name, "/") {
		dir = true
		name = strings.TrimSuffix(name, "/")
	}
	for part := range strings.SplitSeq(name, "/") {
		switch part {
		case "":
			return "", false, false, &Error{Entry: raw, Reason: "has an empty part in its path."}
		case "..":
			return "", false, false, &Error{Entry: raw, Reason: "climbs out of the site's folder."}
		case ".":
			return "", false, false, &Error{Entry: raw, Reason: "has a . part in its path."}
		}
	}
	return name, dir, false, nil
}

// macMetadata is the folder macOS's archive tool adds beside the files, with a copy of their resource forks.
const macMetadata = "__MACOSX"

// inMacMetadata reports whether name is in that folder.
func inMacMetadata(name string) bool {
	return name == macMetadata || strings.HasPrefix(name, macMetadata+"/")
}

var macWarning = app.Warning{Field: "site", Message: "The archive's " + macMetadata + " folder (macOS metadata) was left out."}

// unwrap removes the one top-level folder every file is in, so a zip of "dist/" serves like a zip of its
// content. It only unwraps when every file is inside the same folder.
func unwrap(files []entry) []entry {
	first, _, found := strings.Cut(files[0].name, "/")
	if !found {
		return files
	}
	for _, f := range files {
		top, _, inside := strings.Cut(f.name, "/")
		if !inside || top != first {
			return files
		}
	}
	out := make([]entry, len(files))
	for i, f := range files {
		out[i] = entry{name: strings.TrimPrefix(f.name, first+"/"), data: f.data}
	}
	return out
}

// checkPaths refuses two files at one path and a path that is both a file and a folder: unpacking such an
// archive would fail or lose one.
func checkPaths(files []entry) error {
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		if seen[f.name] {
			return &Error{Entry: f.name, Reason: "is in the archive twice."}
		}
		seen[f.name] = true
	}
	for _, f := range files {
		for i := 0; i < len(f.name); i++ {
			if f.name[i] != '/' {
				continue
			}
			if dir := f.name[:i]; seen[dir] {
				return &Error{Entry: f.name, Reason: fmt.Sprintf("is inside %s, which is a file.", quoteEntry(dir))}
			}
		}
	}
	return nil
}

// tooMany is the refusal of an archive that lists more than MaxEntries entries.
func tooMany() error {
	return &Error{Reason: fmt.Sprintf("The archive has more than %d entries.", MaxEntries)}
}

// ErrNotASite is returned by Apply for an app that isn't a static site.
var ErrNotASite = errors.New("the app is not a static site")
