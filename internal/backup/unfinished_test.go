package backup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func unfinishedFixture(t *testing.T) (fixture, *Manifest) {
	t.Helper()
	f := newFixture(t)
	m, err := Create(f.state, "p", time.Date(2026, 12, 3, 19, 0, 0, 0, time.UTC), f.targets, "v")
	must(t, err)
	return f, m
}

func TestMarkClearAndIsUnfinished(t *testing.T) {
	f, m := unfinishedFixture(t)
	if IsUnfinished(f.state, "p", m.ID) {
		t.Fatal("a new backup is not marked")
	}
	must(t, MarkUnfinished(f.state, "p", m.ID))
	if !IsUnfinished(f.state, "p", m.ID) {
		t.Fatal("the marker must be seen")
	}
	if _, err := os.Lstat(filepath.Join(f.state, "backups", "p", m.ID, "unfinished")); err != nil {
		t.Fatalf("the marker is the file 'unfinished' inside the backup: %v", err)
	}
	must(t, MarkUnfinished(f.state, "p", m.ID)) // marking twice is fine
	must(t, ClearUnfinished(f.state, "p", m.ID))
	if IsUnfinished(f.state, "p", m.ID) {
		t.Fatal("cleared")
	}
	must(t, ClearUnfinished(f.state, "p", m.ID)) // nothing to clear is not an error
	must(t, ClearUnfinished(f.state, "p", "20200101T000000Z"))
}

func TestUnfinishedRejectsBadNamesAndMissingBackups(t *testing.T) {
	f, m := unfinishedFixture(t)
	for _, c := range [][2]string{{"../p", m.ID}, {"p", "../" + m.ID}, {"p", ""}} {
		if MarkUnfinished(f.state, c[0], c[1]) == nil {
			t.Errorf("Mark(%q,%q) must refuse", c[0], c[1])
		}
		if ClearUnfinished(f.state, c[0], c[1]) == nil {
			t.Errorf("Clear(%q,%q) must refuse", c[0], c[1])
		}
		if IsUnfinished(f.state, c[0], c[1]) {
			t.Errorf("Is(%q,%q)", c[0], c[1])
		}
	}
	if MarkUnfinished(f.state, "p", "20200101T000000Z") == nil {
		t.Error("marking a backup that does not exist must fail, and must not create it")
	}
	if _, err := os.Lstat(filepath.Join(f.state, "backups", "p", "20200101T000000Z")); err == nil {
		t.Error("Mark created a directory")
	}
}

func TestAMarkedDirectoryIsNotAMarker(t *testing.T) {
	f, m := unfinishedFixture(t)
	must(t, os.Mkdir(filepath.Join(f.state, "backups", "p", m.ID, "unfinished"), 0o700))
	if IsUnfinished(f.state, "p", m.ID) {
		t.Error("only a regular file counts")
	}
}

// A marked backup is still a valid backup: it loads, verifies, restores and is deleted.
func TestAMarkedBackupStillLoadsVerifiesRestoresAndDeletes(t *testing.T) {
	f, m := unfinishedFixture(t)
	must(t, MarkUnfinished(f.state, "p", m.ID))
	got, err := Load(f.state, "p", m.ID)
	must(t, err)
	must(t, got.Verify(f.state))
	writeFile(t, filepath.Join(f.root, "CLAUDE.md"), "half written", 0o644)
	if _, err := Restore(f.state, "p", m.ID, f.root, []string{f.root}, true); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(f.root, "CLAUDE.md")) != "claude" {
		t.Error("restore from a marked backup must put the files back")
	}
	if !IsUnfinished(f.state, "p", m.ID) {
		t.Error("a restore does not clear the marker by itself")
	}
	must(t, Delete(f.state, "p", m.ID))
	if _, err := os.Lstat(filepath.Join(f.state, "backups", "p", m.ID)); err == nil {
		t.Error("a marked backup must be deletable")
	}
}
