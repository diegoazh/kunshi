package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// perm is what a file reports after being given p: Windows has no group or
// other bits, a writable file reports 0666.
func perm(p os.FileMode) os.FileMode {
	if runtime.GOOS != "windows" {
		return p
	}
	if p&0o200 != 0 {
		return 0o666
	}
	return 0o444
}

func TestWriteFileAtomicCreatesWithPerm(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.json")
	if err := WriteFileAtomic(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != perm(0o600) {
		t.Fatalf("stat=%v err=%v", st, err)
	}
}

func TestWriteFileAtomicKeepsExistingModeAndLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	if err := os.WriteFile(p, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o640); err != nil { // explicit: the umask may have removed bits
		t.Fatal(err)
	}
	if err := WriteFileAtomic(p, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	st, _ := os.Stat(p)
	if string(got) != "new" || st.Mode().Perm() != perm(0o640) {
		t.Fatalf("content=%q mode=%v", got, st.Mode())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

func TestWriteFileAtomicFailsWhenDirMissing(t *testing.T) {
	if err := WriteFileAtomic(filepath.Join(t.TempDir(), "no", "a"), []byte("x"), 0o600); err == nil {
		t.Fatal("expected error")
	}
}

func TestWriteFileAtomicFailsWhenTargetIsDirectory(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "d")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(target, []byte("x"), 0o600); err == nil {
		t.Fatal("expected error")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

func linkedFile(t *testing.T) (link, target string) {
	t.Helper()
	d := t.TempDir()
	target, link = filepath.Join(d, "real", "f.txt"), filepath.Join(d, "link.txt")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("shared"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o640); err != nil { // explicit: the umask may have removed bits
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return link, target
}

func TestWriteFileAtomicNeverReplacesASymlink(t *testing.T) {
	link, target := linkedFile(t)
	err := WriteFileAtomic(link, []byte("new"), 0o644)
	if !errors.Is(err, ErrSymlink) {
		t.Fatalf("err=%v", err)
	}
	if tgt, e := os.Readlink(link); e != nil || tgt != target {
		t.Errorf("the link must stay: %q %v", tgt, e)
	}
	if b, _ := os.ReadFile(target); string(b) != "shared" {
		t.Errorf("the target must not be written through: %q", b)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(link), ".tmp-*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestWriteFileKeepLinkUpdatesTheRealFileAndKeepsTheLink(t *testing.T) {
	link, target := linkedFile(t)
	if err := WriteFileKeepLink(link, []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	if tgt, e := os.Readlink(link); e != nil || tgt != target {
		t.Errorf("link lost: %q %v", tgt, e)
	}
	b, _ := os.ReadFile(target)
	st, _ := os.Stat(target)
	if string(b) != "edited" || st.Mode().Perm() != perm(0o640) {
		t.Errorf("target %q %v (an existing file keeps its mode)", b, st.Mode())
	}
}

func TestWriteFileKeepLinkOnRegularAndBrokenLinks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "plain")
	if err := WriteFileKeepLink(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "x" {
		t.Error("plain write")
	}
	broken := filepath.Join(t.TempDir(), "broken")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), broken); err != nil {
		t.Skip(err)
	}
	if err := WriteFileKeepLink(broken, []byte("x"), 0o600); err == nil {
		t.Error("a broken link has no real file to update")
	}
}

func TestLinkTarget(t *testing.T) {
	link, target := linkedFile(t)
	if got, ok := LinkTarget(link); !ok || got != target {
		t.Errorf("%q %v", got, ok)
	}
	if _, ok := LinkTarget(target); ok {
		t.Error("a regular file is not a link")
	}
	if _, ok := LinkTarget(filepath.Join(t.TempDir(), "missing")); ok {
		t.Error("a missing path is not a link")
	}
}

func TestBeforeWriteRunsAheadOfEveryAtomicWrite(t *testing.T) {
	var seen []string
	BeforeWrite = func(path string) { seen = append(seen, path) }
	t.Cleanup(func() { BeforeWrite = nil })
	path := filepath.Join(t.TempDir(), "f")
	if err := WriteFileAtomic(path, []byte("x"), 0o600); err != nil || len(seen) != 1 || seen[0] != path {
		t.Errorf("%v %v", seen, err)
	}
}
