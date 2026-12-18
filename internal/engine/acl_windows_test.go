//go:build windows

package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

func dacl(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

// grantUsersRead makes everything created below dir readable by the Users
// group, like a shared location.
func grantUsersRead(t *testing.T, dir string) {
	t.Helper()
	if out, err := exec.Command("icacls", dir, "/grant", "*S-1-5-32-545:(OI)(CI)R").CombinedOutput(); err != nil {
		t.Skipf("cannot grant Users read access here: %v: %s", err, out)
	}
}

// The state directory, its backups and the per-profile records are created
// with a protected access list, even below a location that others can read;
// a profile root is never touched.
func TestSyncCreatesPrivateStateAndLeavesProfileRootsAclAlone(t *testing.T) {
	x := newT(t)
	shared := filepath.Join(x.dir, "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	grantUsersRead(t, shared)
	x.state = filepath.Join(shared, "state")
	x.env.StateDir = x.state
	rootAcl := dacl(t, x.workRoot)
	if _, err := x.sync(SyncOptions{Profiles: []string{"work"}}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{x.state, filepath.Join(x.state, "last-sync"), filepath.Join(x.state, "gentle-ai-home", "work"), filepath.Join(x.state, "backups")} {
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			t.Fatalf("%s should exist: %v", p, err)
		}
		if got := fsutil.ReadableByOthers(p); got != "" {
			t.Errorf("%s is readable by %s", p, got)
		}
	}
	if got := dacl(t, x.workRoot); got != rootAcl {
		t.Errorf("the profile root's access list changed:\n%s\n%s", rootAcl, got)
	}
}

func TestSyncWarnsAboutAnExistingStateDirectoryOthersCanRead(t *testing.T) {
	x := newT(t)
	shared := filepath.Join(x.dir, "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	grantUsersRead(t, shared)
	state := filepath.Join(shared, "state")
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	x.state = state
	x.env.StateDir = state
	before := dacl(t, state)
	rep, err := x.sync(SyncOptions{DryRun: true, Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Notes) != 1 || !strings.HasPrefix(rep.Notes[0], "warning: the state directory") || !strings.Contains(rep.Notes[0], "Users") {
		t.Errorf("notes=%v", rep.Notes)
	}
	if dacl(t, state) != before {
		t.Error("an existing state directory's access list must not be changed silently")
	}
	// A private state directory raises no warning.
	x.state = filepath.Join(shared, "private-state")
	x.env.StateDir = x.state
	if err := fsutil.MkdirPrivate(x.state); err != nil {
		t.Fatal(err)
	}
	rep, err = x.sync(SyncOptions{DryRun: true, Profiles: []string{"work"}})
	if err != nil || len(rep.Notes) != 0 {
		t.Errorf("err=%v notes=%v", err, rep.Notes)
	}
}
