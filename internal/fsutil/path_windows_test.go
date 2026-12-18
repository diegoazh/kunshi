//go:build windows

package fsutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// mkJunction creates a junction with the system's own tool, independent of the
// code under test (the link package imports this one).
func mkJunction(t *testing.T, target, link string) {
	t.Helper()
	if out, err := exec_("cmd", "/c", "mklink", "/J", link, target); err != nil {
		t.Skipf("cannot create a junction here: %v: %s", err, out)
	}
}

// Go 1.23 and later no longer resolve junctions in EvalSymlinks, so the
// isolation check must not rely on it.
func TestSamePathSeesThroughAJunctionAndIgnoresCase(t *testing.T) {
	d := t.TempDir()
	target := filepath.Join(d, "Target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	j := filepath.Join(d, "junction")
	mkJunction(t, target, j)
	if !SamePath(j, target) {
		t.Error("a junction and its target must be the same path")
	}
	if !SamePath(strings.ToUpper(j), strings.ToLower(target)) {
		t.Error("case must not matter")
	}
	other := filepath.Join(d, "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if SamePath(j, other) {
		t.Error("a junction is not the same path as an unrelated directory")
	}
}

func TestCanonicalResolvesJunctionBelowAndReturnsOnDiskCase(t *testing.T) {
	d := t.TempDir()
	target := filepath.Join(d, "RealDir")
	if err := os.MkdirAll(filepath.Join(target, "Sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	j := filepath.Join(d, "j")
	mkJunction(t, target, j)
	got, err := Canonical(strings.ToLower(filepath.Join(j, "sub")))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := Canonical(filepath.Join(target, "Sub"))
	if got != want || !strings.HasSuffix(got, `RealDir\Sub`) {
		t.Errorf("got %q, want %q ending in RealDir\\Sub", got, want)
	}
}

func TestCanonicalExpandsShortNamesAndStripsTheExtendedPrefix(t *testing.T) {
	d := t.TempDir()
	long := filepath.Join(d, "a long directory name")
	if err := os.Mkdir(long, 0o755); err != nil {
		t.Fatal(err)
	}
	// t.TempDir() may itself contain an 8.3 name (RUNNER~1), which Canonical
	// expands, so the expected spelling is the canonical one.
	wantLong, err := Canonical(long)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Canonical(`\\?\` + long)
	if err != nil || got != wantLong && !EqualPath(got, wantLong) {
		t.Fatalf("got %q (%v), want %q", got, err, wantLong)
	}
	if strings.HasPrefix(got, `\\?\`) {
		t.Errorf("extended prefix not removed: %q", got)
	}
	// 8.3 spelling of the same directory, when the volume has short names.
	if short := shortPath(long); short != "" && !strings.EqualFold(short, long) {
		if !SamePath(short, long) {
			t.Errorf("%q and %q are the same directory", short, long)
		}
	}
}

func TestSamePathFailsClosedForPathsThatCannotBeResolved(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "missing-a"), filepath.Join(d, "missing-b")
	if SamePath(a, b) {
		t.Error("two different missing paths must not be the same")
	}
	if !SamePath(a, strings.ToUpper(a)) {
		t.Error("the same missing path, spelled with another case, is the same path")
	}
}

func TestCanonicalRefusesAPathItCannotOpen(t *testing.T) {
	if _, err := Canonical(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a path that does not exist has no canonical form")
	}
	if _, err := canonical("a\x00b"); err == nil {
		t.Error("a path with a NUL character has no canonical form")
	}
}

func TestCanonicalHandlesPathsLongerThanTheFirstBuffer(t *testing.T) {
	d := `\\?\` + t.TempDir()
	for len(d) < 700 {
		d = filepath.Join(d, "a-fairly-long-directory-name-to-grow-the-path")
	}
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Skipf("cannot create a long path here: %v", err)
	}
	got, err := Canonical(d)
	if err != nil || len(got) < 700-4 {
		t.Errorf("got %d chars, err=%v", len(got), err)
	}
}

func TestCanonicalReportsEachStepThatFails(t *testing.T) {
	d := t.TempDir()
	if _, err := canonical("a\x00b"); err == nil {
		t.Error("a NUL in the path cannot be opened")
	}
	origAbs, origFinal := absPath, finalPath
	t.Cleanup(func() { absPath, finalPath = origAbs, origFinal })
	absPath = func(string) (string, error) { return "", windows.ERROR_BAD_PATHNAME }
	if _, err := canonical(d); err == nil {
		t.Error("a path that cannot be made absolute is an error")
	}
	absPath = origAbs
	finalPath = func(windows.Handle, *uint16, uint32, uint32) (uint32, error) { return 0, windows.ERROR_INVALID_HANDLE }
	if _, err := canonical(d); err == nil {
		t.Error("a final path that cannot be read is an error")
	}
}
