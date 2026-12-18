//go:build !windows

package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The warning for a last-sync record that cannot be written names the record
// and the reason, not the temporary file the write went through.
func TestTheLastSyncWarningNamesTheRecordAndTheReasonNotATemporaryFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	x := newT(t)
	dir := filepath.Join(x.state, "last-sync")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	out := joined(x.result(rep, "work"))
	want := "warning: the last-sync record of this profile could not be written (" + filepath.Join(dir, "work.json") + ": permission denied); status may show an older result"
	if !strings.Contains(out, want) || strings.Contains(out, ".tmp-") {
		t.Errorf("want %q and no temporary name:\n%s", want, out)
	}
}
