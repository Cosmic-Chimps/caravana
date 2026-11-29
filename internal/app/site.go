package app

import "fmt"

// Static sites (feature 064). The owner uploads a page or an archive; Caravana keeps a normalized
// archive of it in one of the installation's backup destinations and serves it with Caddy. The app is
// an ordinary one (constitution II): one service whose image is Caddy, a Caddyfile as a content file,
// and a Site that pins the archive the way a digest pins an image.

// SourceSite is an app normalized from an uploaded static site.
const SourceSite SourceKind = "site"

// SiteTaskName is the prestart task Caravana adds to the group of a service with a Site: it fetches the
// archive from the destination and unpacks it where Caddy serves from. A service can't take the name.
const SiteTaskName = "caravana-site"

// Limits of a site.
const (
	// MaxSiteBytes is the largest upload, and the largest normalized archive, in bytes.
	MaxSiteBytes = 50 << 20
	// MaxSiteFiles is the most files a site holds.
	MaxSiteFiles = 10000
)

// Site says which archive a service serves and where it is kept. It is the pin of an uploaded site:
// the archive is named by its SHA-256, so the same definition always serves the same files.
type Site struct {
	// Archive is the SHA-256 of the normalized archive, 64 lowercase hex digits.
	Archive string `json:"archive"`
	// Size is the archive's size in bytes, 1 to MaxSiteBytes.
	Size int64 `json:"size"`
	// Files is how many files the site holds, 1 to MaxSiteFiles.
	Files int `json:"files"`
	// Destination is the name of the backup destination the archive is kept in.
	Destination string `json:"destination"`
	// SinglePage says every path the site has no file for serves /index.html (a single-page app).
	SinglePage bool `json:"singlePage,omitzero"`
}

// validateSite checks the Site of each service that has one, and that an app with a site is that one
// service: the site is what the app serves. It runs after the services' own checks. It doesn't read
// Source (constitution II): the source kind only records where the app came from.
func validateSite(a App) error {
	for i, svc := range a.Services {
		if svc.Site == nil {
			continue
		}
		if len(a.Services) != 1 {
			return NewFieldError("services", "an app that serves a static site is one service, and this one has %d", len(a.Services))
		}
		field := fmt.Sprintf("services[%d].site", i)
		s := svc.Site
		switch {
		case !validSiteArchive(s.Archive):
			return NewFieldError(field+".archive", "%q must be 64 lowercase hex digits, the SHA-256 of the archive", s.Archive)
		case s.Size < 1 || s.Size > MaxSiteBytes:
			return NewFieldError(field+".size", "is %d bytes; it is between 1 and %d", s.Size, MaxSiteBytes)
		case s.Files < 1 || s.Files > MaxSiteFiles:
			return NewFieldError(field+".files", "is %d; it is between 1 and %d", s.Files, MaxSiteFiles)
		case !ValidLabel(s.Destination):
			return NewFieldError(field+".destination", "%q must be the name of a backup destination: 1 to 32 lowercase letters, digits or hyphens, starting and ending with a letter or digit", s.Destination)
		}
	}
	return nil
}

// validSiteArchive reports whether s is 64 lowercase hex digits.
func validSiteArchive(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// HasSite reports whether a serves an uploaded static site: one of its services has a Site.
func (a App) HasSite() bool {
	for _, svc := range a.Services {
		if svc.Site != nil {
			return true
		}
	}
	return false
}

// Clone is a copy of s that shares nothing with it.
func (s *Site) Clone() *Site {
	if s == nil {
		return nil
	}
	c := *s
	return &c
}
