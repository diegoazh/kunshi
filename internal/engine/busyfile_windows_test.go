//go:build windows

package engine

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A file that is really open (no delete sharing) makes the removal fail on
// Windows. The directory must still carry its owner marker afterwards, so the
// next sweep claims it and finishes the job once the holder is gone.
func TestABusyFileKeepsTheMarkerAndALaterSweepFinishes(t *testing.T) {
	parent, state := t.TempDir(), t.TempDir()
	d := leftover(t, parent, state, t.TempDir())
	busy := filepath.Join(d, "home", "busy.txt")
	wr(t, busy, "in use")
	old := removeRetries
	removeRetries = nil // do not wait for the holder in this test
	t.Cleanup(func() { removeRetries = old })
	h := holdOpen(t, busy)
	if removed, warns := sweepTemp(parent, state); removed != 0 || len(warns) != 1 {
		windows.CloseHandle(h)
		t.Fatalf("a busy file must make the removal fail: removed=%d warns=%v", removed, warns)
	}
	if !exists(filepath.Join(d, ownerMarker)) {
		windows.CloseHandle(h)
		t.Fatal("the marker must survive a partial removal")
	}
	if exists(filepath.Join(d, "home", ".claude.json")) {
		t.Error("the copy of agent state is deleted first")
	}
	windows.CloseHandle(h)
	if removed, warns := sweepTemp(parent, state); removed != 1 || len(warns) != 0 || exists(d) {
		t.Errorf("the next sweep must finish: removed=%d warns=%v exists=%v", removed, warns, exists(d))
	}
}
