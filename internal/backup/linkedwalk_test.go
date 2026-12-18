package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

// A link that leads to an ancestor of this tool's state directory must not
// make the copy walk into its own output (until the path is too long): the
// state directory is listed as skipped, with the reason, and the digest taken
// later agrees with the copy.
func TestALinkToAnAncestorOfTheStateDirectoryNeverCopiesTheStateDirectory(t *testing.T) {
	d := t.TempDir()
	state, root, shared := filepath.Join(d, "state"), filepath.Join(d, "root"), filepath.Join(d, "dotfiles")
	must(t, os.MkdirAll(root, 0o755))
	must(t, os.MkdirAll(shared, 0o755))
	writeFile(t, filepath.Join(shared, "keep.md"), "keep", 0o644)
	must(t, os.MkdirAll(state, 0o700))
	writeFile(t, filepath.Join(state, "old.txt"), "state content", 0o600)
	// root/home leads to the directory that holds both the state and the dotfiles.
	home := filepath.Join(root, "home")
	testutil.DirLink(t, d, home)
	m, err := Create(state, "work", t0, []Target{{Path: home, Dir: true}}, "v")
	must(t, err)
	r := m.Links[0]
	if r.Status != StatusPartial || r.Reason != "" || len(r.Skipped) != 1 || !strings.HasSuffix(r.Skipped[0], "/state: "+reasonStateDir) {
		t.Fatalf("the state directory must be the only skipped item, with its reason: %+v", r)
	}
	copyRoot := filepath.Join(state, "backups", "work", m.ID, "linked", r.Copy)
	var inCopy []string
	must(t, filepath.WalkDir(copyRoot, func(p string, _ fs.DirEntry, err error) error {
		if rel, _ := filepath.Rel(copyRoot, p); err == nil && strings.Contains(filepath.ToSlash(rel), "/state/") {
			inCopy = append(inCopy, rel)
		}
		return err
	}))
	if len(inCopy) != 0 {
		t.Errorf("the copy holds the state directory: %v", inCopy)
	}
	if read(t, filepath.Join(copyRoot, filepath.Base(d), "dotfiles", "keep.md")) != "keep" {
		t.Error("the rest of the linked content was not copied")
	}
	if got := m.LinkedChanged(); len(got) != 0 {
		t.Errorf("copy and digest must agree: %v", got)
	}
	// What the leak scan reads does not enter the state directory either, and says so.
	writeFile(t, filepath.Join(shared, "new.md"), "x", 0o644)
	sets := m.LinkedScanSets(state)
	if len(sets) != 1 || !strings.Contains(sets[0].Note, "state directory") {
		t.Fatalf("sets=%+v", sets)
	}
	for _, f := range sets[0].Files {
		if strings.Contains(filepath.ToSlash(f), "/state/") {
			t.Errorf("scanned %s", f)
		}
	}
}

// A link that leads into the state directory itself is not copied at all.
func TestALinkIntoTheStateDirectoryIsNotCopied(t *testing.T) {
	d := t.TempDir()
	state, root := filepath.Join(d, "state"), filepath.Join(d, "root")
	must(t, os.MkdirAll(filepath.Join(state, "backups"), 0o700))
	must(t, os.MkdirAll(root, 0o755))
	l := filepath.Join(root, "inner")
	testutil.DirLink(t, filepath.Join(state, "backups"), l)
	m, err := Create(state, "work", t0, []Target{{Path: l, Dir: true}}, "v")
	must(t, err)
	if r := m.Links[0]; r.Status != StatusUnavailable || r.Copy != "" || !strings.Contains(r.Reason, "state directory") {
		t.Errorf("%+v", r)
	}
	if got := m.LinkedChanged(); len(got) != 0 {
		t.Errorf("unchanged: %v", got)
	}
}

// One file that vanishes during the walk is skipped and listed; the files after
// it are still read, and the walk is not stopped.
func TestAVanishedFileIsSkippedAndTheWalkContinues(t *testing.T) {
	d := t.TempDir()
	for _, n := range []string{"a.md", "b.md", "c.md"} {
		writeFile(t, filepath.Join(d, n), n, 0o644)
	}
	w := runLinkedWalk(d, "", func(it linkedItem) (string, error) {
		if filepath.Base(it.abs) == "a.md" {
			must(t, os.Remove(filepath.Join(d, "b.md"))) // gone after the directory was listed
		}
		return hashPath(it.abs)
	}, nil)
	if w.stopped != nil || len(w.skipped) != 1 || !strings.Contains(w.skipped[0], "/b.md: ") {
		t.Fatalf("stopped=%v skipped=%v", w.stopped, w.skipped)
	}
	if !strings.Contains(strings.Join(w.skipped, ""), "no such file") && runtime.GOOS != "windows" {
		t.Errorf("the reason is lost: %v", w.skipped)
	}
}

// A walk that is stopped is written the same way by the copy and by the digest.
func TestAStoppedWalkWritesTheSameDigestWhateverTheReason(t *testing.T) {
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "a.md"), "a", 0o644)
	file := func(it linkedItem) (string, error) { return hashPath(it.abs) }
	one := runLinkedWalk(d, "", file, func(linkedItem) error { return errors.New("first reason") })
	two := runLinkedWalk(d, "", file, func(linkedItem) error { return errors.New("another reason") })
	if one.stopped == nil || one.digest() != two.digest() {
		t.Errorf("the reason must not be part of the digest: %v", one.stopped)
	}
}

// A partial record prints why it is partial, whatever the reason.
func TestDescribeLinksPrintsTheReasonOfAPartialRecord(t *testing.T) {
	m := &Manifest{ID: "B", Profile: "work", Links: []LinkRecord{{Path: filepath.Join(t.TempDir(), "skills"), Target: "t", Status: StatusPartial, Reason: "walk stopped: boom", Copy: "0001", Skipped: []string{"skills/x: permission denied"}}}}
	lines := strings.Join(m.DescribeLinks(t.TempDir(), true), "\n")
	for _, w := range []string{"not read completely: walk stopped: boom", "could not be backed up: skills/x: permission denied"} {
		if !strings.Contains(lines, w) {
			t.Errorf("report lacks %q:\n%s", w, lines)
		}
	}
}

// Content that was only partly read is never called unchanged, and the leak
// scan reads all of it with a note, although the part that was compared did not change.
func TestPartlyReadLinkedContentIsNeverUnchangedAndIsScanned(t *testing.T) {
	l := newLinkFixture(t)
	writeFile(t, filepath.Join(l.shared, "skills", "b.md"), "b", 0o644)
	old := maxLinkedFiles
	maxLinkedFiles = 1
	t.Cleanup(func() { maxLinkedFiles = old })
	m := l.create(t)
	r := l.record(t, m, l.skills)
	if r.Status != StatusPartial {
		t.Fatalf("%+v", r)
	}
	if got := m.LinkedChanged(); len(got) != 0 {
		t.Fatalf("the compared part did not change: %v", got)
	}
	var set *ScanSet
	sets := m.LinkedScanSets(l.state)
	for i := range sets {
		if sets[i].Path == l.skills {
			set = &sets[i]
		}
	}
	if set == nil || len(set.Files) != 1 || !strings.Contains(set.Note, "never compared") || !strings.Contains(set.Note, "all of it that can be read is scanned") || !strings.Contains(set.Note, "limit") {
		t.Fatalf("a partly compared link must be scanned, with a note: %+v", sets)
	}
	for _, kept := range []bool{false, true} {
		for _, line := range m.DescribeLinks(l.state, kept) {
			if strings.Contains(line, "-> "+filepath.Join(l.shared, "skills")) && strings.Contains(line, "unchanged") {
				t.Errorf("never unchanged for a partial record (copiesKept=%v): %s", kept, line)
			}
		}
	}
	if lines := strings.Join(m.DescribeLinks(l.state, false), "\n"); !strings.Contains(lines, "only be partly read") {
		t.Errorf("the report must say why:\n%s", lines)
	}
}

// The state directory is recognised by what it is, not by how its path is
// spelled: on a case-insensitive volume a state path typed with other case must
// not let the copy walk into itself.
func TestTheStateDirectoryIsRecognisedWhateverTheCaseOfItsPath(t *testing.T) {
	d := t.TempDir()
	state, root := filepath.Join(d, "state"), filepath.Join(d, "root")
	must(t, os.MkdirAll(state, 0o700))
	must(t, os.MkdirAll(root, 0o755))
	spelled := filepath.Join(d, "STATE")
	if _, err := os.Stat(spelled); err != nil {
		t.Skip("this volume is case-sensitive: there is no other spelling of the same directory")
	}
	writeFile(t, filepath.Join(d, "keep.md"), "keep", 0o644)
	home := filepath.Join(root, "home")
	testutil.DirLink(t, d, home)
	m, err := Create(spelled, "work", t0, []Target{{Path: home, Dir: true}}, "v")
	must(t, err)
	r := m.Links[0]
	if r.Status != StatusPartial || r.Reason != "" || len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0], reasonStateDir) {
		t.Fatalf("the state directory must be skipped, once: %+v", r)
	}
	if got := m.LinkedChanged(); len(got) != 0 {
		t.Errorf("copy and digest must agree: %v", got)
	}
	// A link into the state directory, typed with the other case, is not copied.
	inner := filepath.Join(root, "inner")
	testutil.DirLink(t, filepath.Join(d, "STATE", "backups"), inner)
	m2, err := Create(state, "work", t0.Add(1e9), []Target{{Path: inner, Dir: true}}, "v")
	must(t, err)
	if r := m2.Links[0]; r.Status != StatusUnavailable || r.Copy != "" || !strings.Contains(r.Reason, "state directory") {
		t.Errorf("%+v", r)
	}
}
