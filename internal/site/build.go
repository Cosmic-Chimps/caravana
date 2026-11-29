package site

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"
)

// sortEntries puts the files in the byte order of their paths.
func sortEntries(files []entry) {
	slices.SortFunc(files, func(a, b entry) int { return strings.Compare(a.name, b.name) })
}

// build packs files, already in byte order of their paths, into the archive Caravana stores. Nothing in it
// depends on where the files came from, so the same files give the same bytes (plan D3):
//   - no folders (they are implied by the paths), every file mode 0644, owner 0:0 with no names, modified at
//     the Unix epoch;
//   - USTAR headers, or GNU long names where a path doesn't fit one (a path with non-ASCII letters, or over 100
//     bytes); never PAX, which carries extra time fields;
//   - a gzip header with no name and no time, at the best compression.
//
// The same Go version gives the same bytes; a later Go's deflate may differ, which would give the same files a
// new archive (and so a new deployment) once.
func build(files []entry) ([]byte, error) {
	var out bytes.Buffer
	zw, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(zw)
	for _, f := range files {
		h := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     f.name,
			Size:     int64(len(f.data)),
			Mode:     0o644,
			ModTime:  time.Unix(0, 0),
			Format:   tar.FormatGNU,
		}
		if ustarFits(f.name) {
			h.Format = tar.FormatUSTAR
		}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// ustarFits reports whether a USTAR header can hold name: ASCII, and at most 100 bytes, or split at a "/"
// into a prefix of at most 155 bytes and a name of at most 100.
func ustarFits(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] >= 0x80 {
			return false
		}
	}
	if len(name) <= 100 {
		return true
	}
	for i := 0; i < len(name); i++ {
		if name[i] == '/' && i <= 155 && len(name)-i-1 <= 100 && len(name)-i-1 > 0 {
			return true
		}
	}
	return false
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
