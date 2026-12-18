//go:build windows

package backup

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// holdOpen opens path without FILE_SHARE_DELETE, like a process that has the
// file open: it cannot be replaced or removed until the handle is closed.
func holdOpen(t *testing.T, path string) windows.Handle {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// Reproduced on Windows: a file held open by another process could not be
// replaced, and the restore stopped there, leaving the other files unrestored
// and the files created by the failed run in place.
func TestRestoreOfAFileHeldOpenStillRestoresTheRestAndPrunes(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	claude := filepath.Join(f.root, "CLAUDE.md")
	skill := filepath.Join(f.root, "skills", "a", "SKILL.md")
	fresh := filepath.Join(f.root, "skills", "new.md")
	writeFile(t, claude, "changed by the run", 0o644)
	writeFile(t, skill, "changed by the run", 0o644)
	writeFile(t, fresh, "created by the run", 0o644)
	h := holdOpen(t, claude)
	defer windows.CloseHandle(h)

	_, err = Restore(f.state, "work", m.ID, f.root, nil, true)
	if err == nil || !strings.Contains(err.Error(), "incomplete") || !strings.Contains(err.Error(), claude) {
		t.Fatalf("the held file must be listed as not restored: %v", err)
	}
	if read(t, skill) != "skill-a" {
		t.Error("the other file must be restored")
	}
	if _, err := os.Lstat(fresh); err == nil {
		t.Error("the file created by the run must be pruned")
	}
	if _, err := os.Stat(filepath.Join(f.state, "backups", "work", m.ID, "manifest.json")); err != nil {
		t.Errorf("the backup stays: %v", err)
	}
}
