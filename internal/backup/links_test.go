package backup

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/testutil"
)

// linkFixture is a profile root whose managed paths include links to content
// outside the root (a dotfiles repo shared with another profile).
type linkFixture struct {
	fixture
	shared string // the linked content lives here
	skills string // root/skills -> shared/skills
	instr  string // root/AGENTS.md -> shared/AGENTS.md
}

func newLinkFixture(t *testing.T) linkFixture {
	t.Helper()
	d := t.TempDir()
	f := fixture{state: filepath.Join(d, "state"), root: filepath.Join(d, "root")}
	l := linkFixture{fixture: f, shared: filepath.Join(d, "dotfiles")}
	must(t, os.MkdirAll(f.root, 0o755))
	writeFile(t, filepath.Join(f.root, "plain.md"), "plain", 0o644)
	must(t, os.MkdirAll(filepath.Join(l.shared, "skills", "a"), 0o755))
	writeFile(t, filepath.Join(l.shared, "skills", "a", "SKILL.md"), "skill-a", 0o644)
	writeFile(t, filepath.Join(l.shared, "AGENTS.md"), "shared instructions", 0o644)
	l.skills, l.instr = filepath.Join(f.root, "skills"), filepath.Join(f.root, "AGENTS.md")
	if err := os.Symlink(filepath.Join(l.shared, "skills"), l.skills); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	must(t, os.Symlink(filepath.Join(l.shared, "AGENTS.md"), l.instr))
	l.targets = []Target{
		{Path: filepath.Join(f.root, "plain.md")},
		{Path: l.instr},
		{Path: l.skills, Dir: true},
	}
	return l
}

func (l linkFixture) create(t *testing.T) *Manifest {
	t.Helper()
	m, err := Create(l.state, "work", t0, l.targets, "v")
	if err != nil {
		t.Fatalf("a symlink among the managed paths must never abort the backup: %v", err)
	}
	return m
}

func (l linkFixture) record(t *testing.T, m *Manifest, link string) LinkRecord {
	t.Helper()
	for _, r := range m.Links {
		if r.Path == link {
			return r
		}
	}
	t.Fatalf("no link record for %s in %+v", link, m.Links)
	return LinkRecord{}
}

func TestCreateCopiesLinkedContentForManualRecoveryWithPrivateModes(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	if len(m.Links) != 2 {
		t.Fatalf("links=%+v", m.Links)
	}
	bdir := filepath.Join(l.state, "backups", "work", m.ID)

	fr := l.record(t, m, l.instr)
	if fr.Status != StatusCopied || fr.Target != filepath.Join(l.shared, "AGENTS.md") || fr.Resolved == "" || fr.Copy == "" {
		t.Errorf("file link record %+v", fr)
	}
	if got := read(t, filepath.Join(bdir, "linked", fr.Copy, "AGENTS.md")); got != "shared instructions" {
		t.Errorf("copy of the linked file: %q", got)
	}
	dr := l.record(t, m, l.skills)
	if got := read(t, filepath.Join(bdir, "linked", dr.Copy, "skills", "a", "SKILL.md")); got != "skill-a" {
		t.Errorf("copy of the linked directory: %q", got)
	}
	for p, want := range map[string]os.FileMode{
		filepath.Join(bdir, "linked"):                                     0o700,
		filepath.Join(bdir, "linked", dr.Copy):                            0o700,
		filepath.Join(bdir, "linked", dr.Copy, "skills", "a"):             0o700,
		filepath.Join(bdir, "linked", dr.Copy, "skills", "a", "SKILL.md"): 0o600,
		filepath.Join(bdir, "linked", fr.Copy, "AGENTS.md"):               0o600,
	} {
		// Windows has no group/other bits: it reports 0777 for a directory
		// and testutil.Perm for a file. That the copies are private there is
		// covered by the ACL tests in fsutil (private_windows_test.go).
		if runtime.GOOS == "windows" {
			if want == 0o700 {
				want = 0o777
			} else {
				want = testutil.Perm(want)
			}
		}
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %v", p, st, err, want)
		}
	}
	// The link itself is an ordinary manifest entry, restored as a link.
	if e := m.Entries[fileEntry(t, m, "AGENTS.md")]; e.Kind != kindSymlink || e.Link != filepath.Join(l.shared, "AGENTS.md") {
		t.Errorf("entry %+v", e)
	}
	// Old readers and Verify are unaffected.
	if err := m.Verify(l.state); err != nil {
		t.Error(err)
	}
}

func TestNestedLinksAreRecordedNotFollowedSoCyclesEnd(t *testing.T) {
	l := newLinkFixture(t)
	other := filepath.Join(t.TempDir(), "other")
	must(t, os.MkdirAll(other, 0o755))
	writeFile(t, filepath.Join(other, "SECRET.md"), "not part of the linked tree", 0o644)
	must(t, os.Symlink(l.shared, filepath.Join(l.shared, "skills", "loop")))           // cycle back to the parent
	must(t, os.Symlink(other, filepath.Join(l.shared, "skills", "a", "elsewhere")))    // to unrelated content
	must(t, os.Symlink("missing", filepath.Join(l.shared, "skills", "a", "dangling"))) // broken
	m := l.create(t)
	r := l.record(t, m, l.skills)
	got := map[string]string{}
	for _, n := range r.Nested {
		got[n.Path] = n.Target
	}
	want := map[string]string{"skills/loop": l.shared, "skills/a/elsewhere": other, "skills/a/dangling": "missing"}
	if len(got) != len(want) {
		t.Fatalf("nested=%v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("nested %s = %q, want %q", k, got[k], v)
		}
	}
	bdir := filepath.Join(l.state, "backups", "work", m.ID, "linked", r.Copy)
	if _, err := os.Lstat(filepath.Join(bdir, "skills", "a", "elsewhere")); err == nil {
		t.Error("a nested link must not be copied or followed")
	}
	if strings.Contains(strings.Join(r.Skipped, "\n"), "SECRET") {
		t.Error("followed a nested link")
	}
}

func TestBrokenAndLoopingLinksAreListedAsNotBackedUpAndNeverAbort(t *testing.T) {
	l := newLinkFixture(t)
	broken := filepath.Join(l.root, "broken.md")
	must(t, os.Symlink(filepath.Join(l.shared, "gone.md"), broken))
	a, b := filepath.Join(l.root, "loop-a"), filepath.Join(l.root, "loop-b")
	must(t, os.Symlink(b, a))
	must(t, os.Symlink(a, b))
	l.targets = append(l.targets, Target{Path: broken}, Target{Path: a}, Target{Path: b})
	m := l.create(t)
	for _, p := range []string{broken, a, b} {
		r := l.record(t, m, p)
		if r.Status != StatusUnavailable || r.Reason == "" || r.Copy != "" {
			t.Errorf("%s: %+v", p, r)
		}
	}
	lines := strings.Join(m.DescribeLinks(l.state, true), "\n")
	for _, w := range []string{broken, "could not be backed up", filepath.Join(l.shared, "gone.md")} {
		if !strings.Contains(lines, w) {
			t.Errorf("report lacks %q:\n%s", w, lines)
		}
	}
	// Everything else is still backed up as usual.
	if e := m.Entries[fileEntry(t, m, "plain.md")]; e.Kind != kindFile || e.Blob == "" {
		t.Errorf("plain file: %+v", e)
	}
}

func TestLinkedContentOverTheLimitIsPartialNotAnError(t *testing.T) {
	l := newLinkFixture(t)
	oldF := maxLinkedFiles
	maxLinkedFiles = 1
	t.Cleanup(func() { maxLinkedFiles = oldF })
	writeFile(t, filepath.Join(l.shared, "skills", "b.md"), "b", 0o644)
	m := l.create(t)
	r := l.record(t, m, l.skills)
	if r.Status != StatusPartial || len(r.Skipped) == 0 {
		t.Errorf("%+v", r)
	}
	if lines := strings.Join(m.DescribeLinks(l.state, true), "\n"); !strings.Contains(lines, "could not be fully backed up") {
		t.Errorf("report:\n%s", lines)
	}
}

func TestLinkedChangedDetectsWritesThroughTheLink(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	if got := m.LinkedChanged(); len(got) != 0 {
		t.Fatalf("nothing changed yet: %v", got)
	}
	if ch, err := Changed(m); err != nil || len(ch) != 0 {
		t.Fatalf("changed=%v err=%v", ch, err)
	}
	writeFile(t, filepath.Join(l.shared, "skills", "a", "SKILL.md"), "modified by gentle-ai", 0o644)
	if got := m.LinkedChanged(); len(got) != 1 || got[0] != l.skills {
		t.Errorf("a write through the directory link must be reported: %v", got)
	}
	writeFile(t, filepath.Join(l.shared, "AGENTS.md"), "modified too", 0o644)
	if got := m.LinkedChanged(); len(got) != 2 {
		t.Errorf("both links: %v", got)
	}
	// New and removed files in the linked tree count as changes.
	l2 := newLinkFixture(t)
	m2 := l2.create(t)
	writeFile(t, filepath.Join(l2.shared, "skills", "new.md"), "n", 0o644)
	if len(m2.LinkedChanged()) != 1 {
		t.Error("a new file in the linked tree is a change")
	}
	l3 := newLinkFixture(t)
	m3 := l3.create(t)
	must(t, os.Remove(filepath.Join(l3.shared, "skills", "a", "SKILL.md")))
	if len(m3.LinkedChanged()) != 1 {
		t.Error("a removed file in the linked tree is a change")
	}
	// A link that became unreadable after being copied is a change too.
	l4 := newLinkFixture(t)
	m4 := l4.create(t)
	must(t, os.RemoveAll(filepath.Join(l4.shared, "AGENTS.md")))
	if got := m4.LinkedChanged(); len(got) != 1 || got[0] != l4.instr {
		t.Errorf("target removed: %v", got)
	}
}

func TestDescribeLinksNeverClaimsLinkedContentWasRestored(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	writeFile(t, filepath.Join(l.shared, "AGENTS.md"), "modified through the link", 0o644)
	lines := strings.Join(m.DescribeLinks(l.state, true), "\n")
	r := l.record(t, m, l.instr)
	for _, w := range []string{l.instr, filepath.Join(l.shared, "AGENTS.md"), filepath.Join(l.state, "backups", "work", m.ID, "linked", r.Copy), "never restored automatically", "CHANGED"} {
		if !strings.Contains(lines, w) {
			t.Errorf("report lacks %q:\n%s", w, lines)
		}
	}
	if strings.Contains(strings.ToLower(lines), "linked content was restored") {
		t.Errorf("must not claim a restore:\n%s", lines)
	}
	// When the backup is removed (unchanged sync) no copy location is claimed.
	m2 := newLinkFixture(t).create(t)
	if kept := strings.Join(m2.DescribeLinks(l.state, false), "\n"); strings.Contains(kept, "linked/") || !strings.Contains(kept, "unchanged") {
		t.Errorf("report:\n%s", kept)
	}
}

func TestRestoreLeavesALinkWithTheSameTargetAlone(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	writeFile(t, filepath.Join(l.shared, "AGENTS.md"), "modified through the link", 0o644)
	before, _ := os.Lstat(l.instr)
	res, err := Restore(l.state, "work", m.ID, l.root, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.Lstat(l.instr)
	if !os.SameFile(before, after) || res.LinksKept != 2 {
		t.Errorf("the link must be left alone: same=%v res=%+v", os.SameFile(before, after), res)
	}
	if got := read(t, filepath.Join(l.shared, "AGENTS.md")); got != "modified through the link" {
		t.Errorf("linked content must never be restored automatically: %q", got)
	}
}

func TestRestorePutsTheLinkBackWhenItWasReplacedByARegularFile(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	must(t, os.Remove(l.instr))
	writeFile(t, l.instr, "regular file written by gentle-ai", 0o644)
	if _, err := Restore(l.state, "work", m.ID, l.root, nil, false); err != nil {
		t.Fatal(err)
	}
	if tgt, err := os.Readlink(l.instr); err != nil || tgt != filepath.Join(l.shared, "AGENTS.md") {
		t.Errorf("link not put back: %q %v", tgt, err)
	}
	if read(t, filepath.Join(l.shared, "AGENTS.md")) != "shared instructions" {
		t.Error("the shared file must not be touched")
	}
}

func TestRestoreRepointsALinkThatChangedTarget(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	must(t, os.Remove(l.instr))
	must(t, os.Symlink(filepath.Join(l.shared, "skills"), l.instr))
	if _, err := Restore(l.state, "work", m.ID, l.root, nil, false); err != nil {
		t.Fatal(err)
	}
	if tgt, _ := os.Readlink(l.instr); tgt != filepath.Join(l.shared, "AGENTS.md") {
		t.Errorf("target %q", tgt)
	}
}

func TestRestoreNeverDeletesANonEmptyDirectoryThatReplacedALink(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	must(t, os.Remove(l.skills))
	must(t, os.MkdirAll(filepath.Join(l.skills, "x"), 0o755))
	writeFile(t, filepath.Join(l.skills, "x", "mine.md"), "gentle-ai wrote this", 0o644)
	// With prune on (a rollback after a failed run) the contents must survive too.
	res, err := Restore(l.state, "work", m.ID, l.root, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(l.skills, "x", "mine.md")) != "gentle-ai wrote this" {
		t.Error("a non-empty directory must not be deleted or pruned")
	}
	if res.Pruned != 0 {
		t.Errorf("pruned %d", res.Pruned)
	}
	notes := strings.Join(res.Notes, "\n")
	if !strings.Contains(notes, l.skills) || !strings.Contains(notes, "non-empty directory") {
		t.Errorf("notes:\n%s", notes)
	}
}

func TestRestoreReplacesAnEmptyDirectoryThatReplacedALink(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	must(t, os.Remove(l.skills))
	must(t, os.Mkdir(l.skills, 0o755))
	if _, err := Restore(l.state, "work", m.ID, l.root, nil, true); err != nil {
		t.Fatal(err)
	}
	if tgt, err := os.Readlink(l.skills); err != nil || tgt != filepath.Join(l.shared, "skills") {
		t.Errorf("%q %v", tgt, err)
	}
}

func TestRestoreRecreatesAMissingLinkAndKeepsPlainFilesRestoring(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	must(t, os.Remove(l.instr))
	writeFile(t, filepath.Join(l.root, "plain.md"), "changed", 0o644)
	res, err := Restore(l.state, "work", m.ID, l.root, nil, false)
	if err != nil || res.Restored < 2 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if read(t, filepath.Join(l.root, "plain.md")) != "plain" {
		t.Error("plain file not restored")
	}
	if _, err := os.Readlink(l.instr); err != nil {
		t.Error("link not recreated")
	}
}

func TestOldManifestsWithoutLinkRecordsStillDescribeAndCompare(t *testing.T) {
	m := &Manifest{ID: "x", Profile: "p"}
	if m.LinkedChanged() != nil || len(m.DescribeLinks(t.TempDir(), true)) != 0 {
		t.Error("no links, nothing to report")
	}
	_ = time.Now
}

func TestNestedLinkChangesInsideLinkedContentCountAsChanges(t *testing.T) {
	l := newLinkFixture(t)
	nested := filepath.Join(l.shared, "skills", "a", "n")
	must(t, os.Symlink("SKILL.md", nested))
	m := l.create(t)
	if len(m.LinkedChanged()) != 0 {
		t.Fatalf("unchanged: %v", m.LinkedChanged())
	}
	must(t, os.Remove(nested))
	must(t, os.Symlink("elsewhere", nested))
	if got := m.LinkedChanged(); len(got) != 1 || got[0] != l.skills {
		t.Errorf("a nested link that now points elsewhere is a change: %v", got)
	}
}

func TestLoadRejectsBadLinkRecords(t *testing.T) {
	for name, edit := range map[string]func(*LinkRecord){
		"copy name traversal": func(r *LinkRecord) { r.Copy = "../../x" },
		"status with a slash": func(r *LinkRecord) { r.Status = "a/b" },
	} {
		t.Run(name, func(t *testing.T) {
			l := newLinkFixture(t)
			m := l.create(t)
			tamper(t, l.fixture, m, func(m *Manifest) { edit(&m.Links[0]) })
			if _, err := Load(l.state, "work", m.ID); err == nil || !strings.Contains(err.Error(), "invalid manifest") {
				t.Errorf("err=%v", err)
			}
		})
	}
}
