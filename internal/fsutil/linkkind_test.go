package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkKindOfPlainPathsIsEmpty(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "f")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{d, f, filepath.Join(d, "missing")} {
		if got := LinkKind(p); got != "" {
			t.Errorf("%s: %q", filepath.Base(p), got)
		}
	}
}

func TestLinkKindOfASymlinkIsSymlink(t *testing.T) {
	d := t.TempDir()
	l := filepath.Join(d, "l")
	if err := os.Symlink(d, l); err != nil {
		t.Skipf("symbolic links are not available here: %v", err)
	}
	if got := LinkKind(l); got != KindSymlink {
		t.Errorf("got %q", got)
	}
}
