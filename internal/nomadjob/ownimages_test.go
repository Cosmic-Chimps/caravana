package nomadjob

import "testing"

// Every default Caravana pins is in the list, once, and a role's Image is never also one of its Past pins.
func TestOwnImagesListsEveryDefault(t *testing.T) {
	defaults := map[string]string{
		"DefaultStaticImage":  DefaultStaticImage,
		"DefaultBackupImage":  DefaultBackupImage,
		"DefaultNamesImage":   DefaultNamesImage,
		"DefaultLingerImage":  DefaultLingerImage,
		"DefaultSQLiteImage":  DefaultSQLiteImage,
		"DefaultScannerImage": DefaultScannerImage,
		"DefaultBuilderImage": DefaultBuilderImage,
		"DefaultGitImage":     DefaultGitImage,
	}
	listed := map[string]bool{}
	for _, o := range OwnImages() {
		listed[o.Image] = true
	}
	for name, img := range defaults {
		if !listed[img] {
			t.Errorf("%s is not in OwnImages()", name)
		}
	}
	if got, want := len(OwnImages()), len(defaults); got != want {
		t.Errorf("OwnImages() has %d entries, want %d (one per default)", got, want)
	}
}

func TestOwnImagesAreWellFormed(t *testing.T) {
	seen := map[string]string{}
	roles := map[string]bool{}
	for _, o := range OwnImages() {
		if o.Role == "" || o.Name == "" || o.Follows == "" {
			t.Errorf("%+v: Role, Name and Follows are required", o)
		}
		if roles[o.Role] {
			t.Errorf("role %q appears twice", o.Role)
		}
		roles[o.Role] = true
		for _, ref := range append([]string{o.Image}, o.Past...) {
			d := ImageDigest(ref)
			if d == "" {
				t.Errorf("%s: %q has no sha256 digest", o.Role, ref)
				continue
			}
			if other, dup := seen[d]; dup {
				t.Errorf("digest %s is in %s and in %s", d, other, o.Role)
			}
			seen[d] = o.Role
		}
	}
}

func TestOwnImageOf(t *testing.T) {
	static := OwnImages()[0]
	const digest = "sha256:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tests := []struct {
		name string
		ref  string
		role string
	}{
		{"the current pin", DefaultStaticImage, OwnRoleStatic},
		{"the same digest under another name", "docker.io/library/caddy@" + ImageDigest(DefaultStaticImage), OwnRoleStatic},
		{"a tag beside the digest", "caddy:2-alpine@" + ImageDigest(DefaultStaticImage), OwnRoleStatic},
		{"Caddy's official image, the pin before Caravana's own", "caddy@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0", OwnRoleStatic},
		{"a helper", DefaultBackupImage, OwnRoleBackup},
		{"the owner's own caddy", "caddy@" + digest, ""},
		{"a floating tag", "caddy:2-alpine", ""},
		{"empty", "", ""},
		{"a digest that isn't sha256", "caddy@sha512:abc", ""},
	}
	for _, tc := range tests {
		got, ok := OwnImageOf(tc.ref)
		if ok != (tc.role != "") || got.Role != tc.role {
			t.Errorf("%s: OwnImageOf(%q) = %q, %v; want role %q", tc.name, tc.ref, got.Role, ok, tc.role)
		}
	}
	if static.Role != OwnRoleStatic {
		t.Fatalf("the first entry is %q, the tests above assume static", static.Role)
	}
}

// A Past pin is Caravana's too, under its role.
func TestMatchOwnImagePast(t *testing.T) {
	past := "caddy@sha256:" + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	list := []OwnImage{{Role: OwnRoleStatic, Image: DefaultStaticImage, Past: []string{past}}}
	got, ok := matchOwnImage(list, "ghcr.io/x/y@"+ImageDigest(past))
	if !ok || got.Role != OwnRoleStatic {
		t.Errorf("a past pin: got %q, %v", got.Role, ok)
	}
}

func TestShortImage(t *testing.T) {
	tests := map[string]string{
		"caddy@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0": "caddy@003a97808e78",
		"ghcr.io/cosmic-chimps/caravana-static@sha256:1a2b3c4d5e6f7a8b9c0d":             "caravana-static@1a2b3c4d5e6f",
		"caddy:2-alpine@sha256:003a97808e781aa9":                                        "caddy@003a97808e78",
		"caddy:2-alpine":                                                                "caddy:2-alpine",
		"":                                                                              "",
	}
	for in, want := range tests {
		if got := ShortImage(in); got != want {
			t.Errorf("ShortImage(%q) = %q, want %q", in, got, want)
		}
	}
}
