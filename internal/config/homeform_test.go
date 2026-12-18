package config

import (
	"path/filepath"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

// HomeForm must give back, through the loader's own expansion, the path it was
// given; where "~/..." would not, it writes the absolute path.
func TestHomeFormRoundTripsAtAFilesystemRoot(t *testing.T) {
	sep := string(filepath.Separator)
	top := filepath.VolumeName(h) + sep // "/" on Unix, "C:\" on Windows
	for _, tc := range []struct{ name, root, home, want string }{
		{"dot dir under a root home", top + ".claude", top, "~/.claude"},
		{"plain dir under a root home", top + "x", top, "~/x"},
		{"root home itself", top, top, "~"},
		{"nested under a root home", filepath.Join(top, "a", "b"), top, "~/a/b"},
		{"normal home", filepath.Join(h, ".claude"), h, "~/.claude"},
		{"path equal to home", h, h, "~"},
		{"home with a trailing separator", filepath.Join(h, "x"), h + sep, "~/x"},
		{"sibling sharing the home prefix", h + "ice" + sep + ".claude", h, h + "ice" + sep + ".claude"},
		{"unrelated path", testutil.Abs("/elsewhere/x"), h, testutil.Abs("/elsewhere/x")},
	} {
		got := HomeForm(tc.root, tc.home)
		if got != tc.want {
			t.Errorf("%s: HomeForm(%q, %q)=%q want %q", tc.name, tc.root, tc.home, got, tc.want)
		}
		if back := ExpandHome(got, tc.home); filepath.Clean(back) != filepath.Clean(tc.root) {
			t.Errorf("%s: %q expands to %q, not back to %q", tc.name, got, back, tc.root)
		}
	}
}

// The Windows drive root cannot be built on every host, so the part of the
// logic that differs, the prefix a path must start with, is a pure function.
func TestHomePrefixHandlesRootsAndTrailingSeparators(t *testing.T) {
	for _, tc := range []struct {
		home string
		sep  byte
		want string
	}{
		{"/", '/', "/"},
		{`C:\`, '\\', `C:\`},
		{"/home/al", '/', "/home/al/"},
		{`C:\Users\al`, '\\', `C:\Users\al\`},
		{"/home/al/", '/', "/home/al/"},
	} {
		if got := homePrefix(tc.home, tc.sep); got != tc.want {
			t.Errorf("homePrefix(%q)=%q want %q", tc.home, got, tc.want)
		}
	}
}
