//go:build unix

package fsutil

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadableByOthersDescribesAnExistingDirectoryOnUnix(t *testing.T) {
	d := t.TempDir()
	mk := func(name string, mode os.FileMode) string {
		p := filepath.Join(d, name)
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if got := ReadableByOthers(mk("private", 0o700)); got != "" {
		t.Errorf("a private directory is fine: %q", got)
	}
	for name, mode := range map[string]os.FileMode{"world": 0o755, "group": 0o750, "groupwrite": 0o770, "other-x": 0o701} {
		got := ReadableByOthers(mk(name, mode))
		if want := fmt.Sprintf("group or other users (mode %04o)", mode); !strings.Contains(got, want) {
			t.Errorf("%s: %q, want it to contain %q", name, got, want)
		}
	}
	if got := ReadableByOthers(filepath.Join(d, "missing")); got != "" {
		t.Errorf("a directory that does not exist yet has nothing to warn about: %q", got)
	}
	if got := ReadableByOthers(filepath.Join(d, "private")); got != "" {
		t.Errorf("checking must not change the directory: %q", got)
	}
}

func TestDescribeUnixOwnerAndMode(t *testing.T) {
	cases := []struct {
		name  string
		mode  fs.FileMode
		owner uint32
		me    int
		want  string // "" means no warning
	}{
		{"private and mine", 0o700, 501, 501, ""},
		{"readable by the group", 0o750, 501, 501, "group or other users (mode 0750)"},
		{"world readable", 0o755, 501, 501, "group or other users (mode 0755)"},
		{"private but owned by someone else", 0o700, 0, 501, "its owner, uid 0, who is not you"},
		{"shared and owned by someone else", 0o755, 0, 501, "its owner, uid 0, who is not you, and group or other users (mode 0755)"},
	}
	for _, tc := range cases {
		if got := describeUnix(tc.mode, tc.owner, tc.me); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
