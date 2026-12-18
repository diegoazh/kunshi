package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/link"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// leftover builds a temporary-HOME leftover the way a killed run leaves it: a
// directory with our prefix, an owner marker and a link into a profile root.
func leftover(t *testing.T, parent, marker, root string) string {
	t.Helper()
	d, err := os.MkdirTemp(parent, tempPrefix)
	if err != nil {
		t.Fatal(err)
	}
	wr(t, filepath.Join(d, "home", ".claude.json"), `{"userID":"FAKE-SECRET"}`)
	// A symlink on unix, a junction on Windows: the same hazard.
	if err := link.Dir(root, filepath.Join(d, "home", ".claude")); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
	if marker != "" {
		wr(t, filepath.Join(d, ownerMarker), marker+"\n")
	}
	return d
}

func TestSweepRemovesOnlyOurOwnMarkedLeftoversAndNeverFollowsLinks(t *testing.T) {
	parent, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	root := filepath.Join(t.TempDir(), "profile-root")
	wr(t, filepath.Join(root, "SENTINEL"), "keep\n")
	wr(t, filepath.Join(root, "skills", "SENTINEL2"), "keep\n")

	mine := leftover(t, parent, state, root)
	otherState := leftover(t, parent, filepath.Join(t.TempDir(), "other-state"), root)
	noMarker := leftover(t, parent, "", root)
	foreignName := filepath.Join(parent, "not-ours-1")
	wr(t, filepath.Join(foreignName, ownerMarker), state+"\n")

	// A link with our prefix pointing at a marked directory: neither the link
	// nor its target may be touched.
	victim := filepath.Join(t.TempDir(), "victim")
	wr(t, filepath.Join(victim, ownerMarker), state+"\n")
	wr(t, filepath.Join(victim, "SENTINEL3"), "keep\n")
	linkEntry := filepath.Join(parent, tempPrefix+"link")
	testutil.DirLink(t, victim, linkEntry) // a junction on Windows
	// A marker that is itself a link to a file containing our state dir: a file
	// symlink, which a Windows account without the privilege cannot make.
	linkedMarker := filepath.Join(parent, tempPrefix+"linkedmarker")
	if err := os.Mkdir(linkedMarker, 0o700); err != nil {
		t.Fatal(err)
	}
	mfile := filepath.Join(t.TempDir(), "m")
	wr(t, mfile, state+"\n")
	if err := os.Symlink(mfile, filepath.Join(linkedMarker, ownerMarker)); err != nil {
		t.Logf("marker symlink not checked: %v", err)
		wr(t, filepath.Join(linkedMarker, ownerMarker), "someone else's marker\n")
	}
	// A plain file with our prefix.
	wr(t, filepath.Join(parent, tempPrefix+"file"), state+"\n")

	removed, warns := sweepTemp(parent, state)
	if removed != 1 || len(warns) != 0 {
		t.Fatalf("removed=%d warns=%v", removed, warns)
	}
	if exists(mine) {
		t.Error("our leftover must be removed")
	}
	for _, p := range []string{otherState, noMarker, foreignName, linkEntry, linkedMarker, filepath.Join(parent, tempPrefix+"file"),
		filepath.Join(root, "SENTINEL"), filepath.Join(root, "skills", "SENTINEL2"), filepath.Join(victim, "SENTINEL3"), filepath.Join(victim, ownerMarker)} {
		if !exists(p) {
			t.Errorf("%s must survive the sweep", p)
		}
	}
}

func TestSweepSkipsDirectoriesOwnedByAnotherUser(t *testing.T) {
	parent, state := t.TempDir(), t.TempDir()
	d := leftover(t, parent, state, t.TempDir())
	old := ownedByCurrentUser
	ownedByCurrentUser = func(string, os.FileInfo) bool { return false }
	t.Cleanup(func() { ownedByCurrentUser = old })
	if removed, _ := sweepTemp(parent, state); removed != 0 || !exists(d) {
		t.Errorf("removed=%d exists=%v", removed, exists(d))
	}
}

func TestSweepKeepsRecentDryRunLeftoversButRemovesOldOnes(t *testing.T) {
	parent, state := t.TempDir(), t.TempDir()
	root := t.TempDir()
	recent := leftover(t, parent, state, root)
	wr(t, filepath.Join(recent, ownerMarker), state+"\n"+dryRunTag+"\n")
	old := leftover(t, parent, state, root)
	wr(t, filepath.Join(old, ownerMarker), state+"\n"+dryRunTag+"\n")
	past := time.Now().Add(-2 * dryRunGrace)
	if err := os.Chtimes(filepath.Join(old, ownerMarker), past, past); err != nil {
		t.Fatal(err)
	}
	removed, _ := sweepTemp(parent, state)
	if removed != 1 || !exists(recent) || exists(old) {
		t.Errorf("removed=%d recent=%v old=%v", removed, exists(recent), exists(old))
	}
}

func TestSweepReportsWhatItCannotRemove(t *testing.T) {
	parent, state := t.TempDir(), t.TempDir()
	d := leftover(t, parent, state, t.TempDir())
	withRemove(t, removeRetries, func(string) error { return errors.New("busy") })
	removed, warns := sweepTemp(parent, state)
	if removed != 0 || len(warns) != 1 || !strings.Contains(warns[0], d) || !strings.Contains(warns[0], "busy") {
		t.Errorf("removed=%d warns=%v", removed, warns)
	}
}

func TestSweepOfMissingParentIsQuiet(t *testing.T) {
	if r, w := sweepTemp(filepath.Join(t.TempDir(), "nope"), "/s"); r != 0 || len(w) != 0 {
		t.Errorf("%d %v", r, w)
	}
}

// A killed run leaves its temporary HOME behind; the next locked sync removes
// it, reports it, and never touches the linked profile root.
func TestSyncSweepsLeftoversOfAKilledRun(t *testing.T) {
	x := newT(t)
	left := leftover(t, x.tmp, x.state, x.workRoot)
	wr(t, x.workRoot+"/SENTINEL", "keep\n")
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	if exists(left) {
		t.Error("leftover not swept")
	}
	if !exists(x.workRoot + "/SENTINEL") {
		t.Error("the sweep followed the link into the profile root")
	}
	if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "1 leftover temporary HOME") {
		t.Errorf("notes=%v", rep.Notes)
	}
}

func TestDryRunDoesNotSweep(t *testing.T) {
	x := newT(t)
	left := leftover(t, x.tmp, x.state, x.workRoot)
	rep, err := x.sync(SyncOptions{DryRun: true, Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	if !exists(left) || len(rep.Notes) != 0 {
		t.Errorf("dry-run holds no lock and must not sweep: exists=%v notes=%v", exists(left), rep.Notes)
	}
}

func TestExtraProfileMarksItsTempHomeWithTheStateDirAndCleansUp(t *testing.T) {
	x := newT(t)
	x.set("FAKE_RECORD", x.record)
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	if r := x.result(rep, "work"); r.Status == StatusFailed {
		t.Fatal(r.Err)
	}
	if left, _ := filepath.Glob(x.tmp + "/" + tempPrefix + "*"); len(left) != 0 {
		t.Errorf("temporary HOME left behind: %v", left)
	}
}

func TestTempHomeRemovalFailureIsReportedAsWarning(t *testing.T) {
	x := newT(t)
	real := rmTree
	// No retries: the fake deletes and still fails, so a second attempt would
	// find nothing left and succeed.
	withRemove(t, nil, func(p string) error { _ = real(p); return errors.New("device busy") })
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	r := x.result(rep, "work")
	if r.Status == StatusFailed {
		t.Fatalf("a cleanup failure is a warning, not a failure: %v", r.Err)
	}
	if !strings.Contains(joined(r), "warning: could not remove the temporary HOME") || !strings.Contains(joined(r), "device busy") {
		t.Errorf("no warning:\n%s", joined(r))
	}
}

// A removal that fails half way must leave the owner marker, so the next
// locked sync still claims the directory. A plain RemoveAll can delete the
// marker first and then fail on a busy child (observed on Windows), which left
// a copy of agent state that no sweep would ever claim.
func TestAPartialRemovalKeepsTheMarkerSoALaterSweepFinishesTheJob(t *testing.T) {
	parent, state := t.TempDir(), filepath.Join(t.TempDir(), "state")
	root := filepath.Join(t.TempDir(), "profile-root")
	wr(t, filepath.Join(root, "SENTINEL"), "keep\n")
	d := leftover(t, parent, state, root)
	marker, secret := filepath.Join(d, ownerMarker), filepath.Join(d, "home", ".claude.json")

	// "home" is busy; removing the whole directory at once deletes the marker
	// before it fails, as RemoveAll may.
	real := rmTree
	withRemove(t, nil, func(p string) error {
		if p == d {
			_ = os.Remove(marker)
			return errors.New("busy")
		}
		if filepath.Base(p) == "home" {
			_ = os.Remove(secret) // a busy file, the rest of the entry is deleted
			return errors.New("busy")
		}
		return real(p)
	})
	if removed, warns := sweepTemp(parent, state); removed != 0 || len(warns) != 1 {
		t.Fatalf("the failure is reported: removed=%d warns=%v", removed, warns)
	}
	if !exists(marker) {
		t.Fatal("the marker must survive a partial removal: it is what lets a later sweep claim the directory")
	}
	if exists(secret) {
		t.Error("files are removed first, so a partial failure leaves the state copy deleted")
	}
	if !exists(filepath.Join(root, "SENTINEL")) {
		t.Error("a link was followed")
	}

	withRemove(t, nil, real) // the holder is gone
	if removed, warns := sweepTemp(parent, state); removed != 1 || len(warns) != 0 || exists(d) {
		t.Errorf("the next sweep must remove it: removed=%d warns=%v exists=%v", removed, warns, exists(d))
	}
	if !exists(filepath.Join(root, "SENTINEL")) {
		t.Error("a link was followed")
	}
}

// A kill after the directory was created and before the marker was written
// leaves an empty directory with nothing in it to protect: the marker is
// written before anything else is put there. No sweep claims it, by design (an
// unmarked directory is not ours to delete).
func TestNothingIsWrittenIntoATempHomeBeforeItsMarker(t *testing.T) {
	x := newT(t)
	var seen []string
	real := writeOwnerMarkerFn
	writeOwnerMarkerFn = func(work, state string, dry bool) error {
		ents, _ := os.ReadDir(work)
		for _, e := range ents {
			seen = append(seen, e.Name())
		}
		return real(work, state, dry)
	}
	t.Cleanup(func() { writeOwnerMarkerFn = real })
	if _, err := x.sync(SyncOptions{Profiles: []string{"work"}}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 0 {
		t.Errorf("the directory held %v before its marker existed", seen)
	}
}
