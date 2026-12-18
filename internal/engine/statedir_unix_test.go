//go:build !windows

package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Same warning as on Windows: an existing state directory that others can
// read (or that someone else owns) may expose the tokens in backups. It is
// reported, never changed.
func TestSyncWarnsAboutAnExistingStateDirectoryOthersCanRead(t *testing.T) {
	x := newT(t)
	state := filepath.Join(x.dir, "shared-state")
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(state, 0o755); err != nil {
		t.Fatal(err)
	}
	x.state, x.env.StateDir = state, state
	rep, err := x.sync(SyncOptions{DryRun: true, Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Notes) != 1 || !strings.HasPrefix(rep.Notes[0], "warning: the state directory "+state) || !strings.Contains(rep.Notes[0], "group or other users (mode 0755)") || !strings.Contains(rep.Notes[0], "tokens") {
		t.Errorf("notes=%v", rep.Notes)
	}
	if st, _ := os.Stat(state); st.Mode().Perm() != 0o755 {
		t.Errorf("an existing state directory must not be changed: %v", st.Mode().Perm())
	}
	// A private one, and one that does not exist yet, raise nothing.
	private := filepath.Join(x.dir, "private-state")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{private, filepath.Join(x.dir, "new-state")} {
		x.state, x.env.StateDir = d, d
		if rep, err := x.sync(SyncOptions{DryRun: true, Profiles: []string{"work"}}); err != nil || len(rep.Notes) != 0 {
			t.Errorf("%s: err=%v notes=%v", d, err, rep.Notes)
		}
	}
}
