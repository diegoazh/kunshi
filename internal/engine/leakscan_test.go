package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/link"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// skillsLink makes the work profile's skills directory a link to a shared
// directory: a symlink on unix, a junction on Windows (where file symlinks need
// a privilege), so the tests below run on every system.
func (x *tt) skillsLink() (shared string) {
	x.t.Helper()
	shared = filepath.Join(x.dir, "dotfiles")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		x.t.Fatal(err)
	}
	if err := os.Rename(x.workRoot+"/skills", shared+"/skills"); err != nil {
		x.t.Fatal(err)
	}
	testutil.DirLink(x.t, shared+"/skills", x.workRoot+"/skills")
	return shared
}

func TestLeakWrittenThroughALinkFailsTheProfileAndSaysLinkedContentIsNotRolledBack(t *testing.T) {
	x := newT(t)
	shared := x.skillsLink()
	x.set("FAKE_LEAKFILE", "skills/leak.md")
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	r := x.result(rep, "work")
	if r.Status != StatusFailed || r.Err == nil {
		t.Fatalf("a leak in linked content must fail the profile:\n%s", joined(r))
	}
	msg := r.Err.Error()
	copyDir := filepath.Join(x.state, "backups", "work", r.BackupID, "linked")
	for _, w := range []string{"leaked", "linked content", filepath.Join(x.workRoot, "skills"), "leak.md", "not rolled back", "never writes through a link", copyDir} {
		if !strings.Contains(msg, w) {
			t.Errorf("message lacks %q:\n%s", w, msg)
		}
	}
	if !exists(shared + "/skills/leak.md") {
		t.Error("linked content is never modified by this tool: the leaked file must still be there")
	}
	if fsutil.LinkKind(x.workRoot+"/skills") == "" {
		t.Error("the link itself stays")
	}
}

func TestLeakInANewTopLevelEntryFailsTheProfileAndNamesIt(t *testing.T) {
	x := newT(t)
	x.set("FAKE_LEAKFILE", "extra/deep/state.json")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusFailed || r.Err == nil {
		t.Fatalf("a leak in a new top-level entry must fail the profile:\n%s", joined(r))
	}
	for _, w := range []string{"leaked", "new top-level", "extra", "state.json", "not part of the backup"} {
		if !strings.Contains(r.Err.Error(), w) {
			t.Errorf("message lacks %q:\n%s", w, r.Err)
		}
	}
	if !strings.Contains(rd(t, x.workRoot+"/extra/deep/state.json"), "path=") {
		t.Error("the new entry is not removed by this tool")
	}
}

func TestCleanLinkedContentAndNewEntriesAreScannedAndReported(t *testing.T) {
	x := newT(t)
	x.skillsLink()
	x.set("FAKE_NEWTOP", "notes.txt")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status == StatusFailed {
		t.Fatalf("%v\n%s", r.Err, joined(r))
	}
	out := joined(r)
	for _, w := range []string{"leak scan: linked content of " + filepath.Join(x.workRoot, "skills") + ": ", "file(s) scanned", "leak scan: new top-level entry notes.txt: 1 file(s) scanned"} {
		if !strings.Contains(out, w) {
			t.Errorf("report lacks %q:\n%s", w, out)
		}
	}
}

func TestScanNoteSaysThatALimitStoppedTheScan(t *testing.T) {
	got := scanLines("linked content of /r/skills", []string{"/a", "/b"}, "the limit of 20000 files or 256 MiB was reached and 7 file(s) were not scanned")
	want := "leak scan: linked content of /r/skills: 2 file(s) scanned; INCOMPLETE: the limit of 20000 files or 256 MiB was reached and 7 file(s) were not scanned"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := scanLines("new top-level entry x", nil, ""); got != "leak scan: new top-level entry x: 0 file(s) scanned" {
		t.Errorf("got %q", got)
	}
}

// The temporary HOME is also spelled the way it was created, before its
// symlinks are resolved (macOS /var, a symlinked temp directory); a file that
// holds that spelling is a leak too.
func TestLeakOfTheUnresolvedTempPathIsDetected(t *testing.T) {
	x := newT(t)
	aliased := filepath.Join(x.dir, "tmp-alias")
	if err := link.Dir(x.tmp, aliased); err != nil {
		t.Skipf("links unavailable: %v", err)
	}
	real, err := fsutil.Canonical(x.tmp)
	if err != nil {
		t.Fatal(err)
	}
	x.env.TempDir = aliased
	x.set("FAKE_RAWHOME_FROM", real)
	x.set("FAKE_RAWHOME_TO", aliased)
	x.set("FAKE_LEAKFILE", "skills/raw.md")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusFailed || r.Err == nil || !strings.Contains(r.Err.Error(), "leaked") || !strings.Contains(r.Err.Error(), "raw.md") {
		t.Fatalf("the unresolved spelling of the temporary HOME must be a leak needle:\n%s\n%v", joined(r), r.Err)
	}
}

func TestRestoreFailureLineSaysIncompleteAndWhereTheBackupIs(t *testing.T) {
	inc := &backup.IncompleteError{Backup: "B1", Dir: "/s/backups/work/B1", NotRestored: []string{"/r/CLAUDE.md"}, Total: 3, Reasons: []string{"/r/CLAUDE.md: not restored: busy"}}
	got := restoreFailureLine(inc, "/s/backups/work/B1")
	for _, w := range []string{"RESTORE INCOMPLETE", "/r/CLAUDE.md", "is at /s/backups/work/B1"} {
		if !strings.Contains(got, w) {
			t.Errorf("lacks %q: %s", w, got)
		}
	}
	if got := restoreFailureLine(errors.New("hash mismatch"), "/d"); got != "RESTORE FAILED (hash mismatch); the backup is intact at /d" {
		t.Errorf("other errors keep their wording: %s", got)
	}
}
