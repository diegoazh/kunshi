package backup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

// windowsDenies makes the resolver answer like Windows: a path that cannot be
// followed to an existing entry is "access denied", not "not found".
func windowsDenies(t *testing.T, denied func(string) bool) {
	t.Helper()
	old := canonicalOf
	canonicalOf = func(p string) (string, error) {
		if denied(p) {
			return "", &fs.PathError{Op: "CreateFile", Path: p, Err: os.ErrPermission}
		}
		return fsutil.Canonical(p)
	}
	t.Cleanup(func() { canonicalOf = old })
}

func linkOrSkip(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func TestCanonicalTreatsDanglingLinkChainAsMissingWhenDenied(t *testing.T) {
	root, err := fsutil.Canonical(t.TempDir())
	must(t, err)
	const hops = 45 // longer than the 40 hops reach follows
	name := func(i int) string { return filepath.Join(root, fmt.Sprintf("l%02d", i)) }
	for i := 1; i <= hops; i++ {
		next := filepath.Join(root, "z") // z does not exist
		if i < hops {
			next = name(i + 1)
		}
		linkOrSkip(t, next, name(i))
	}
	windowsDenies(t, func(p string) bool { _, err := fsutil.Canonical(p); return err != nil })
	p := filepath.Join(name(1), "x", "t.md")
	got, err := canonical(p)
	if err != nil {
		t.Fatalf("a dangling link must count as missing: %v", err)
	}
	if want := filepath.Join(name(1), "x", "t.md"); got != want && !fsutil.EqualPath(got, want) {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestCanonicalKeepsGenuineDenialFatal(t *testing.T) {
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	must(t, os.Mkdir(locked, 0o755))
	existing := filepath.Join(root, "existing")
	must(t, os.Mkdir(existing, 0o755))
	viaLink := filepath.Join(root, "viaLink")
	linkOrSkip(t, existing, viaLink)
	windowsDenies(t, func(p string) bool { return p == locked || p == viaLink })
	for _, d := range []string{locked, viaLink} { // an existing directory; a link to one
		if _, err := canonical(filepath.Join(d, "f")); !errors.Is(err, os.ErrPermission) {
			t.Errorf("%s: denial must still fail closed, got %v", filepath.Base(d), err)
		}
	}
}

func TestDanglingLinkCases(t *testing.T) {
	root := t.TempDir()
	loop := filepath.Join(root, "loop")
	linkOrSkip(t, loop, loop) // a link to itself never ends
	if danglingLink(loop) {
		t.Error("a link loop is not known to be dangling")
	}
	if !danglingLink(filepath.Join(root, "nothing")) {
		t.Error("a missing name is dangling")
	}
	if danglingLink(root) {
		t.Error("an existing directory is not dangling")
	}
}
