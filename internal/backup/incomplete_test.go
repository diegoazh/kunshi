package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// failWrite makes the restore of path fail, and failPrune the removal of one.
func failWrite(t *testing.T, path string) {
	t.Helper()
	old := restoreWrite
	restoreWrite = func(p string, data []byte, perm os.FileMode) error {
		if p == path {
			return errors.New("busy")
		}
		return old(p, data, perm)
	}
	t.Cleanup(func() { restoreWrite = old })
}

func failPrune(t *testing.T, path string) {
	t.Helper()
	old := pruneRemove
	pruneRemove = func(r *os.Root, name string) error {
		if filepath.Join(r.Name(), name) == path {
			return errors.New("busy too")
		}
		return old(r, name)
	}
	t.Cleanup(func() { pruneRemove = old })
}

func mustNotSay(t *testing.T, msg string, words ...string) {
	t.Helper()
	for _, w := range words {
		if strings.Contains(msg, w) {
			t.Errorf("the message must not say %q:\n%s", w, msg)
		}
	}
}

func mustSay(t *testing.T, msg string, words ...string) {
	t.Helper()
	for _, w := range words {
		if !strings.Contains(msg, w) {
			t.Errorf("the message must say %q:\n%s", w, msg)
		}
	}
}

func asIncomplete(t *testing.T, err error) *IncompleteError {
	t.Helper()
	var inc *IncompleteError
	if !errors.As(err, &inc) {
		t.Fatalf("want an IncompleteError, got %v", err)
	}
	return inc
}

// toPutBack is the number of entries the restore has to put back: all but the
// ones recorded as absent, which it has to remove.
func toPutBack(m *Manifest) int {
	n := 0
	for _, e := range m.Entries {
		if e.Kind != kindAbsent && e.Kind != kindSpecial {
			n++
		}
	}
	return n
}

// The message states failures and where the backup is, nothing else.
func mustOnlyStateFailures(t *testing.T, msg string) {
	t.Helper()
	mustNotSay(t, msg, "prune", "pruned", "created by the failed run", "without error", "everything else", "no entry failed", "intact")
}

// The restore command never prunes; an entry that cannot be written is counted
// out of the entries that have to be put back, and the counts of what was done
// stay exact.
func TestIncompleteRestoreStatesTheEntriesThatCouldNotBeRestored(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	claude := filepath.Join(f.root, "CLAUDE.md")
	fresh := filepath.Join(f.root, "skills", "new.md")
	writeFile(t, claude, "changed", 0o644)
	writeFile(t, fresh, "created by a later run", 0o644)
	failWrite(t, claude)
	res, err := Restore(f.state, "work", m.ID, f.root, nil, false)
	inc := asIncomplete(t, err)
	msg := err.Error()
	mustSay(t, msg, "the restore is incomplete", fmt.Sprintf("1 of %d entries could not be restored", toPutBack(m)), claude, "backup "+m.ID+" is at "+inc.Dir)
	mustNotSay(t, msg, "walked", "should not exist")
	mustOnlyStateFailures(t, msg)
	if !exists(fresh) {
		t.Error("restore never prunes")
	}
	if got := res.Restored + res.LinksKept; got != toPutBack(m)-1 || res.Removed != 1 {
		t.Errorf("the failed entry must not be counted as put back: %+v", res)
	}
	if inc.Total != toPutBack(m) || len(inc.NotRestored) != 1 {
		t.Errorf("%+v", inc)
	}
}

// An entry recorded as absent that cannot be removed is a file that should not
// exist, not an entry that was not put back, and it is not in the total.
func TestIncompleteRestoreCountsAnAbsentEntryThatStaysAsAFileThatShouldNotExist(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	settings := filepath.Join(f.root, "settings.json")
	must(t, os.MkdirAll(settings, 0o755)) // os.Remove cannot remove a directory with content
	writeFile(t, filepath.Join(settings, "x"), "x", 0o644)
	res, err := Restore(f.state, "work", m.ID, f.root, nil, false)
	inc := asIncomplete(t, err)
	msg := err.Error()
	mustSay(t, msg, "1 file that should not exist could not be removed", settings)
	mustNotSay(t, msg, "could not be restored", "walked")
	mustOnlyStateFailures(t, msg)
	if len(inc.NotRestored) != 0 || len(inc.NotRemoved) != 1 || res.Removed != 0 {
		t.Errorf("an absent entry that stays is not counted as removed: %+v %+v", inc, res)
	}
}

// A new file that cannot be removed is not an entry that could not be restored.
func TestIncompleteRestoreCountsNewFilesApartFromEntries(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	stuck := filepath.Join(f.root, "skills", "stuck.md")
	other := filepath.Join(f.root, "skills", "other.md")
	writeFile(t, stuck, "x", 0o644)
	writeFile(t, other, "x", 0o644)
	failPrune(t, stuck)
	res, err := Restore(f.state, "work", m.ID, f.root, nil, true)
	inc := asIncomplete(t, err)
	msg := err.Error()
	mustSay(t, msg, "the restore is incomplete", "1 file that should not exist could not be removed", stuck)
	mustNotSay(t, msg, "could not be restored", "walked")
	mustOnlyStateFailures(t, msg)
	if res.Pruned != 1 || exists(other) {
		t.Errorf("the file that could not be removed is not counted as pruned: %+v", res)
	}
	if len(inc.NotRemoved) != 1 {
		t.Errorf("%+v", inc)
	}
}

// A directory that cannot be walked is reported on its own, where new files may
// remain, and the rest of the tree is still pruned.
func TestIncompleteRestoreSaysWhichDirectoryCouldNotBeWalked(t *testing.T) {
	if os.Getuid() == 0 || os.PathSeparator == '\\' {
		t.Skip("permission bits do not stop this user")
	}
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	locked := filepath.Join(f.root, "skills", "locked")
	fresh := filepath.Join(f.root, "skills", "z-new.md")
	must(t, os.MkdirAll(locked, 0o755))
	writeFile(t, filepath.Join(locked, "new.md"), "x", 0o644)
	writeFile(t, fresh, "x", 0o644)
	must(t, os.Chmod(locked, 0))
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	_, err = Restore(f.state, "work", m.ID, f.root, nil, true)
	inc := asIncomplete(t, err)
	msg := err.Error()
	mustSay(t, msg, "the restore is incomplete", "1 directory could not be walked, so new files may remain in it", locked)
	mustNotSay(t, msg, "could not be restored", "should not exist")
	mustOnlyStateFailures(t, msg)
	if len(inc.NotWalked) != 1 || inc.NotWalked[0] != locked {
		t.Errorf("the directory itself is reported: %+v", inc)
	}
	if exists(fresh) {
		t.Error("one directory that cannot be walked does not stop the rest")
	}
}

// All three kinds are said, each with its own number.
func TestIncompleteRestoreSaysEveryKindOfFailure(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	claude := filepath.Join(f.root, "CLAUDE.md")
	stuck := filepath.Join(f.root, "skills", "stuck.md")
	writeFile(t, claude, "changed", 0o644)
	writeFile(t, stuck, "x", 0o644)
	failWrite(t, claude)
	failPrune(t, stuck)
	_, err = Restore(f.state, "work", m.ID, f.root, nil, true)
	msg := err.Error()
	mustSay(t, msg, fmt.Sprintf("1 of %d entries could not be restored", toPutBack(m)), "1 file that should not exist could not be removed", claude, stuck)
	mustOnlyStateFailures(t, msg)
}

// A link that became a non-empty directory is reported and never pruned; with
// an entry that fails as well the text says only what failed.
func TestIncompleteRestoreWithABlockedLinkSaysOnlyWhatFailed(t *testing.T) {
	f := newFixture(t)
	if !f.hasLink {
		t.Skip("no file symlinks")
	}
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	link := filepath.Join(f.root, "skills", "link")
	inner := filepath.Join(link, "inner.md")
	claude := filepath.Join(f.root, "CLAUDE.md")
	must(t, os.Remove(link))
	must(t, os.MkdirAll(link, 0o755))
	writeFile(t, inner, "kept", 0o644)
	writeFile(t, claude, "changed", 0o644)
	failWrite(t, claude)
	res, err := Restore(f.state, "work", m.ID, f.root, nil, true)
	msg := err.Error()
	mustSay(t, msg, fmt.Sprintf("1 of %d entries could not be restored", toPutBack(m)), claude)
	mustNotSay(t, msg, "walked", "should not exist")
	mustOnlyStateFailures(t, msg)
	if read(t, inner) != "kept" || !strings.Contains(strings.Join(res.Notes, "\n"), "non-empty directory") {
		t.Errorf("the blocked link is left alone and reported: %+v", res)
	}
}

// The numbers are plural when there are several.
func TestIncompleteRestoreUsesPluralsForSeveralFailures(t *testing.T) {
	multi := &IncompleteError{Backup: "B", Dir: "/d", Total: 5,
		NotRestored: []string{"/e", "/f"}, NotRemoved: []string{"/n", "/o"}, NotWalked: []string{"/a", "/b"},
		Reasons: []string{"/e: x"}}
	mustSay(t, multi.Error(), "2 of 5 entries could not be restored", "2 files that should not exist could not be removed", "2 directories could not be walked, so new files may remain in them", "backup B is at /d")
	one := &IncompleteError{Backup: "B", Dir: "/d", Total: 1, NotRestored: []string{"/e"}, Reasons: []string{"/e: x"}}
	mustSay(t, one.Error(), "1 of 1 entries could not be restored")
}
