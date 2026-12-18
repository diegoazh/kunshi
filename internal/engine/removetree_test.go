package engine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/config"
)

func withRemove(t *testing.T, retries []time.Duration, rm func(string) error) *[]time.Duration {
	t.Helper()
	oldRm, oldEntry, oldRetries, oldPause := rmTree, rmEntry, removeRetries, pause
	var paused []time.Duration
	// The fake sees every removal as a path: the entries of an opened
	// directory as well as the directory itself.
	rmTree, removeRetries, pause = rm, retries, func(d time.Duration) { paused = append(paused, d) }
	rmEntry = func(r *os.Root, name string) error { return rm(filepath.Join(r.Name(), name)) }
	t.Cleanup(func() { rmTree, rmEntry, removeRetries, pause = oldRm, oldEntry, oldRetries, oldPause })
	return &paused
}

// busyDir is a directory with one child, so a removal has exactly one thing to fail on.
func busyDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "x")
	wr(t, filepath.Join(d, "child", "f"), "x")
	return d
}

func TestRemoveTreeRetriesUntilItWorks(t *testing.T) {
	d := busyDir(t)
	calls := 0
	paused := withRemove(t, []time.Duration{1, 2, 3, 4}, func(p string) error {
		if filepath.Base(p) != "child" {
			return os.RemoveAll(p)
		}
		if calls++; calls < 3 {
			return errors.New("busy")
		}
		return os.RemoveAll(p)
	})
	if err := removeTree(d); err != nil || calls != 3 || len(*paused) != 2 || exists(d) {
		t.Errorf("err=%v calls=%d paused=%v", err, calls, *paused)
	}
}

func TestRemoveTreeGivesUpWithTheLastErrorAfterTheBoundedRetries(t *testing.T) {
	d := busyDir(t)
	calls := 0
	paused := withRemove(t, []time.Duration{1, 2}, func(string) error { calls++; return errors.New("busy") })
	if err := removeTree(d); err == nil || err.Error() != "busy" || calls != 3 || len(*paused) != 2 {
		t.Errorf("err=%v calls=%d paused=%v", err, calls, *paused)
	}
}

func TestRemoveTreeDoesNotRetryWithoutRetries(t *testing.T) {
	d := busyDir(t)
	calls := 0
	withRemove(t, nil, func(string) error { calls++; return errors.New("busy") })
	if err := removeTree(d); err == nil || calls != 1 {
		t.Errorf("err=%v calls=%d", err, calls)
	}
}

func TestRetriesAreBoundedAndOnlyOnWindows(t *testing.T) {
	var total time.Duration
	for _, d := range defaultRemoveRetries() {
		total += d
	}
	if total > 8*time.Second {
		t.Errorf("retries take %v in all; keep a sync's cleanup short", total)
	}
}

func TestSeedGentleAIHomeFailsWhenItsDirectoryCannotBeCreated(t *testing.T) {
	d := t.TempDir()
	file := filepath.Join(d, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := seedGentleAIHome(filepath.Join(file, "gai"), filepath.Join(d, "state.json")); err == nil {
		t.Error("a directory below a regular file cannot be created")
	}
}

func TestSavePendingFailsWhenTheStateDirectoryCannotBeCreated(t *testing.T) {
	d := t.TempDir()
	file := filepath.Join(d, "state")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	rc := ruleCtx{env: Env{StateDir: file}, p: config.Profile{Name: "work"}}
	if err := rc.savePending(pendingRec{Blocks: []string{"b"}}); err == nil {
		t.Error("a state directory that is a file cannot hold the record")
	}
}

// Every entry is tried and the first error is the one returned, not the last.
func TestRemoveEntriesReturnsTheFirstErrorAndTriesTheRest(t *testing.T) {
	d := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		wr(t, filepath.Join(d, n), "x")
	}
	root, err := os.OpenRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	st, err := os.Lstat(d)
	if err != nil {
		t.Fatal(err)
	}
	old := rmEntry
	t.Cleanup(func() { rmEntry = old })
	rmEntry = func(r *os.Root, name string) error {
		if name == "b" {
			return old(r, name)
		}
		return errors.New("busy " + name)
	}
	if err := removeEntries(root, st); err == nil || err.Error() != "busy a" {
		t.Errorf("the first error is the one returned: %v", err)
	}
	if exists(filepath.Join(d, "b")) {
		t.Error("an entry after the first failure is still removed")
	}
}

// An entry is removed from the directory that was opened, not from whatever its
// path leads to when the entry is removed.
func TestRemoveEntriesWorksThroughTheOpenDirectoryWhenItsPathIsSwapped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a directory that is open cannot be renamed on Windows, so it cannot be swapped either")
	}
	d := filepath.Join(t.TempDir(), "home")
	wr(t, filepath.Join(d, "tree", "f"), "x")
	victim, files := victimTree(t, 3)
	wr(t, filepath.Join(victim, "tree", "f"), "keep\n")
	files = append(files, filepath.Join(victim, "tree", "f"))
	root, err := os.OpenRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	st, err := os.Lstat(d)
	if err != nil {
		t.Fatal(err)
	}
	real, swapped := rmEntry, false
	t.Cleanup(func() { rmEntry = real })
	rmEntry = func(r *os.Root, name string) error {
		if !swapped {
			swapped = true
			if err := os.Rename(d, d+".orig"); err != nil {
				t.Fatal(err)
			}
			linkOrSkip(t, victim, d)
		}
		return real(r, name)
	}
	if err := removeEntries(root, st); err != nil {
		t.Fatal(err)
	}
	if !allExist(files) {
		t.Error("an entry was removed through the path: a file outside the directory is gone")
	}
	if exists(filepath.Join(d+".orig", "tree")) {
		t.Error("the entry of the directory that was opened is removed")
	}
}
