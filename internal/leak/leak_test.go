package leak

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestScanReportsFilesContainingTempHomePaths(t *testing.T) {
	d := t.TempDir()
	clean, dirty, dirty2 := filepath.Join(d, "clean"), filepath.Join(d, "dirty"), filepath.Join(d, "dirty2")
	os.WriteFile(clean, []byte("nothing here"), 0o600)
	os.WriteFile(dirty, []byte(`{"hook":"/tmp/gp-1/home/.claude/x"}`), 0o600)
	os.WriteFile(dirty2, []byte("see /private/tmp/gp-1/home"), 0o600)
	got, err := Scan([]string{clean, dirty, dirty2, filepath.Join(d, "missing")}, []string{"/tmp/gp-1/home", "/private/tmp/gp-1/home"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{dirty, dirty2}) {
		t.Fatalf("got=%v", got)
	}
}

func TestScanErrorsOnUnreadableAndSkipsEmptyNeedles(t *testing.T) {
	d := t.TempDir()
	dir := filepath.Join(d, "dir")
	os.Mkdir(dir, 0o755)
	if _, err := Scan([]string{dir}, []string{"x"}); err == nil {
		t.Error("reading a directory must fail loudly")
	}
	f := filepath.Join(d, "f")
	os.WriteFile(f, []byte("abc"), 0o600)
	if got, err := Scan([]string{f}, []string{""}); err != nil || len(got) != 0 {
		t.Errorf("empty needle must not match everything: %v %v", got, err)
	}
}

func TestErrorNamesPathsOnly(t *testing.T) {
	err := Error([]string{"/a/x", "/a/y"}, "/tmp/h")
	if !strings.Contains(err.Error(), "/a/x") || !strings.Contains(err.Error(), "/a/y") {
		t.Fatal(err)
	}
	if Error(nil, "/tmp/h") != nil {
		t.Fatal("no leaks, no error")
	}
}

func TestScanReadsOnlyRegularFiles(t *testing.T) {
	d := t.TempDir()
	reg := filepath.Join(d, "reg")
	if err := os.WriteFile(reg, []byte("path=/tmp/home-x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(d, "dirlink")
	fileLink := filepath.Join(d, "filelink")
	if err := os.Symlink(dir, dirLink); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(reg, fileLink); err != nil {
		t.Fatal(err)
	}
	got, err := Scan([]string{dirLink, fileLink, reg}, []string{"/tmp/home-x"})
	if err != nil {
		t.Fatalf("a link to a directory among the changed paths must not fail the scan: %v", err)
	}
	if len(got) != 2 || got[0] != fileLink || got[1] != reg {
		t.Errorf("got %v", got)
	}
}

func TestScanReadableReportsUnreadableFilesInsteadOfFailing(t *testing.T) {
	d := t.TempDir()
	leaked, clean := filepath.Join(d, "leaked.md"), filepath.Join(d, "clean.md")
	if err := os.WriteFile(leaked, []byte("see /tmp/gp-home/x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clean, []byte("nothing"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A directory cannot be read as a file on any system.
	dir := filepath.Join(d, "adir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	leaks, unreadable := ScanReadable([]string{dir, clean, leaked}, []string{"/tmp/gp-home"})
	if len(leaks) != 1 || leaks[0] != leaked || len(unreadable) != 1 || unreadable[0] != dir {
		t.Errorf("leaks=%v unreadable=%v", leaks, unreadable)
	}
	if _, err := Scan([]string{dir}, []string{"x"}); err == nil {
		t.Error("Scan keeps failing on an unreadable managed file")
	}
}
