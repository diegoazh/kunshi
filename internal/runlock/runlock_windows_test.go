//go:build windows

package runlock

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/link"
)

// Symbolic links need a privilege, so a junction stands in for "a link at
// run.lock": it is a reparse point, and Windows has no O_NOFOLLOW.
func junctionAsLock(t *testing.T) (dir, victim string) {
	t.Helper()
	dir = t.TempDir()
	victim = filepath.Join(t.TempDir(), "victim")
	if err := os.Mkdir(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(victim, "keep"), []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := link.Dir(victim, filepath.Join(dir, "run.lock")); err != nil {
		t.Fatal(err)
	}
	return dir, victim
}

func TestAcquireRefusesAReparsePointAsTheLockFile(t *testing.T) {
	dir, victim := junctionAsLock(t)
	_, err := Acquire(dir)
	if err == nil || !strings.Contains(err.Error(), "symlink or junction") {
		t.Fatalf("err=%v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(victim, "keep")); string(b) != "keep me" {
		t.Errorf("the link target was touched: %q", b)
	}
}

// A link created between the early check and the open is refused by the open
// itself, which does not follow it.
func TestOpenGuardRefusesAReparsePointCreatedAfterTheEarlyCheck(t *testing.T) {
	dir, _ := junctionAsLock(t)
	old := isSymlink
	isSymlink = func(string) bool { return false }
	t.Cleanup(func() { isSymlink = old })
	_, err := Acquire(dir)
	if err == nil || !strings.Contains(err.Error(), "symlink or junction") {
		t.Fatalf("err=%v", err)
	}
}

func TestOpenLockFileReportsItsFailures(t *testing.T) {
	if _, err := openLockFile("a\x00b"); err == nil {
		t.Error("NUL in the path")
	}
	if _, err := openLockFile(filepath.Join(t.TempDir(), "missing-dir", "run.lock")); err == nil {
		t.Error("a missing parent directory")
	}
}
