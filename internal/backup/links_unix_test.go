//go:build !windows

package backup

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func mkfifo(t *testing.T, p string) {
	t.Helper()
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
}

// withTimeout fails the test instead of hanging when the code reads a FIFO.
func withTimeout(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("hung: a special file was read")
	}
}

func TestSpecialFilesAreListedNeverReadAndNeverAbort(t *testing.T) {
	l := newLinkFixture(t)
	fifoInRoot := filepath.Join(l.root, "events.fifo")
	mkfifo(t, fifoInRoot)
	mkfifo(t, filepath.Join(l.shared, "skills", "a", "pipe"))
	l.targets = append(l.targets, Target{Path: fifoInRoot})
	var m *Manifest
	withTimeout(t, func() { m = l.create(t) })
	if e := m.Entries[fileEntry(t, m, "events.fifo")]; e.Kind != kindSpecial || e.Blob != "" || e.SHA256 != "" {
		t.Errorf("managed special file: %+v", e)
	}
	if r := l.record(t, m, l.skills); len(r.Special) != 1 || r.Special[0] != "skills/a/pipe" {
		t.Errorf("special in linked content: %+v", r)
	}
	lines := strings.Join(m.DescribeLinks(l.state, true), "\n")
	if !strings.Contains(lines, "skills/a/pipe") || !strings.Contains(lines, "never read") || !strings.Contains(lines, "special file "+fifoInRoot+" is not backed up") {
		t.Errorf("report:\n%s", lines)
	}
	// Comparing and restoring must not read them either, and leave them alone.
	withTimeout(t, func() {
		if _, err := Changed(m); err != nil {
			t.Error(err)
		}
		if got := m.LinkedChanged(); len(got) != 0 {
			t.Errorf("unchanged: %v", got)
		}
		if _, err := Restore(l.state, "work", m.ID, l.root, nil, true); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.Lstat(fifoInRoot); err != nil {
		t.Error("the special file must be left alone")
	}
}

func TestUnreadableFileInsideLinkedContentIsListedNotFatal(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}
	l := newLinkFixture(t)
	p := filepath.Join(l.shared, "skills", "a", "locked.md")
	writeFile(t, p, "x", 0o000)
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	m := l.create(t)
	r := l.record(t, m, l.skills)
	if r.Status != StatusPartial || len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0], "skills/a/locked.md") {
		t.Errorf("%+v", r)
	}
}

func TestUnreadableLinkTargetIsListedAsNotBackedUp(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}
	l := newLinkFixture(t)
	p := filepath.Join(l.shared, "AGENTS.md")
	must(t, os.Chmod(p, 0o000))
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	m := l.create(t)
	if r := l.record(t, m, l.instr); r.Status != StatusUnavailable {
		t.Errorf("%+v", r)
	}
}

func TestLinkToASpecialFileIsListedAsNotBackedUp(t *testing.T) {
	l := newLinkFixture(t)
	fifo := filepath.Join(l.shared, "pipe")
	mkfifo(t, fifo)
	toFifo := filepath.Join(l.root, "events")
	must(t, os.Symlink(fifo, toFifo))
	l.targets = append(l.targets, Target{Path: toFifo})
	var m *Manifest
	withTimeout(t, func() { m = l.create(t) })
	r := l.record(t, m, toFifo)
	if r.Status != StatusUnavailable || !strings.Contains(r.Reason, "special file") {
		t.Errorf("%+v", r)
	}
	withTimeout(t, func() {
		if got := m.LinkedChanged(); len(got) != 0 {
			t.Errorf("unchanged: %v", got)
		}
	})
}

// One unreadable directory is skipped and listed; the rest of the linked
// content is still copied, and the digest taken later agrees with the copy, so
// untouched content is not reported as changed.
func TestUnreadableDirectoryIsSkippedTheRestIsCopiedAndNothingIsFalselyChanged(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}
	l := newLinkFixture(t)
	locked := filepath.Join(l.shared, "skills", "locked")
	must(t, os.MkdirAll(locked, 0o755))
	writeFile(t, filepath.Join(locked, "f.md"), "x", 0o644)
	writeFile(t, filepath.Join(l.shared, "skills", "z-after.md"), "after", 0o644)
	must(t, os.Chmod(locked, 0o000))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	m := l.create(t)
	r := l.record(t, m, l.skills)
	if r.Status != StatusPartial || r.Reason != "" || len(r.Skipped) != 1 || !strings.HasPrefix(r.Skipped[0], "skills/locked: ") {
		t.Fatalf("only the unreadable directory is skipped: %+v", r)
	}
	if read(t, filepath.Join(l.state, "backups", "work", m.ID, "linked", r.Copy, "skills", "z-after.md")) != "after" {
		t.Error("what comes after the unreadable directory was not copied")
	}
	if got := m.LinkedChanged(); len(got) != 0 {
		t.Errorf("untouched content reported as changed: %v", got)
	}
	writeFile(t, filepath.Join(l.shared, "skills", "z-after.md"), "written", 0o644)
	if got := m.LinkedChanged(); len(got) != 1 {
		t.Errorf("a real change must still be seen: %v", got)
	}
}

// The leak scan lists what it can read and says how many items it could not.
func TestScanFilesSaysWhichPartIsUnreadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "a.md"), "a", 0o644)
	for _, n := range []string{"locked1", "locked2"} {
		p := filepath.Join(d, n)
		must(t, os.Mkdir(p, 0o755))
		must(t, os.Chmod(p, 0o000))
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	}
	files, note := ScanFiles(d)
	if len(files) != 1 || !strings.Contains(note, "2 item(s) were not read") || !strings.Contains(note, "permission denied") {
		t.Errorf("files=%v note=%q", files, note)
	}
}
