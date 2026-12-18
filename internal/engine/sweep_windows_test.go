//go:build windows

package engine

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/diegoazh/kunshi/internal/link"
)

func sid(t *testing.T, s string) *windows.SID {
	t.Helper()
	v, err := windows.StringToSid(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestOwnerOfADirectoryICreatedIsMe(t *testing.T) {
	d := t.TempDir()
	st, err := os.Lstat(d)
	if err != nil {
		t.Fatal(err)
	}
	if !ownerIsCurrentUser(d, st) {
		t.Error("the owner of a directory this process created must be the current user")
	}
}

func TestOwnerOfSystemDirectoriesAndMissingPathsIsNotMe(t *testing.T) {
	sys := filepath.Join(os.Getenv("SystemRoot"), "System32") // owned by TrustedInstaller
	st, err := os.Lstat(sys)
	if err != nil {
		t.Fatal(err)
	}
	if ownerIsCurrentUser(sys, st) {
		t.Errorf("%s is not mine", sys)
	}
	if ownerIsCurrentUser(filepath.Join(t.TempDir(), "missing"), nil) {
		t.Error("an owner that cannot be read must never count as mine")
	}
}

func TestOwnerAllowedDecision(t *testing.T) {
	me, other := sid(t, "S-1-5-21-1-2-3-1001"), sid(t, "S-1-5-21-1-2-3-1002")
	admins, system := sid(t, "S-1-5-32-544"), sid(t, "S-1-5-18")
	for _, tt := range []struct {
		name     string
		owner    *windows.SID
		elevated bool
		want     bool
	}{
		{"me", me, false, true},
		{"me, elevated", me, true, true},
		{"another user", other, true, false},
		{"administrators, not elevated", admins, false, false},
		{"administrators, elevated", admins, true, true},
		{"system", system, true, false},
	} {
		if got := ownerAllowed(tt.owner, me, admins, tt.elevated); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

// holdOpen opens path without FILE_SHARE_DELETE, like a process that has the
// file open or mapped: it cannot be deleted until the handle is closed.
func holdOpen(t *testing.T, path string) windows.Handle {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// A file that is open (or mapped, like a Go toolchain's telemetry counter
// file) cannot be deleted on Windows until its holder lets go.
func TestSweepRetriesWhileAFileIsBrieflyHeldOpen(t *testing.T) {
	parent, state := t.TempDir(), t.TempDir()
	d := leftover(t, parent, state, t.TempDir())
	held := filepath.Join(d, "home", "AppData", "Roaming", "go", "telemetry", "local", "x.count")
	wr(t, held, "counter")
	h := holdOpen(t, held)
	go func() { time.Sleep(300 * time.Millisecond); windows.CloseHandle(h) }()
	removed, warns := sweepTemp(parent, state)
	if removed != 1 || len(warns) != 0 || exists(d) {
		t.Fatalf("removed=%d warns=%v exists=%v", removed, warns, exists(d))
	}
}

// The temporary HOME holds a junction to the profile root: neither the sweep
// nor the cleanup of a finished run may enter it.
func TestJunctionToTheProfileRootIsRemovedAndNeverEntered(t *testing.T) {
	root := filepath.Join(t.TempDir(), "profile-root")
	wr(t, filepath.Join(root, "SENTINEL"), "keep\n")
	wr(t, filepath.Join(root, "skills", "deep", "SENTINEL2"), "keep\n")

	parent, state := t.TempDir(), t.TempDir()
	d := leftover(t, parent, state, root)
	if st, err := os.Lstat(filepath.Join(d, "home", ".claude")); err != nil || st.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("fixture: expected a junction, got %v (%v)", st, err)
	}
	if removed, warns := sweepTemp(parent, state); removed != 1 || len(warns) != 0 {
		t.Fatalf("removed=%d warns=%v", removed, warns)
	}
	for _, p := range []string{"SENTINEL", filepath.Join("skills", "deep", "SENTINEL2")} {
		if !exists(filepath.Join(root, p)) {
			t.Errorf("the sweep entered the junction: %s is gone", p)
		}
	}

	// The cleanup of a finished run.
	work := filepath.Join(t.TempDir(), "work")
	wr(t, filepath.Join(work, "home", "x"), "x")
	if err := link.Dir(root, filepath.Join(work, "home", ".claude")); err != nil {
		t.Fatal(err)
	}
	if err := removeTree(work); err != nil {
		t.Fatal(err)
	}
	if exists(work) || !exists(filepath.Join(root, "SENTINEL")) || !exists(filepath.Join(root, "skills", "deep", "SENTINEL2")) {
		t.Errorf("cleanup: work exists=%v, root intact=%v", exists(work), exists(filepath.Join(root, "SENTINEL")))
	}
}

// A junction named like a temporary HOME is not a directory of ours.
func TestSweepIgnoresAJunctionWithOurPrefix(t *testing.T) {
	parent, state := t.TempDir(), t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	wr(t, filepath.Join(victim, ownerMarker), state+"\n")
	wr(t, filepath.Join(victim, "SENTINEL"), "keep\n")
	entry := filepath.Join(parent, tempPrefix+"junction")
	if err := link.Dir(victim, entry); err != nil {
		t.Fatal(err)
	}
	if removed, _ := sweepTemp(parent, state); removed != 0 {
		t.Errorf("removed=%d", removed)
	}
	if !exists(filepath.Join(victim, "SENTINEL")) || !exists(entry) {
		t.Error("a junction with our prefix must be left alone, with its target")
	}
}

func TestOwnerOfAMissingPathIsNotTheCurrentUser(t *testing.T) {
	if ownerIsCurrentUser(filepath.Join(t.TempDir(), "missing"), nil) {
		t.Error("an owner that cannot be read must never count as ours: nothing is deleted")
	}
}

func TestOwnerIsNotMeWhenTheTokenCannotBeRead(t *testing.T) {
	orig := tokenUser
	defer func() { tokenUser = orig }()
	tokenUser = func() (*windows.Tokenuser, error) { return nil, windows.ERROR_NO_TOKEN }
	if ownerIsCurrentUser(t.TempDir(), nil) {
		t.Error("nothing may be deleted when the current user is unknown")
	}
}

// Each system call behind the owner check can fail, and each failure must end
// in "not mine": nothing is deleted when the owner is unknown.
func TestOwnerCheckFailsClosedWhenAnyStepFails(t *testing.T) {
	me := sid(t, "S-1-5-21-1-2-3-1001")
	admins := sid(t, "S-1-5-32-544")
	origO, origA, origT := ownerSID, adminsSID, tokenUser
	t.Cleanup(func() { ownerSID, adminsSID, tokenUser = origO, origA, origT })
	tokenUser = func() (*windows.Tokenuser, error) {
		return &windows.Tokenuser{User: windows.SIDAndAttributes{Sid: me}}, nil
	}
	ownerSID = func(string) (*windows.SID, error) { return me, nil }
	adminsSID = func() (*windows.SID, error) { return admins, nil }
	if !ownerIsCurrentUser("x", nil) {
		t.Fatal("fixture: the owner is the current user")
	}
	ownerSID = func(string) (*windows.SID, error) { return nil, windows.ERROR_ACCESS_DENIED }
	if ownerIsCurrentUser("x", nil) {
		t.Error("an owner that cannot be read is not mine")
	}
	ownerSID = func(string) (*windows.SID, error) { return nil, nil }
	if ownerIsCurrentUser("x", nil) {
		t.Error("a descriptor without an owner is not mine")
	}
	ownerSID = func(string) (*windows.SID, error) { return me, nil }
	adminsSID = func() (*windows.SID, error) { return nil, windows.ERROR_NOT_SUPPORTED }
	if ownerIsCurrentUser("x", nil) {
		t.Error("when the Administrators SID cannot be built the answer is no")
	}
}
