//go:build !windows

package runlock

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A link created between the early check and the open is refused by O_NOFOLLOW.
func TestOpenGuardRefusesALinkCreatedAfterTheEarlyCheck(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, "run.lock")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	old := isSymlink
	isSymlink = func(string) bool { return false }
	t.Cleanup(func() { isSymlink = old })
	_, err := Acquire(dir)
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err=%v", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep me" {
		t.Errorf("written through: %q", b)
	}
}
