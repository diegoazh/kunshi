package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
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

func TestLeakWrittenThroughALinkIsANoticeAndNothingIsWrittenThroughIt(t *testing.T) {
	x := newT(t)
	shared := x.skillsLink()
	x.set("FAKE_LEAKFILE", "skills/leak.md")
	r := x.run("work")
	copyDir := filepath.Join(x.state, "backups", "work", r.BackupID, "linked")
	for _, w := range []string{"linked content", filepath.Join(x.workRoot, "skills"), "leak.md", "never writes through a link", copyDir} {
		if !noticed(r, agents.NoticeTempPath, w) {
			t.Errorf("notices lack %q: %v", w, r.Notices)
		}
	}
	if !strings.Contains(rd(t, shared+"/skills/leak.md"), tempPrefix) {
		t.Error("linked content is never modified by this tool")
	}
	if fsutil.LinkKind(x.workRoot+"/skills") == "" {
		t.Error("the link itself stays")
	}
}

func TestTempPathInANewTopLevelEntryIsReplaced(t *testing.T) {
	x := newT(t)
	x.set("FAKE_LEAKFILE", "extra/deep/state.json")
	x.run("work")
	if got := rd(t, x.workRoot+"/extra/deep/state.json"); got != "path="+x.home+"/x\n" && got != "path="+filepath.Join(x.home, "x")+"\n" {
		t.Errorf("got %q", got)
	}
}

func TestCleanLinkedContentAndNewEntriesAreScannedAndReported(t *testing.T) {
	x := newT(t)
	x.skillsLink()
	x.set("FAKE_NEWTOP", "notes.txt")
	r := x.run("work")
	out := joined(r)
	for _, w := range []string{"leak scan: linked content of " + filepath.Join(x.workRoot, "skills") + ": ", "file(s) scanned", "leak scan: ", " changed file(s) checked"} {
		if !strings.Contains(out, w) {
			t.Errorf("report lacks %q:\n%s", w, out)
		}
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
	r := x.run("work")
	if got := rd(t, x.workRoot+"/skills/raw.md"); strings.Contains(got, "kunshi-") {
		t.Fatalf("the unresolved spelling of the temporary HOME must be replaced too: %q\n%s", got, joined(r))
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
