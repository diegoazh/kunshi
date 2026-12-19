package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/backup"
)

// A rollback that cannot put one entry back says so, keeps the backup, and
// still tells what was restored around the failure.
func TestRollbackThatIsIncompleteSaysWhatWasRestored(t *testing.T) {
	x := newT(t)
	p, err := findProfile(x.cfg, "work")
	if err != nil {
		t.Fatal(err)
	}
	pa := x.env.pathsOf(p)
	m, err := backup.Create(x.state, "work", time.Date(2026, 12, 3, 19, 0, 0, 0, time.UTC), pa.targets(), "v")
	if err != nil {
		t.Fatal(err)
	}
	wr(t, x.workRoot+"/settings.json", `{"changed":true}`)
	// A directory with content where a managed file was cannot be replaced by it.
	if err := os.Remove(x.workRoot + "/CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
	wr(t, x.workRoot+"/CLAUDE.md/inner.txt", "in the way")
	s := &syncer{env: x.env, cfg: x.cfg}
	lines, _ := s.rollbackResult(p, pa, m)
	out := strings.Join(lines, "\n")
	for _, w := range []string{"RESTORE INCOMPLETE", "CLAUDE.md", "is at", "restored", "removed", "pruned before and around the failures"} {
		if !strings.Contains(out, w) {
			t.Errorf("rollback report lacks %q:\n%s", w, out)
		}
	}
	if rd(t, x.workRoot+"/settings.json") != oldSettings {
		t.Error("the file that could be restored was restored")
	}
	if !exists(filepath.Join(x.state, "backups", "work", m.ID, "manifest.json")) {
		t.Error("the backup stays")
	}
}

// Files that cannot be read are reported next to the scan line, not skipped.
func TestUnreadableFilesInANewEntryAreReportedNotSkipped(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a permission the account would ignore")
	}
	x := newT(t)
	p, _ := findProfile(x.cfg, "work")
	pa := x.env.pathsOf(p)
	m, err := backup.Create(x.state, "work", time.Now(), pa.targets(), "v")
	if err != nil {
		t.Fatal(err)
	}
	before := listTop(pa.root)
	wr(t, x.workRoot+"/fresh/a.txt", "fine")
	wr(t, x.workRoot+"/fresh/b.txt", "no access")
	if err := os.Chmod(x.workRoot+"/fresh/b.txt", 0); err != nil {
		t.Fatal(err)
	}
	s := &syncer{env: x.env, cfg: x.cfg}
	lines, failures := s.scanBeyondManaged(m, pa, before, []string{"NEEDLE"}, "/tmp/home")
	if len(failures) != 0 {
		t.Errorf("nothing leaked: %v", failures)
	}
	got := strings.Join(lines, "\n")
	if !strings.Contains(got, "new top-level entry fresh") || !strings.Contains(got, "1 file(s) could not be read") {
		t.Errorf("an unreadable file must be reported:\n%s", got)
	}
}

// The notes of an incomplete rollback (a link it created, with its target) are
// part of the report, not only the description of the links.
func TestIncompleteRollbackKeepsTheNotesOfWhatItDid(t *testing.T) {
	x := newT(t)
	p, err := findProfile(x.cfg, "work")
	if err != nil {
		t.Fatal(err)
	}
	pa := x.env.pathsOf(p)
	shared := filepath.Join(t.TempDir(), "shared-skills")
	wr(t, filepath.Join(shared, "SENTINEL"), "keep")
	at := filepath.Join(x.workRoot, "skills", "linked")
	linkOrSkip(t, shared, at)
	m, err := backup.Create(x.state, "work", time.Date(2026, 12, 3, 19, 0, 0, 0, time.UTC), pa.targets(), "v")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(at); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(x.workRoot + "/CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
	wr(t, x.workRoot+"/CLAUDE.md/inner.txt", "in the way")
	s := &syncer{env: x.env, cfg: x.cfg}
	lines, _ := s.rollbackResult(p, pa, m)
	out := strings.Join(lines, "\n")
	word := "symlink"
	if runtime.GOOS == "windows" {
		word = "junction" // the link there is a junction
	}
	for _, w := range []string{"RESTORE INCOMPLETE", "created " + word + " " + at + " -> " + shared} {
		if !strings.Contains(out, w) {
			t.Errorf("the report lacks %q:\n%s", w, out)
		}
	}
}

// A restore that stops before writing anything has no counts to report.
func TestRollbackThatFailsBeforeWritingReportsNoCounts(t *testing.T) {
	x := newT(t)
	p, err := findProfile(x.cfg, "work")
	if err != nil {
		t.Fatal(err)
	}
	pa := x.env.pathsOf(p)
	m := &backup.Manifest{ID: "20261203T190000Z"} // no backup directory exists
	lines, _ := (&syncer{env: x.env, cfg: x.cfg}).rollbackResult(p, pa, m)
	out := strings.Join(lines, "\n")
	if !strings.Contains(out, "RESTORE FAILED") || !strings.Contains(out, "the backup is intact at") {
		t.Errorf("the failure and where the backup is:\n%s", out)
	}
	if strings.Contains(out, "files restored") {
		t.Errorf("nothing was restored, so no counts are claimed:\n%s", out)
	}
}
