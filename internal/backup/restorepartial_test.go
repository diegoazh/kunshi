package backup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One file that cannot be written (on Windows: held open by another process)
// must not stop the others from being restored or new files from being pruned.
// The error lists exactly what was not restored and says where the backup is.
func TestRestoreContinuesPastAnEntryThatCannotBeWrittenAndListsIt(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	claude := filepath.Join(f.root, "CLAUDE.md")
	skill := filepath.Join(f.root, "skills", "a", "SKILL.md")
	fresh := filepath.Join(f.root, "skills", "new.md")
	writeFile(t, claude, "changed by the run", 0o644)
	writeFile(t, skill, "changed by the run", 0o644)
	writeFile(t, f.cj, `{"secret":"CHANGED"}`, 0o600)
	writeFile(t, fresh, "created by the run", 0o644)

	old := restoreWrite
	restoreWrite = func(p string, data []byte, perm os.FileMode) error {
		if p == claude {
			return errors.New("the process cannot access the file because it is being used by another process")
		}
		return old(p, data, perm)
	}
	t.Cleanup(func() { restoreWrite = old })

	res, err := Restore(f.state, "work", m.ID, f.root, nil, true)
	if err == nil {
		t.Fatal("a restore that could not put a file back must fail")
	}
	for _, w := range []string{"restore is incomplete", claude, "being used by another process", "backup " + m.ID + " is at", "1 of"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error lacks %q:\n%v", w, err)
		}
	}
	if strings.Contains(err.Error(), skill) {
		t.Errorf("only the file that failed is listed:\n%v", err)
	}
	if read(t, skill) != "skill-a" || read(t, f.cj) != `{"secret":"TOKEN-123"}` {
		t.Error("the other entries must still be restored")
	}
	if exists(fresh) || res.Pruned != 1 {
		t.Errorf("files created by the run must still be pruned: exists=%v res=%+v", exists(fresh), res)
	}
	if read(t, claude) != "changed by the run" {
		t.Error("the failed file is left as it was")
	}
	if _, err := os.Stat(filepath.Join(f.state, "backups", "work", m.ID, "manifest.json")); err != nil {
		t.Errorf("the backup must stay: %v", err)
	}
	var inc *IncompleteError
	if !errors.As(err, &inc) || len(inc.NotRestored) != 1 || inc.NotRestored[0] != claude {
		t.Errorf("callers can tell an incomplete restore: %#v", inc)
	}
}

func TestRestoreListsEveryFailureIncludingFilesItCouldNotPrune(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	claude := filepath.Join(f.root, "CLAUDE.md")
	stuck := filepath.Join(f.root, "skills", "stuck.md")
	other := filepath.Join(f.root, "skills", "other.md")
	writeFile(t, claude, "changed", 0o644)
	writeFile(t, stuck, "x", 0o644)
	writeFile(t, other, "x", 0o644)
	oldW, oldR := restoreWrite, pruneRemove
	restoreWrite = func(p string, data []byte, perm os.FileMode) error {
		if p == claude {
			return errors.New("busy")
		}
		return oldW(p, data, perm)
	}
	pruneRemove = func(r *os.Root, name string) error {
		if filepath.Join(r.Name(), name) == stuck {
			return errors.New("busy too")
		}
		return oldR(r, name)
	}
	t.Cleanup(func() { restoreWrite, pruneRemove = oldW, oldR })
	_, err = Restore(f.state, "work", m.ID, f.root, nil, true)
	var inc *IncompleteError
	if !errors.As(err, &inc) || len(inc.NotRestored) != 1 || len(inc.NotRemoved) != 1 {
		t.Fatalf("err=%v inc=%+v", err, inc)
	}
	if !strings.Contains(err.Error(), claude) || !strings.Contains(err.Error(), stuck) || !strings.Contains(err.Error(), "not removed") {
		t.Errorf("both must be named:\n%v", err)
	}
	if exists(other) {
		t.Error("pruning continues past a file it cannot remove")
	}
}

func TestValidationFailuresStillStopBeforeAnyWrite(t *testing.T) {
	f, m, outside := untrustedFixture(t)
	tamper(t, f, m, func(m *Manifest) { m.Dirs = append(m.Dirs, outside) })
	writeFile(t, filepath.Join(f.root, "CLAUDE.md"), "changed", 0o644)
	_, err := Restore(f.state, "work", m.ID, f.root, nil, true)
	var inc *IncompleteError
	if err == nil || errors.As(err, &inc) {
		t.Fatalf("a rejected manifest is not an incomplete restore: %v", err)
	}
	if read(t, filepath.Join(f.root, "CLAUDE.md")) != "changed" {
		t.Error("nothing may be written")
	}
}
