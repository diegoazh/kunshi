//go:build !windows

package backup

import (
	"path/filepath"
	"strings"
	"testing"
)

// A manifest written on Windows can be restored only there: a junction cannot
// be created elsewhere, and the restore says so instead of writing anything.
func TestRestoreRefusesAJunctionEntryOffWindows(t *testing.T) {
	state, root := t.TempDir(), t.TempDir()
	p := filepath.Join(root, "skills")
	m := Manifest{Version: 1, ID: "20261216T000000Z", Profile: "p",
		Entries: []Entry{{Path: p, Kind: kindJunction, Link: filepath.Join(root, "x")}}}
	writeManifest(t, state, m)
	_, err := Restore(state, "p", m.ID, root, nil, false)
	if err == nil || !strings.Contains(err.Error(), "junction") {
		t.Fatalf("err=%v", err)
	}
}
