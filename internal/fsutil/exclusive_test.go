package fsutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// failingFile is a real temp file whose chosen step fails, so the cleanup of
// the real file on disk can be observed.
type failingFile struct {
	*os.File
	failWrite, failSync, failClose bool
}

var errBoom = errors.New("boom")

func (f *failingFile) Write(b []byte) (int, error) {
	if f.failWrite {
		return 0, errBoom
	}
	return f.File.Write(b)
}

func (f *failingFile) Sync() error {
	if f.failSync {
		return errBoom
	}
	return f.File.Sync()
}

func (f *failingFile) Close() error {
	err := f.File.Close()
	if f.failClose {
		return errors.Join(errBoom, err)
	}
	return err
}

func (f *failingFile) Name() string { return f.File.Name() }

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func failing(f *failingFile) fileOps {
	o := defaultOps()
	o.createTemp = func(dir, pattern string) (exclusiveFile, error) {
		real, err := os.CreateTemp(dir, pattern)
		f.File = real
		return f, err
	}
	return o
}

func TestWriteFileExclusiveCreatesWithPermAndLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	if err := WriteFileExclusive(p, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	st, _ := os.Stat(p)
	if string(got) != "data" || st.Mode().Perm() != perm(0o600) {
		t.Errorf("content=%q mode=%v", got, st.Mode())
	}
	if n := names(t, dir); len(n) != 1 {
		t.Errorf("temp file left behind: %v", n)
	}
}

func TestWriteFileExclusiveNeverOverwritesAnExistingFileOrALink(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(p, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := WriteFileExclusive(p, []byte("new"), 0o600)
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err=%v, want fs.ErrExist", err)
	}
	if got, _ := os.ReadFile(p); string(got) != "mine" {
		t.Errorf("existing file changed: %q", got)
	}
	if n := names(t, dir); len(n) != 1 {
		t.Errorf("temp file left behind: %v", n)
	}
	// a dangling link counts as something there
	l := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "gone"), l); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := WriteFileExclusive(l, []byte("new"), 0o600); !errors.Is(err, fs.ErrExist) {
		t.Errorf("dangling link: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone")); !os.IsNotExist(err) {
		t.Error("wrote through the link")
	}
}

func TestWriteFileExclusiveLeavesNothingWhenAStepFails(t *testing.T) {
	for name, f := range map[string]*failingFile{
		"write": {failWrite: true},
		"sync":  {failSync: true},
		"close": {failClose: true},
	} {
		dir := t.TempDir()
		p := filepath.Join(dir, "c.yaml")
		err := writeExclusive(p, []byte("data"), 0o600, failing(f))
		if !errors.Is(err, errBoom) {
			t.Errorf("%s: err=%v", name, err)
		}
		if n := names(t, dir); len(n) != 0 {
			t.Errorf("%s: left behind: %v", name, n)
		}
	}
}

func TestWriteFileExclusiveReportsAMissingDirectory(t *testing.T) {
	if err := WriteFileExclusive(filepath.Join(t.TempDir(), "no", "c.yaml"), []byte("x"), 0o600); err == nil {
		t.Fatal("expected an error")
	}
}

// Without hard links (some Windows file systems) it still never overwrites and
// still cleans up.
func TestWriteFileExclusiveFallsBackWhenLinksAreUnsupported(t *testing.T) {
	noLinks := func() fileOps {
		o := defaultOps()
		o.link = func(string, string) error { return errors.New("links unsupported") }
		return o
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	if err := writeExclusive(p, []byte("data"), 0o600, noLinks()); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != "data" {
		t.Errorf("content=%q", got)
	}
	if n := names(t, dir); len(n) != 1 {
		t.Errorf("temp file left behind: %v", n)
	}

	if err := writeExclusive(p, []byte("new"), 0o600, noLinks()); !errors.Is(err, fs.ErrExist) {
		t.Errorf("fallback overwrote or hid the existing file: err=%v", err)
	}
	if got, _ := os.ReadFile(p); string(got) != "data" {
		t.Errorf("existing file changed: %q", got)
	}

	// a failed fallback write leaves no file at the final path
	for name, f := range map[string]*failingFile{"write": {failWrite: true}, "sync": {failSync: true}, "close": {failClose: true}} {
		d2 := t.TempDir()
		o := noLinks()
		o.createExcl = func(path string, perm os.FileMode) (exclusiveFile, error) {
			real, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
			g := *f
			g.File = real
			return &g, err
		}
		if err := writeExclusive(filepath.Join(d2, "c.yaml"), []byte("data"), 0o600, o); !errors.Is(err, errBoom) {
			t.Errorf("fallback %s: err=%v", name, err)
		}
		if n := names(t, d2); len(n) != 0 {
			t.Errorf("fallback %s: left behind: %v", name, n)
		}
	}
}
