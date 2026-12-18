//go:build windows

package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/link"
)

// Windows paths are case-insensitive: a default profile written with another
// case than the agent's default root is still that root.
func TestPreflightDefaultRootIgnoresCaseOnWindows(t *testing.T) {
	x := newT(t)
	s := &syncer{env: x.env, cfg: x.cfg}
	p := x.cfg.Profiles[0]
	if !p.Default {
		t.Fatal("fixture: profile 0 must be the default profile")
	}
	p.Root = strings.ToUpper(p.Root)
	if err := s.preflight(p, x.env.pathsOf(p)); err != nil {
		t.Fatalf("preflight: %v", err)
	}
	p.Root = x.workRoot
	if err := s.preflight(p, x.env.pathsOf(p)); err == nil {
		t.Fatal("a default profile on another root must still be refused")
	}
}

// The documented rule is "configure the real directory": a profile root that
// is a junction is refused like a symlink root, before anything is written.
func TestAProfileRootThatIsAJunctionIsRefused(t *testing.T) {
	x := newT(t)
	realRoot := filepath.Join(x.dir, "real-root")
	if err := os.Rename(x.workRoot, realRoot); err != nil {
		t.Fatal(err)
	}
	if err := link.Dir(realRoot, x.workRoot); err != nil {
		t.Fatal(err)
	}
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusFailed || r.Err == nil || !strings.Contains(r.Err.Error(), "is a junction; configure the real directory") {
		t.Fatalf("%v %v", r.Status, r.Err)
	}
	if r.BackupID != "" || exists(filepath.Join(realRoot, "skills", "gentle-skill")) {
		t.Error("nothing may be backed up or written for a refused root")
	}
}

// The junction this tool itself creates in a temporary HOME (to point .claude
// at the profile root) is not a profile root and is not refused.
func TestTheJunctionTheToolCreatesInItsTempHomeIsNotRefused(t *testing.T) {
	x := newT(t)
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if r := x.result(rep, "work"); r.Status == StatusFailed {
		t.Fatalf("%v\n%s", r.Err, joined(r))
	}
}
