package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEqualPathByGOOS(t *testing.T) {
	for _, tt := range []struct {
		goos string
		a, b string
		want bool
	}{
		{"linux", "/a/B", "/a/B", true},
		{"linux", "/a/B", "/a/b", false},
		{"darwin", "/a/B", "/a/b", false},
		{"windows", `C:\Users\Me`, `c:\users\me`, true},
		{"windows", `C:\Users\Me`, `C:\Users\You`, false},
	} {
		if got := equalPath(tt.goos, tt.a, tt.b); got != tt.want {
			t.Errorf("%s %q %q = %v, want %v", tt.goos, tt.a, tt.b, got, tt.want)
		}
	}
}

func TestTrimExtendedPrefix(t *testing.T) {
	for in, want := range map[string]string{
		`\\?\C:\Users\x`:         `C:\Users\x`,
		`\\?\UNC\srv\share\d`:    `\\srv\share\d`,
		`C:\plain`:               `C:\plain`,
		`/unix/path`:             `/unix/path`,
		`\\server\share\already`: `\\server\share\already`,
	} {
		if got := trimExtendedPrefix(in); got != want {
			t.Errorf("trimExtendedPrefix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWithin(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "r", "root")
	for _, tt := range []struct {
		p    string
		want bool
	}{
		{root, true},
		{filepath.Join(root, "a", "b"), true},
		{root + "-other", false},
		{filepath.Dir(root), false},
		{filepath.Join(string(filepath.Separator), "x"), false},
	} {
		if got := Within(tt.p, root); got != tt.want {
			t.Errorf("Within(%q, %q) = %v, want %v", tt.p, root, got, tt.want)
		}
	}
}

func TestSamePathThroughASymlinkAndForMissingPaths(t *testing.T) {
	d := t.TempDir()
	real := filepath.Join(d, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	l := filepath.Join(d, "l")
	if err := os.Symlink(real, l); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if !SamePath(l, real) {
		t.Error("a symlink and its target are the same path")
	}
	if SamePath(l, filepath.Join(d, "nope")) {
		t.Error("a symlink is not an unrelated missing path")
	}
	missing := filepath.Join(d, "m", "..", "m")
	if !SamePath(missing, filepath.Join(d, "m")) {
		t.Error("the same missing path, spelled differently, is the same path")
	}
}

func TestLinkedRootErrorWording(t *testing.T) {
	if got := LinkedRootError("/r", "symlink").Error(); got != "profile root /r is a symlink; configure the real directory" {
		t.Errorf("got %q", got)
	}
}
