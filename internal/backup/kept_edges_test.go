package backup

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestRestoreDoesNotPutALinkBackInAKeptDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file symlinks")
	}
	d := t.TempDir()
	state, root := filepath.Join(d, "state"), filepath.Join(d, "root")
	ext := filepath.Join(root, "ext")
	putFile(t, filepath.Join(ext, "a"), "a", 0o644)
	l := filepath.Join(ext, "l")
	must(t, os.Symlink("a", l))
	m, err := Create(state, "work", t0, []Target{{Path: ext, Dir: true, Keep: true}}, "v")
	must(t, err)
	must(t, os.Remove(l))
	putFile(t, l, "live", 0o644)
	_, err = Restore(state, "work", m.ID, root, nil, false)
	var inc *IncompleteError
	if !errors.As(err, &inc) || !slices.Contains(inc.NotRestored, l) {
		t.Fatalf("err=%v", err)
	}
	mustSurvive(t, ext, "l")
}

// Outside kept directories what cannot be read is still an error.
func TestChangedFailsOnWhatCannotBeReadInAManagedDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions that deny reading")
	}
	for _, lock := range []string{filepath.Join("skills", "a"), filepath.Join("skills", "new")} {
		d := t.TempDir()
		state, root := filepath.Join(d, "state"), filepath.Join(d, "root")
		putFile(t, filepath.Join(root, "skills", "a"), "a", 0o644)
		m, err := Create(state, "work", t0, []Target{{Path: filepath.Join(root, "skills"), Dir: true}}, "v")
		must(t, err)
		p := filepath.Join(root, lock)
		if lock != filepath.Join("skills", "a") {
			putFile(t, filepath.Join(p, "x"), "x", 0o644)
		}
		must(t, os.Chmod(p, 0))
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
		if _, err := Changed(m); err == nil {
			t.Errorf("%s: want an error", lock)
		}
	}
}
