package app

import (
	"encoding/json"
	"fmt"
	"slices"
)

// ImagesOnlyChange says whether next is stored with nothing changed but the images of its
// services: the change a deploy-level person may make (feature 053). The same services in the same
// order, and every other field equal. When it isn't, field names a thing that differs (the first, alphabetically), in
// the API's own words ("services[0].env", "services", "name"), so the refusal can say what needs
// more than deploy.
//
// A service's site (feature 064) is the same kind of artifact as an image: a new archive is a new
// version of the same site, so site.archive, site.size and site.files may differ. Where the archive is
// kept (site.destination) and whether the site is a single-page app (site.singlePage) may not.
//
// The comparison is on the JSON the API and the store use, so a field left out and one sent empty
// are the same, as they are everywhere else. An image that is the same is "no change" too: a
// deploy of the stored app as it is passes.
func ImagesOnlyChange(stored, next App) (field string, ok bool) {
	a, err1 := fields(stored)
	b, err2 := fields(next)
	if err1 != nil || err2 != nil {
		return "", false // an app that can't be encoded is not stored with one change: refuse
	}
	for _, key := range unionKeys(a, b) {
		if key == "services" {
			continue
		}
		if string(a[key]) != string(b[key]) {
			return key, false
		}
	}
	if len(stored.Services) != len(next.Services) {
		return "services", false
	}
	for i := range stored.Services {
		sa, err1 := fields(stored.Services[i])
		sb, err2 := fields(next.Services[i])
		if err1 != nil || err2 != nil {
			return fmt.Sprintf("services[%d]", i), false
		}
		for _, key := range unionKeys(sa, sb) {
			if key == "image" {
				continue
			}
			if key == "site" && sameSiteSettings(sa[key], sb[key]) {
				continue
			}
			if string(sa[key]) != string(sb[key]) {
				return fmt.Sprintf("services[%d].%s", i, key), false
			}
		}
	}
	return "", true
}

// sameSiteSettings reports whether two encoded sites differ in nothing but the archive they name, its
// size and its file count. Either may be nil (no site).
func sameSiteSettings(a, b json.RawMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ma, mb := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if json.Unmarshal(a, &ma) != nil || json.Unmarshal(b, &mb) != nil {
		return false
	}
	for _, m := range []map[string]json.RawMessage{ma, mb} {
		delete(m, "archive")
		delete(m, "size")
		delete(m, "files")
	}
	for _, k := range unionKeys(ma, mb) {
		if string(ma[k]) != string(mb[k]) {
			return false
		}
	}
	return true
}

// fields is v's JSON object as raw values by key.
func fields(v any) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// unionKeys is the keys of both maps, sorted, so the first difference is the same every time.
func unionKeys(a, b map[string]json.RawMessage) []string {
	seen := map[string]bool{}
	var keys []string
	for _, m := range []map[string]json.RawMessage{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	slices.Sort(keys)
	return keys
}
