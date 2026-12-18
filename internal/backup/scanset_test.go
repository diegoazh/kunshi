package backup

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

func names(root string, files []string) []string {
	var out []string
	for _, f := range files {
		r, _ := filepath.Rel(root, f)
		out = append(out, filepath.ToSlash(r))
	}
	sort.Strings(out)
	return out
}

func TestScanFilesListsRegularFilesWithoutFollowingLinks(t *testing.T) {
	l := newLinkFixture(t)
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	must(t, os.MkdirAll(elsewhere, 0o755))
	writeFile(t, filepath.Join(elsewhere, "secret.md"), "not part of the tree", 0o644)
	must(t, os.Symlink(elsewhere, filepath.Join(l.shared, "skills", "a", "out")))
	must(t, os.Symlink(l.shared, filepath.Join(l.shared, "skills", "loop")))
	writeFile(t, filepath.Join(l.shared, "skills", "b.md"), "b", 0o644)
	root := filepath.Join(l.shared, "skills")
	files, note := ScanFiles(root)
	if note != "" {
		t.Errorf("complete scan, note %q", note)
	}
	if got, want := strings.Join(names(root, files), ","), "a/SKILL.md,b.md"; got != want {
		t.Errorf("files %s, want %s (nested links are recorded, never followed)", got, want)
	}
	// A single file is its own tree; a link as the root is not followed.
	if files, _ := ScanFiles(filepath.Join(l.shared, "AGENTS.md")); len(files) != 1 {
		t.Errorf("single file: %v", files)
	}
	if files, _ := ScanFiles(l.skills); len(files) != 0 {
		t.Errorf("a link given as root must not be followed: %v", files)
	}
	if files, note := ScanFiles(filepath.Join(l.shared, "missing")); len(files) != 0 || note != "" {
		t.Errorf("a missing root has nothing to scan: %v %q", files, note)
	}
}

func TestScanFilesSaysWhenTheLimitStoppedIt(t *testing.T) {
	l := newLinkFixture(t)
	for _, n := range []string{"c.md", "d.md", "e.md"} {
		writeFile(t, filepath.Join(l.shared, "skills", n), "x", 0o644)
	}
	defer func(f int, b int64) { maxLinkedFiles, maxLinkedBytes = f, b }(maxLinkedFiles, maxLinkedBytes)
	maxLinkedFiles = 2
	files, note := ScanFiles(filepath.Join(l.shared, "skills"))
	if len(files) != 2 || !strings.Contains(note, "limit") || !strings.Contains(note, "not scanned") {
		t.Errorf("files=%v note=%q", files, note)
	}
	maxLinkedFiles, maxLinkedBytes = 20000, 3
	if files, note = ScanFiles(filepath.Join(l.shared, "skills")); !strings.Contains(note, "limit") {
		t.Errorf("byte limit: files=%v note=%q", files, note)
	}
}

func TestLinkedScanSetsCoverOnlyLinksWhoseContentChanged(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	if got := m.LinkedScanSets(l.state); len(got) != 0 {
		t.Fatalf("nothing changed: %+v", got)
	}
	writeFile(t, filepath.Join(l.shared, "skills", "a", "new.md"), "written through the link", 0o644)
	got := m.LinkedScanSets(l.state)
	if len(got) != 1 || got[0].Path != l.skills || got[0].Target != filepath.Join(l.shared, "skills") {
		t.Fatalf("sets=%+v", got)
	}
	if want := filepath.Join(l.state, "backups", "work", m.ID, "linked", l.record(t, m, l.skills).Copy); got[0].Copy != want {
		t.Errorf("copy %q, want %q", got[0].Copy, want)
	}
	real, err := fsutil.Canonical(filepath.Join(l.shared, "skills")) // the files are listed by their real path
	must(t, err)
	if n := names(real, got[0].Files); strings.Join(n, ",") != "a/SKILL.md,a/new.md" || got[0].Note != "" {
		t.Errorf("files %v note %q", n, got[0].Note)
	}
	// A linked single file.
	writeFile(t, filepath.Join(l.shared, "AGENTS.md"), "rewritten", 0o644)
	if got := m.LinkedScanSets(l.state); len(got) != 2 {
		t.Errorf("two links changed: %+v", got)
	}
}

func TestLinkedScanSetsForALinkThatWasNotCopiedHaveNoCopy(t *testing.T) {
	l := newLinkFixture(t)
	broken := filepath.Join(l.root, "later.md")
	must(t, os.Symlink(filepath.Join(l.shared, "later.md"), broken))
	l.targets = append(l.targets, Target{Path: broken})
	m := l.create(t)
	writeFile(t, filepath.Join(l.shared, "later.md"), "appeared during the run", 0o644)
	var got ScanSet
	for _, s := range m.LinkedScanSets(l.state) {
		if s.Path == broken {
			got = s
		}
	}
	if got.Path == "" || got.Copy != "" || len(got.Files) != 1 {
		t.Errorf("%+v", got)
	}
}

// The leak scan must be told when the files of a linked set are not all listed.
func TestLinkedScanSetsCarryTheNoteOfAnIncompleteScan(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	writeFile(t, filepath.Join(l.shared, "skills", "a", "new.md"), "written through the link", 0o644)
	defer func(f int) { maxLinkedFiles = f }(maxLinkedFiles)
	maxLinkedFiles = 1
	sets := m.LinkedScanSets(l.state)
	if len(sets) != 1 || len(sets[0].Files) != 1 || !strings.Contains(sets[0].Note, "limit") {
		t.Errorf("the set must say it is incomplete: %+v", sets)
	}
}
