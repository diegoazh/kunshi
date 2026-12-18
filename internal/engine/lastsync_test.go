package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

func TestFailureReasonDropsThePathOfAFileOperation(t *testing.T) {
	_, err := os.ReadFile(filepath.Join(t.TempDir(), "missing"))
	if got := failureReason(err); got != "no such file or directory" && !strings.Contains(got, "cannot find") {
		t.Errorf("failureReason = %q", got)
	}
	if got := failureReason(errors.New("plain")); got != "plain" {
		t.Errorf("failureReason = %q", got)
	}
}

// A last-sync record that is a link is not written through, and the warning
// says so once, with the record's path and not twice.
func TestTheLastSyncWarningForALinkedRecord(t *testing.T) {
	testutil.NeedSymlinks(t)
	x := newT(t)
	dir := filepath.Join(x.state, "last-sync")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(x.dir, "elsewhere.json"), filepath.Join(dir, "work.json")); err != nil {
		t.Fatal(err)
	}
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	out := joined(x.result(rep, "work"))
	if want := "(" + filepath.Join(dir, "work.json") + ": path is a symlink)"; !strings.Contains(out, want) {
		t.Errorf("want %q:\n%s", want, out)
	}
}
