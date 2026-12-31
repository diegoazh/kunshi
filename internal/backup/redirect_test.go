package backup

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/link"
)

// A folder that becomes a link after the backup must not redirect the writes of
// a rollback or a restore into what the link leads to.
func TestRestoreNeverWritesThroughALinkThatReplacedAFolder(t *testing.T) {
	for _, c := range []struct {
		name  string
		keep  bool
		swap  string // the folder replaced by a link, below the root
		prune bool
	}{
		{"remembered, rollback", true, "eng", true},
		{"remembered, restore", true, "eng", false},
		{"managed, rollback", false, "eng", true},
		{"managed, restore", false, "eng", false},
		{"nested folder", false, filepath.Join("eng", "sub"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := t.TempDir()
			state, root := filepath.Join(d, "state"), filepath.Join(d, "root")
			under := filepath.Join(c.swap, "a.md")
			putFile(t, filepath.Join(root, under), "backed up", 0o644)
			putFile(t, filepath.Join(root, "other", "b.md"), "backed up", 0o644)
			m, err := Create(state, "work", t0, []Target{{Path: filepath.Join(root, "eng"), Dir: true, Keep: c.keep}, {Path: filepath.Join(root, "other"), Dir: true}}, "v")
			must(t, err)
			mine := filepath.Join(root, "mine")
			putFile(t, filepath.Join(mine, "a.md"), "mine", 0o644)
			putFile(t, filepath.Join(root, "other", "b.md"), "changed", 0o644)
			must(t, os.RemoveAll(filepath.Join(root, c.swap)))
			if err := link.Dir(mine, filepath.Join(root, c.swap)); err != nil {
				t.Skipf("links unavailable: %v", err)
			}
			_, err = Restore(state, "work", m.ID, root, nil, c.prune)
			var inc *IncompleteError
			if !errors.As(err, &inc) || !slices.Contains(inc.NotRestored, filepath.Join(root, under)) || !strings.Contains(err.Error(), filepath.Join(root, c.swap)+" is a link") {
				t.Errorf("err=%v", err)
			}
			if b, _ := os.ReadFile(filepath.Join(mine, "a.md")); string(b) != "mine" {
				t.Errorf("written through the link: %q", b)
			}
			if b, _ := os.ReadFile(filepath.Join(root, "other", "b.md")); string(b) != "backed up" {
				t.Errorf("the rest must be restored: %q", b)
			}
		})
	}
}

// An entry recorded as absent is not removed through such a link either.
func TestRestoreNeverRemovesThroughALinkThatReplacedAFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	d := t.TempDir()
	state, root := filepath.Join(d, "state"), filepath.Join(d, "root")
	dir := filepath.Join(root, "eng")
	must(t, os.MkdirAll(dir, 0o755))
	gone := filepath.Join(dir, "a.md")
	m, err := Create(state, "work", t0, []Target{{Path: dir, Dir: true}, {Path: gone}}, "v")
	must(t, err)
	mine := filepath.Join(root, "mine")
	putFile(t, filepath.Join(mine, "a.md"), "mine", 0o644)
	must(t, os.Remove(dir))
	must(t, os.Symlink(mine, dir))
	_, err = Restore(state, "work", m.ID, root, nil, false)
	var inc *IncompleteError
	if !errors.As(err, &inc) || !slices.Contains(inc.NotRemoved, gone) {
		t.Errorf("err=%v", err)
	}
	mustSurvive(t, mine, "a.md")
}
