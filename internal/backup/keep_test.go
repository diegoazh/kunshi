package backup

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// keepFixture is a root with a kept directory that holds one file, and a kept
// entry that does not exist yet.
func keepFixture(t *testing.T) (state, root string, m *Manifest) {
	t.Helper()
	d := t.TempDir()
	state, root = filepath.Join(d, "state"), filepath.Join(d, "root")
	putFile(t, filepath.Join(root, "ext", "a"), "before", 0o644)
	m, err := Create(state, "work", t0, []Target{
		{Path: filepath.Join(root, "ext"), Dir: true, Keep: true},
		{Path: filepath.Join(root, "later"), Dir: true, Keep: true},
	}, "v")
	must(t, err)
	return state, root, m
}

func TestRestoreOfAKeptDirectoryOnlyPutsBackWhatWasBackedUp(t *testing.T) {
	for _, prune := range []bool{true, false} {
		state, root, m := keepFixture(t)
		putFile(t, filepath.Join(root, "ext", "a"), "after", 0o644)
		putFile(t, filepath.Join(root, "ext", "sub", "new"), "new", 0o644)
		putFile(t, filepath.Join(root, "later", "x"), "new", 0o644)
		must(t, os.Mkdir(filepath.Join(root, "ext", "empty"), 0o755))
		res, err := Restore(state, "work", m.ID, root, nil, prune)
		must(t, err)
		mustSurvive(t, root, filepath.Join("ext", "sub", "new"), filepath.Join("ext", "empty"), filepath.Join("later", "x"))
		if b, _ := os.ReadFile(filepath.Join(root, "ext", "a")); string(b) != "before" {
			t.Errorf("a=%q", b)
		}
		notes := strings.Join(res.OwnNotes, "\n")
		for _, p := range []string{filepath.Join(root, "ext", "sub", "new"), filepath.Join(root, "later", "x")} {
			if !strings.Contains(notes, p) {
				t.Errorf("prune=%v: %s is not named:\n%s", prune, p, notes)
			}
		}
		if res.Pruned != 0 || res.Removed != 0 {
			t.Errorf("res=%+v", res)
		}
	}
}

func TestRestoreOfAKeptDirectoryNamesManyNewFilesShortly(t *testing.T) {
	state, root, m := keepFixture(t)
	for i := range maxNamedNew + 3 {
		putFile(t, filepath.Join(root, "ext", "n"+strings.Repeat("x", i)), "new", 0o644)
	}
	res, err := Restore(state, "work", m.ID, root, nil, true)
	must(t, err)
	if notes := strings.Join(res.OwnNotes, "\n"); !strings.Contains(notes, "and 3 more") {
		t.Errorf("notes=%s", notes)
	}
}

func TestRestoreLeavesALinkThatTookTheplaceOfAKeptFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file symlinks")
	}
	state, root, m := keepFixture(t)
	file := filepath.Join(root, "ext", "a")
	must(t, os.Remove(file))
	putFile(t, filepath.Join(root, "target"), "t", 0o644)
	must(t, os.Symlink(filepath.Join(root, "target"), file))
	_, err := Restore(state, "work", m.ID, root, nil, true)
	var inc *IncompleteError
	if !errors.As(err, &inc) || !slices.Contains(inc.NotRestored, file) {
		t.Fatalf("err=%v", err)
	}
	if st, err := os.Lstat(file); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("the link must stay")
	}
}

func TestChangedDoesNotFailOnWhatCannotBeReadInAKeptDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions that deny reading")
	}
	_, root, m := keepFixture(t)
	file, dir := filepath.Join(root, "ext", "a"), filepath.Join(root, "later", "locked")
	putFile(t, filepath.Join(dir, "x"), "x", 0o644)
	for _, p := range []string{file, dir} {
		must(t, os.Chmod(p, 0))
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	}
	got, err := Changed(m)
	if err != nil || !slices.Contains(got, file) {
		t.Errorf("got %v %v", got, err)
	}
}

// Only what pruning removed goes: a directory that existed stays when emptied,
// and a new one that still holds something is not removed with its content.
func TestPruneRemovesOnlyEmptyDirectoriesItFoundAbsent(t *testing.T) {
	d := t.TempDir()
	state, root := filepath.Join(d, "state"), filepath.Join(d, "root")
	existing, absent := filepath.Join(root, "existing"), filepath.Join(root, "absent")
	must(t, os.MkdirAll(existing, 0o755))
	m, err := Create(state, "work", t0, []Target{{Path: existing, Dir: true}, {Path: absent, Dir: true}}, "v")
	must(t, err)
	putFile(t, filepath.Join(existing, "new"), "x", 0o644)
	putFile(t, filepath.Join(absent, "new"), "x", 0o644)
	putFile(t, filepath.Join(absent, "stuck"), "x", 0o644)
	remove := pruneRemove
	t.Cleanup(func() { pruneRemove = remove })
	pruneRemove = func(dir *os.Root, name string) error {
		if name == "stuck" {
			return errors.New("held")
		}
		return remove(dir, name)
	}
	if _, err := Restore(state, "work", m.ID, root, nil, true); err == nil {
		t.Fatal("the file that stays must be reported")
	}
	mustSurvive(t, root, "existing", filepath.Join("absent", "stuck"))
}

func putFile(t *testing.T, p, c string, mode os.FileMode) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(p), 0o755))
	writeFile(t, p, c, mode)
}
