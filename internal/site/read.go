package site

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// unpacker counts what an archive unpacks to, so no input can make Caravana hold more than MaxUnpacked bytes
// however its headers lie.
type unpacker struct {
	total int64
}

// read copies one entry's bytes from r. compressed is what the entry took in the archive (see MaxRatio). A
// header may claim any size, so the bytes are counted as they come: past the total limit, or past the ratio
// once the entry is over ratioFloor, the entry is refused.
func (u *unpacker) read(name string, r io.Reader, compressed func() int64) ([]byte, error) {
	var buf bytes.Buffer
	chunk := make([]byte, 32<<10)
	for {
		n, err := r.Read(chunk)
		buf.Write(chunk[:n])
		u.total += int64(n)
		if u.total > MaxUnpacked {
			return nil, &Error{Entry: name, Reason: fmt.Sprintf("makes the site more than %d MB once unpacked.", MaxUnpacked>>20)}
		}
		if size := int64(buf.Len()); size > ratioFloor && size > MaxRatio*max(compressed(), 1) {
			return nil, &Error{Entry: name, Reason: fmt.Sprintf("unpacks to more than %d times its size in the archive.", MaxRatio)}
		}
		if err == io.EOF {
			return buf.Bytes(), nil
		}
		if err != nil {
			return nil, &Error{Entry: name, Reason: "can't be read from the archive."}
		}
	}
}

// readZip lists the files of a zip.
func readZip(data []byte) ([]entry, []app.Warning, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, &Error{Reason: "The upload looks like a zip, but it can't be read as one."}
	}
	if len(zr.File) > MaxEntries {
		return nil, nil, tooMany()
	}
	var (
		files []entry
		notes []app.Warning
		u     unpacker
	)
	for _, f := range zr.File {
		name, dir, skip, cerr := cleanName(f.Name)
		if cerr != nil {
			return nil, nil, cerr
		}
		mode := f.Mode()
		switch {
		case mode&fs.ModeSymlink != 0:
			return nil, nil, &Error{Entry: f.Name, Reason: "is a symbolic link: a site holds files and folders only."}
		case !dir && !mode.IsRegular() && !mode.IsDir():
			return nil, nil, &Error{Entry: f.Name, Reason: "is not a regular file: a site holds files and folders only."}
		}
		if skip || dir || mode.IsDir() {
			continue
		}
		if inMacMetadata(name) {
			notes = addOnce(notes, macWarning)
			continue
		}
		if f.Flags&1 != 0 {
			return nil, nil, &Error{Entry: f.Name, Reason: "is encrypted: upload a zip without a password."}
		}
		rc, err := f.Open()
		if err != nil {
			return nil, nil, &Error{Entry: f.Name, Reason: "can't be read from the zip."}
		}
		body, err := u.read(f.Name, rc, func() int64 { return int64(f.CompressedSize64) })
		rc.Close()
		if err != nil {
			return nil, nil, err
		}
		files = append(files, entry{name: name, data: body})
	}
	return files, notes, nil
}

// readTarGz lists the files of a tar.gz. The compressed size is the whole archive's, as far as gzip has read.
func readTarGz(data []byte) ([]entry, []app.Warning, error) {
	br := bytes.NewReader(data)
	zr, err := gzip.NewReader(br)
	if err != nil {
		return nil, nil, &Error{Reason: "The upload looks like a gzip file, but it can't be read as one."}
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	var (
		files   []entry
		notes   []app.Warning
		u       unpacker
		entries int
	)
	consumed := func() int64 { return int64(len(data) - br.Len()) }
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, notes, nil
		}
		if err != nil {
			return nil, nil, &Error{Reason: "The upload is a gzip file, but what is inside can't be read as a tar archive."}
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if entries++; entries > MaxEntries {
			return nil, nil, tooMany()
		}
		name, dir, skip, cerr := cleanName(h.Name)
		if cerr != nil {
			return nil, nil, cerr
		}
		switch h.Typeflag {
		case tar.TypeReg:
		case tar.TypeDir:
			dir = true
		case tar.TypeSymlink:
			return nil, nil, &Error{Entry: h.Name, Reason: "is a symbolic link: a site holds files and folders only."}
		case tar.TypeLink:
			return nil, nil, &Error{Entry: h.Name, Reason: "is a hard link: a site holds files and folders only."}
		default:
			return nil, nil, &Error{Entry: h.Name, Reason: "is not a regular file: a site holds files and folders only."}
		}
		if skip || dir {
			continue
		}
		if inMacMetadata(name) {
			notes = addOnce(notes, macWarning)
			continue
		}
		body, err := u.read(h.Name, tr, consumed)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, entry{name: name, data: body})
	}
}

// addOnce appends w unless the list has it.
func addOnce(list []app.Warning, w app.Warning) []app.Warning {
	for _, have := range list {
		if have == w {
			return list
		}
	}
	return append(list, w)
}
