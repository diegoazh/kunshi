package backup

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A parent directory that restore has to recreate holds secrets like the file
// inside it: it is private, as every directory this tool creates. A directory
// that exists is left as it is.
func TestRestoreCreatesMissingParentDirectoriesPrivatelyAndLeavesExistingOnesAlone(t *testing.T) {
	f := newFixture(t)
	deep := filepath.Join(f.root, "rules", "nested", "native-review.md")
	writeFile(t, filepath.Join(f.root, "settings.json"), "{}", 0o644)
	must(t, os.MkdirAll(filepath.Dir(deep), 0o755))
	writeFile(t, deep, "review rules", 0o644)
	targets := append(f.targets, Target{Path: deep})
	m, err := Create(f.state, "work", t0, targets, "v")
	must(t, err)
	must(t, os.RemoveAll(filepath.Join(f.root, "rules")))
	must(t, os.Chmod(f.root, 0o755))

	if _, err := Restore(f.state, "work", m.ID, f.root, nil, false); err != nil {
		t.Fatal(err)
	}
	if read(t, deep) != "review rules" {
		t.Fatal("not restored")
	}
	if runtime.GOOS == "windows" {
		return // access lists, not modes: internal/fsutil tests the Windows list
	}
	for _, d := range []string{filepath.Join(f.root, "rules"), filepath.Join(f.root, "rules", "nested")} {
		if st, err := os.Stat(d); err != nil || st.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v, want 0700", d, st, err)
		}
	}
	if st, _ := os.Stat(f.root); st.Mode().Perm() != 0o755 {
		t.Errorf("an existing directory must not change: %v", st.Mode().Perm())
	}
}

// A regular file at backup time that a link replaced during the run comes back
// as a regular file, and what the link led to is not touched.
func TestRestoreReplacesALinkThatTookTheRegularFilesPlace(t *testing.T) {
	f := newFixture(t)
	instr := filepath.Join(f.root, "CLAUDE.md")
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	shared := filepath.Join(filepath.Dir(f.root), "shared.md")
	writeFile(t, shared, "shared content", 0o644)
	must(t, os.Remove(instr))
	if err := os.Symlink(shared, instr); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Restore(f.state, "work", m.ID, f.root, nil, false); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(instr); err != nil || !st.Mode().IsRegular() {
		t.Fatalf("CLAUDE.md must be a regular file again: %v %v", st, err)
	}
	if read(t, instr) != "claude" {
		t.Errorf("content %q", read(t, instr))
	}
	if read(t, shared) != "shared content" {
		t.Error("the file the link led to must not be written through the link")
	}
}
