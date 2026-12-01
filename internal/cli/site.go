package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
	"github.com/cosmic-chimps/caravana/internal/app"
)

// Static sites (feature 064): `caravana deploy <app> --site <file|folder>` uploads one HTML file, a zip or a
// tar.gz, or a folder the command packs into a tar.gz, with deploySite.

// maxSiteUnpacked is the most a folder may hold before it is packed: what the API unpacks, 200 MB. The command
// refuses a bigger folder early, so it doesn't pack gigabytes into memory for the API to turn down.
const maxSiteUnpacked = 200 << 20

// siteUpload is what --site names, ready to send.
type siteUpload struct {
	data        []byte
	contentType string
}

// siteContentType is the Content-Type of a site file, from its name. ok is false for a name the API's
// inputs don't have: one HTML file, a zip or a tar.gz.
func siteContentType(name string) (string, bool) {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".html"), strings.HasSuffix(lower, ".htm"):
		return "text/html", true
	case strings.HasSuffix(lower, ".zip"):
		return "application/zip", true
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "application/gzip", true
	}
	return "", false
}

// readSite reads what --site names: a file as it is, or a folder packed into a tar.gz. It refuses an upload over
// the API's 50 MB before reading it all.
func (x *invocation) readSite(path string) (siteUpload, error) {
	if x.Stat != nil {
		info, err := x.Stat(path)
		if err != nil {
			return siteUpload{}, apiclient.InvalidInputf("%v", err)
		}
		if info.IsDir() {
			if x.DirFS == nil {
				return siteUpload{}, apiclient.InvalidInputf("%s is a folder, and this command can't read folders here", path)
			}
			data, err := packSite(x.DirFS(path))
			if err != nil {
				return siteUpload{}, apiclient.InvalidInputf("%s: %v", path, err)
			}
			return siteUpload{data: data, contentType: "application/gzip"}, nil
		}
		if info.Size() > app.MaxSiteBytes {
			return siteUpload{}, apiclient.InvalidInputf("%s is %d MB, more than the %d MB a site may be", path, info.Size()>>20, app.MaxSiteBytes>>20)
		}
	}
	contentType, ok := siteContentType(path)
	if !ok {
		return siteUpload{}, apiclient.InvalidInputf("%s: --site takes a .html, .htm, .zip, .tar.gz or .tgz file, or a folder", path)
	}
	data, err := x.ReadFile(path)
	if err != nil {
		return siteUpload{}, apiclient.InvalidInputf("%v", err)
	}
	if len(data) > app.MaxSiteBytes {
		return siteUpload{}, apiclient.InvalidInputf("%s is %d MB, more than the %d MB a site may be", path, len(data)>>20, app.MaxSiteBytes>>20)
	}
	return siteUpload{data: data, contentType: contentType}, nil
}

// packSite packs the regular files of a folder into a tar.gz, with the folder's own layout (the API unwraps a
// single top-level folder and normalizes the rest). A link or any other kind of entry is refused by name: a
// site is files and folders only.
func packSite(fsys fs.FS) ([]byte, error) {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(gz)
	files := 0
	var unpacked int64
	err = fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." || d.IsDir() {
			return nil // folders are implied by the names of the files in them
		}
		if !d.Type().IsRegular() {
			kind := "special file"
			if d.Type()&fs.ModeSymlink != 0 {
				kind = "symbolic link"
			}
			return fmt.Errorf("%s is a %s: a site is files and folders only", name, kind)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files++
		unpacked += info.Size()
		switch {
		case files > app.MaxSiteFiles:
			return fmt.Errorf("the folder holds more than %d files, the most a site may have", app.MaxSiteFiles)
		case unpacked > maxSiteUnpacked:
			return fmt.Errorf("the folder is more than %d MB unpacked, the most a site may be", maxSiteUnpacked>>20)
		case buf.Len() > app.MaxSiteBytes:
			return fmt.Errorf("the folder packs to more than %d MB, the most a site may be", app.MaxSiteBytes>>20)
		}
		f, err := fsys.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: info.Size(), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		if _, err := io.CopyN(tw, f, info.Size()); err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if files == 0 {
		return nil, fmt.Errorf("the folder holds no files")
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > app.MaxSiteBytes {
		return nil, fmt.Errorf("the folder packs to %d MB, more than the %d MB a site may be", buf.Len()>>20, app.MaxSiteBytes>>20)
	}
	return buf.Bytes(), nil
}

// siteChoices are what the command line says about the site beside its files.
type siteChoices struct {
	singlePage  *bool // nil when --single-page wasn't given
	destination string
	domain      string
}

func (c siteChoices) query() url.Values {
	q := url.Values{}
	if c.singlePage != nil {
		q.Set("singlePage", fmt.Sprint(*c.singlePage))
	}
	if c.destination != "" {
		q.Set("destination", c.destination)
	}
	if c.domain != "" {
		q.Set("domain", c.domain)
	}
	return q
}

// deploySite uploads the site and deploys it. It reads the app first: one that exists is changed on the revision
// read (If-Match, once more if it changed in between), one that doesn't is made (If-None-Match: *).
func (x *invocation) deploySite(ctx context.Context, appID string, up siteUpload, c siteChoices, origin map[string]string) (*apiclient.Reply, error) {
	r, err := x.deploySiteOnce(ctx, appID, up, c, origin)
	if apiclient.IsAppChanged(err) {
		return x.deploySiteOnce(ctx, appID, up, c, origin)
	}
	return r, err
}

func (x *invocation) deploySiteOnce(ctx context.Context, appID string, up siteUpload, c siteChoices, origin map[string]string) (*apiclient.Reply, error) {
	var condition map[string]string
	rec, err := x.client.Do(ctx, apiclient.Call{Op: apiclient.OpGetApp, Params: []string{"id", appID}})
	switch {
	case err == nil:
		revision, err := apiclient.Revision(rec.Body)
		if err != nil {
			return nil, err
		}
		condition = apiclient.IfMatchHeader(revision)
	case apiclient.IsNotFound(err):
		condition = map[string]string{"If-None-Match": "*"}
	default:
		return nil, err
	}
	return x.client.Do(ctx, apiclient.Call{Op: apiclient.OpDeploySite, Params: []string{"id", appID}, Query: c.query(),
		Bytes: up.data, ContentType: up.contentType, Timeout: apiclient.UploadTimeout, Header: merged(condition, origin)})
}
