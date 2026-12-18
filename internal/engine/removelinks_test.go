package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/link"
)

// victimTree is a directory outside any temporary HOME with files that must
// survive every removal in this file.
func victimTree(t *testing.T, n int) (string, []string) {
	t.Helper()
	v := t.TempDir()
	var files []string
	for i := 0; i < n; i++ {
		f := filepath.Join(v, fmt.Sprintf("sub%d", i%3), fmt.Sprintf("SENTINEL%d", i))
		wr(t, f, "keep\n")
		files = append(files, f)
	}
	return v, files
}

func allExist(files []string) bool {
	for _, f := range files {
		if !exists(f) {
			return false
		}
	}
	return true
}

func linkOrSkip(t *testing.T, target, at string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := link.Dir(target, at); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
}

// Links at the top level and nested deep are unlinked, never entered.
func TestRemoveTreeNeverEntersALinkAtAnyDepth(t *testing.T) {
	victim, files := victimTree(t, 6)
	dir := t.TempDir()
	wr(t, filepath.Join(dir, ownerMarker), "state\n")
	wr(t, filepath.Join(dir, "home", ".claude.json"), "FAKE-SECRET")
	linkOrSkip(t, victim, filepath.Join(dir, "top"))
	linkOrSkip(t, victim, filepath.Join(dir, "home", ".claude"))
	linkOrSkip(t, victim, filepath.Join(dir, "a", "b", "c", "deep"))
	if err := removeTree(dir); err != nil {
		t.Fatal(err)
	}
	if exists(dir) {
		t.Error("the directory must be gone")
	}
	if !allExist(files) {
		t.Error("a link was followed and files outside were deleted")
	}
}

// The directory itself is a link: nothing behind it may be deleted.
func TestRemoveTreeRefusesALinkAsTheDirectoryItself(t *testing.T) {
	victim, files := victimTree(t, 6)
	wr(t, filepath.Join(victim, ownerMarker), "state\n")
	at := filepath.Join(t.TempDir(), "kunshi-link")
	linkOrSkip(t, victim, at)
	if err := removeTree(at); err == nil {
		t.Error("a link given as the directory must be refused")
	}
	if !allExist(files) || !exists(filepath.Join(victim, ownerMarker)) {
		t.Error("the target of a link was emptied")
	}
}

func TestRemoveTreeRefusesARegularFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	wr(t, f, "x")
	if err := removeTree(f); err == nil || !exists(f) {
		t.Errorf("a file is not a temporary HOME: err=%v", err)
	}
}

func TestRemoveTreeOfAMissingDirectoryIsSuccess(t *testing.T) {
	if err := removeTree(filepath.Join(t.TempDir(), "gone")); err != nil {
		t.Error(err)
	}
}

func TestRemoveTreeRemovesTheMarkerEvenWhenItIsADirectoryOrALink(t *testing.T) {
	victim, files := victimTree(t, 3)
	d1 := t.TempDir()
	wr(t, filepath.Join(d1, ownerMarker, "inner"), "x")
	wr(t, filepath.Join(d1, "f"), "x")
	d2 := t.TempDir()
	linkOrSkip(t, victim, filepath.Join(d2, ownerMarker))
	for _, d := range []string{d1, d2} {
		if err := removeTree(d); err != nil || exists(d) {
			t.Errorf("err=%v exists=%v", err, exists(d))
		}
	}
	if !allExist(files) {
		t.Error("the marker link was followed")
	}
}

// A top directory that cannot be read is a failure with the marker kept, not
// a success.
func TestRemoveTreeReportsAnUnreadableTopDirectory(t *testing.T) {
	if os.Getuid() == 0 || os.PathSeparator == '\\' {
		t.Skip("permission bits do not stop this user")
	}
	d := t.TempDir()
	wr(t, filepath.Join(d, ownerMarker), "state\n")
	wr(t, filepath.Join(d, "f"), "x")
	if err := os.Chmod(d, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(d, 0o755) })
	err := removeTree(d)
	os.Chmod(d, 0o755)
	if err == nil {
		t.Error("an unreadable directory must not be reported as removed")
	}
	if !exists(filepath.Join(d, ownerMarker)) {
		t.Error("the marker must stay so a later sweep still owns the directory")
	}
}

// The handle must be the directory that was inspected: if it is not, nothing
// is removed.
func TestRemoveEntriesRefusesADirectoryThatIsNotTheOneInspected(t *testing.T) {
	d, other := t.TempDir(), t.TempDir()
	wr(t, filepath.Join(d, "f"), "x")
	root, err := os.OpenRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	st, err := os.Lstat(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := removeEntries(root, st); err == nil || !exists(filepath.Join(d, "f")) {
		t.Errorf("err=%v: a swapped directory must be refused untouched", err)
	}
}

func TestRemoveTreeReportsAPathItCannotInspect(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows reports a path below a file as not found")
	}
	f := filepath.Join(t.TempDir(), "f")
	wr(t, f, "x")
	if err := removeTree(filepath.Join(f, "below")); err == nil {
		t.Error("a path below a regular file cannot be inspected: that is an error, not a missing directory")
	}
}

// A refusal is not a busy file: waiting for it to go away would only delay the
// report (6.5 s on Windows).
func TestRemoveTreeDoesNotRetryARefusal(t *testing.T) {
	victim, files := victimTree(t, 3)
	at := filepath.Join(t.TempDir(), "kunshi-link")
	linkOrSkip(t, victim, at)
	f := filepath.Join(t.TempDir(), "f")
	wr(t, f, "x")
	paused := withRemove(t, []time.Duration{1, 2, 3}, os.RemoveAll)
	for _, p := range []string{at, f} {
		if err := removeTree(p); err == nil {
			t.Errorf("%s must be refused", p)
		}
	}
	if len(*paused) != 0 {
		t.Errorf("a refusal was retried: %v", *paused)
	}
	if !allExist(files) {
		t.Error("the target of the link was emptied")
	}
}
