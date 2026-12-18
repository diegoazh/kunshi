package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

// spellingPair is two names that a case-insensitive or normalising file system
// may take for one. Whether this one does is asked of the file system, never
// assumed.
type spellingPair struct{ name, allowed, variant string }

var spellingPairs = []spellingPair{
	{"same name in another case", "skills", "SKILLS"},
	{"Kelvin sign for k", "skills", "sKills"},
	{"long s for s", "skills", "ſkills"},
	{"NFD for NFC", "réglas", "réglas"},
	{"full case folding (sharp s)", "straße", "strasse"},
}

// sameName reports whether the file system treats the two names as one entry.
func sameName(t *testing.T, a, b string) bool {
	t.Helper()
	d := t.TempDir()
	must(t, os.Mkdir(filepath.Join(d, a), 0o755))
	sa, err := os.Lstat(filepath.Join(d, a))
	must(t, err)
	sb, err := os.Lstat(filepath.Join(d, b))
	return err == nil && os.SameFile(sa, sb)
}

// A link entry at another spelling of a name that an allowed path lies below is
// the same entry for the file system, so it must be refused like the link at the
// spelling of the allowed path: the first restore must not create it and the
// second must not write through it.
func TestRestoreRefusesALinkAtANameTheFileSystemTakesForAnAllowedParent(t *testing.T) {
	for _, sp := range spellingPairs {
		for _, disk := range []string{"missing", "empty directory", "dangling link"} {
			t.Run(sp.name+"/"+disk, func(t *testing.T) {
				if !sameName(t, sp.allowed, sp.variant) {
					t.Skipf("this file system does not take %q and %q for one name", sp.allowed, sp.variant)
				}
				g := newGuardFixture(t)
				parent := filepath.Join(g.root, sp.allowed)
				variant := filepath.Join(g.root, sp.variant)
				target := filepath.Join(parent, "x", "t.md")
				to := g.outside
				switch disk {
				case "empty directory":
					must(t, os.Mkdir(parent, 0o755))
				case "dangling link":
					if _, err := os.Lstat(filepath.Join(filepath.Dir(g.root), "later")); err == nil {
						t.Fatal("later exists")
					}
					testutil.NeedSymlinks(t)
					must(t, os.Symlink(filepath.Join(filepath.Dir(g.root), "later"), parent))
				}
				m1 := g.put(t, "20261216T000000Z", []Entry{lnk(variant, to)}, nil)
				m2 := g.put(t, "20261216T000001Z", []Entry{fileEntryAt(target)}, nil)
				allowed := []string{g.root, target}
				before := tree(t, g.outside)
				for _, id := range []string{m1.ID, m1.ID, m2.ID, m2.ID} {
					_, _ = restoreIn(g.state, "p", id, allowed, true)
					sameTree(t, "the outside directory", before, tree(t, g.outside))
				}
				if disk != "dangling link" {
					if fi, err := os.Lstat(parent); err == nil && fi.Mode()&os.ModeSymlink != 0 {
						t.Error("the link was created")
					}
				}
				if disk == "dangling link" {
					if got, _ := os.Readlink(parent); got != filepath.Join(filepath.Dir(g.root), "later") {
						t.Errorf("the user's link was retargeted to %q", got)
					}
				}
			})
		}
	}
}

// The report of a link refused under another spelling says what to do, like
// any other refused link.
func TestARefusedLinkAtAnotherSpellingIsReported(t *testing.T) {
	sp := spellingPairs[1]
	if !sameName(t, sp.allowed, sp.variant) {
		t.Skip("this file system does not take the two names for one")
	}
	g := newGuardFixture(t)
	variant := filepath.Join(g.root, sp.variant)
	target := filepath.Join(g.root, sp.allowed, "x", "t.md")
	m := g.put(t, "20261216T000000Z", []Entry{lnk(variant, g.outside)}, nil)
	_, err := restoreIn(g.state, "p", m.ID, []string{g.root, target}, true)
	var inc *IncompleteError
	if !errors.As(err, &inc) || !strings.Contains(err.Error(), "by hand") {
		t.Fatalf("err=%v", err)
	}
}

// What is below a refused link is not pruned, whatever the spelling of the link
// entry: the directory on disk is the one the link would have replaced.
func TestPruneLeavesWhatIsBelowARefusedLinkAloneUnderAnotherSpelling(t *testing.T) {
	for _, sp := range spellingPairs {
		t.Run(sp.name, func(t *testing.T) {
			if !sameName(t, sp.allowed, sp.variant) {
				t.Skipf("this file system does not take %q and %q for one name", sp.allowed, sp.variant)
			}
			g := newGuardFixture(t)
			parent := filepath.Join(g.root, sp.allowed)
			target := filepath.Join(parent, "x", "t.md")
			must(t, os.MkdirAll(filepath.Join(parent, "x"), 0o755))
			writeFile(t, filepath.Join(parent, "x", "stale.txt"), "stale", 0o644)
			writeFile(t, filepath.Join(g.root, "new.txt"), "new", 0o644)
			m := g.put(t, "20261216T000000Z", []Entry{lnk(filepath.Join(g.root, sp.variant), g.outside), fileEntryAt(target)}, []string{g.root})
			if _, err := restoreIn(g.state, "p", m.ID, []string{g.root, target}, true); err == nil {
				t.Fatal("want an incomplete restore")
			}
			if read(t, filepath.Join(parent, "x", "stale.txt")) != "stale" {
				t.Error("something below the refused link was pruned")
			}
			if _, err := os.Stat(filepath.Join(g.root, "new.txt")); err == nil {
				t.Error("the new file next to it is pruned as usual")
			}
		})
	}
}

// A chain of links longer than reach follows is still caught: the allowed
// paths, resolved again right after the link is created, no longer lie inside
// the roots, and the link is taken away again (only the link).
func TestALinkThatMovesAnAllowedPathOutOfTheRootsIsTakenAwayAgain(t *testing.T) {
	testutil.NeedSymlinks(t)
	for _, c := range []struct {
		removable bool
		to        func(g guardFixture) string
	}{
		{true, func(g guardFixture) string { return g.outside }},
		{false, func(g guardFixture) string { return g.outside }},
		{true, func(g guardFixture) string { return filepath.Join(g.outside, "victim.txt") }}, // a file: the allowed path cannot be resolved at all
	} {
		removable := c.removable
		t.Run(fmt.Sprintf("removable=%v", removable), func(t *testing.T) { chainCase(t, c.to, removable) })
	}
}

func chainCase(t *testing.T, to func(g guardFixture) string, removable bool) {
	{
		g := newGuardFixture(t)
		const hops = 45
		// z exists as a directory while the chain is built, so that on Windows
		// (where a symlink's kind is fixed when it is created) every hop is a
		// directory link; it is removed again before the restore.
		must(t, os.Mkdir(filepath.Join(g.root, "z"), 0o755))
		name := func(i int) string { return filepath.Join(g.root, fmt.Sprintf("l%02d", i)) }
		for i := 1; i <= hops; i++ {
			next := filepath.Join(g.root, "z")
			if i < hops {
				next = name(i + 1)
			}
			must(t, os.Symlink(next, name(i)))
		}
		must(t, os.Remove(filepath.Join(g.root, "z")))
		first := name(1)
		target := filepath.Join(first, "x", "t.md")
		if !removable {
			old := removeCreatedLink
			removeCreatedLink = func(string) error { return os.ErrPermission }
			t.Cleanup(func() { removeCreatedLink = old })
		}
		z := filepath.Join(g.root, "z")
		m := g.put(t, "20261216T000000Z", []Entry{lnk(z, to(g)), fileEntryAt(target)}, nil)
		before := tree(t, g.outside)
		_, err := restoreIn(g.state, "p", m.ID, []string{g.root, target}, true)
		// The invariant is the same everywhere: the restore says it is incomplete,
		// the allowed path is not restored, and nothing is written outside. How
		// many entries are reported differs: Windows records z as a junction and
		// declines to create it at all ("that directory no longer exists", a
		// note), so only the allowed path is counted; Unix refuses both.
		var inc *IncompleteError
		if !errors.As(err, &inc) || len(inc.NotRestored) == 0 || !strings.Contains(strings.Join(inc.NotRestored, "\n"), "t.md") {
			t.Fatalf("removable=%v err=%v", removable, err)
		}
		if runtime.GOOS != "windows" && len(inc.NotRestored) != 2 {
			t.Fatalf("removable=%v: both entries are refused, got %q", removable, inc.NotRestored)
		}
		if _, serr := os.Stat(filepath.Join(g.outside, "victim.txt")); serr != nil {
			t.Errorf("the file the link led to is gone: %v", serr)
		}
		sameTree(t, "the outside directory", before, tree(t, g.outside))
		_, lerr := os.Lstat(z)
		if removable && lerr == nil {
			t.Errorf("the link must be taken away again: %v", err)
		}
		if !removable && (lerr != nil || !strings.Contains(err.Error(), "remove the link by hand")) {
			t.Errorf("the link stays and the report says so: %v %v", lerr, err)
		}
	}
}

// Where nothing exists to ask the file system about, the spelling decides, and
// it ignores case on every system.
func TestSameOrBelowJudgesBySpellingWhereNothingExists(t *testing.T) {
	d := filepath.Join(t.TempDir(), "gone")
	for p, want := range map[string]bool{
		filepath.Join(d, "a", "B"): true,
		filepath.Join(d):           true,
		filepath.Join(d, "a"):      true,
		filepath.Join(d + "x"):     false,
		filepath.Join(d, ".."):     false,
	} {
		if got := sameOrBelow(p, filepath.Join(filepath.Dir(d), "GONE")); got != want {
			t.Errorf("sameOrBelow(%q) = %v", p, got)
		}
	}
	if strictlyBelow(d, filepath.Join(filepath.Dir(d), "GONE")) || !strictlyBelow(filepath.Join(d, "a"), filepath.Join(filepath.Dir(d), "GONE")) {
		t.Error("strictlyBelow must exclude the path itself")
	}
}

// Entries below a refused link are not written under another spelling of the
// directory either: the directory on disk is the one the link would replace.
func TestEntriesBelowARefusedLinkAreNotWrittenUnderAnotherSpelling(t *testing.T) {
	for _, sp := range spellingPairs {
		t.Run(sp.name, func(t *testing.T) {
			if !sameName(t, sp.allowed, sp.variant) {
				t.Skipf("this file system does not take %q and %q for one name", sp.allowed, sp.variant)
			}
			g := newGuardFixture(t)
			parent := filepath.Join(g.root, sp.allowed)
			target := filepath.Join(parent, "x", "t.md")
			must(t, os.Mkdir(parent, 0o755))
			m := g.put(t, "20261216T000000Z", []Entry{lnk(filepath.Join(g.root, sp.variant), g.outside), fileEntryAt(target)}, nil)
			_, err := restoreIn(g.state, "p", m.ID, []string{g.root, target}, true)
			var inc *IncompleteError
			if !errors.As(err, &inc) || len(inc.NotRestored) != 2 {
				t.Fatalf("err=%v", err)
			}
			if _, err := os.Lstat(target); err == nil {
				t.Error("something below the refused link was written")
			}
		})
	}
}
