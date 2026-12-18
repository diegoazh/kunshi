package backup

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// restoreIn is Restore with the allowed paths as one list whose first element
// is the profile root, the way the tests below spell a scene.
func restoreIn(state, profile, id string, allowed []string, prune bool) (RestoreResult, error) {
	return Restore(state, profile, id, allowed[0], allowed[1:], prune)
}

// put writes a manifest of the given entries and dirs, and the one blob every
// file entry of fileEntryAt names.
func (g guardFixture) put(t *testing.T, id string, entries []Entry, dirs []string) Manifest {
	t.Helper()
	m := Manifest{Version: 1, ID: id, Profile: "p", Dirs: dirs, Entries: entries}
	writeManifest(t, g.state, m)
	must(t, os.WriteFile(filepath.Join(g.state, "backups", "p", m.ID, "files", "0000"), []byte("planted"), 0o600))
	return m
}

func lnk(p, target string) Entry { return Entry{Path: p, Kind: linkEntryKind(), Link: target} }

func sameTree(t *testing.T, what string, before, after []string) {
	t.Helper()
	if strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Errorf("%s changed:\nbefore %q\nafter  %q", what, before, after)
	}
}

// Only the profile root is followed when it is a link. Any other top allowed
// path that is a link leads nowhere: what lies below it is outside the allowed
// area.
func TestRestoreFollowsOnlyTheProfileRootAsALink(t *testing.T) {
	t.Run("root the user turned into a link", func(t *testing.T) {
		g := newGuardFixture(t)
		must(t, os.RemoveAll(g.root))
		testutil.DirLink(t, g.outside, g.root)
		m := g.put(t, "20261216T000000Z", []Entry{fileEntryAt(filepath.Join(g.root, "CLAUDE.md"))}, nil)
		if _, err := restoreIn(g.state, "p", m.ID, []string{g.root}, true); err != nil {
			t.Fatal(err)
		}
		if read(t, filepath.Join(g.outside, "CLAUDE.md")) != "planted" {
			t.Error("not restored through the user's own link")
		}
	})
	t.Run("another top allowed path that is a link", func(t *testing.T) {
		g := newGuardFixture(t)
		rules := filepath.Join(filepath.Dir(g.root), "rules")
		testutil.DirLink(t, g.outside, rules)
		m := g.put(t, "20261216T000000Z", []Entry{
			fileEntryAt(filepath.Join(rules, "pwned.txt")),
			{Path: filepath.Join(rules, "victim.txt"), Kind: kindAbsent},
		}, []string{filepath.Join(rules, "sub")})
		before := tree(t, g.outside)
		if _, err := restoreIn(g.state, "p", m.ID, []string{g.root, rules}, true); err == nil || !strings.Contains(err.Error(), "outside the configured profile paths") {
			t.Fatalf("the paths below the link are outside the allowed area: %v", err)
		}
		sameTree(t, "the directory the link leads to", before, tree(t, g.outside))
	})
}

// A link entry at the profile root is refused whole, before anything is
// written, whatever lies below it and however its path is spelled.
func TestRestoreRefusesALinkEntryAtTheProfileRoot(t *testing.T) {
	spell := map[string]func(root string) string{
		"as configured": func(root string) string { return root },
		"in other case": func(root string) string {
			return filepath.Join(filepath.Dir(root), strings.ToUpper(filepath.Base(root)))
		},
	}
	disk := map[string]func(t *testing.T, g guardFixture){
		"missing root":    func(t *testing.T, g guardFixture) { must(t, os.RemoveAll(g.root)) },
		"empty directory": func(t *testing.T, g guardFixture) {},
		"root with files": func(t *testing.T, g guardFixture) { writeFile(t, filepath.Join(g.root, "keep.txt"), "keep", 0o644) },
	}
	for sname, spelled := range spell {
		for dname, prepare := range disk {
			for _, below := range []bool{false, true} {
				name := sname + "/" + dname + "/nothing below"
				if below {
					name = sname + "/" + dname + "/entries below"
				}
				t.Run(name, func(t *testing.T) {
					g := newGuardFixture(t)
					prepare(t, g)
					at := spelled(g.root)
					entries := []Entry{lnk(at, g.outside), fileEntryAt(filepath.Join(g.root, "CLAUDE.md"))}
					if below {
						entries = append(entries, fileEntryAt(filepath.Join(at, "pwned.txt")))
					}
					m := g.put(t, "20261216T000000Z", entries, nil)
					before := tree(t, g.outside)
					for run := 1; run <= 2; run++ {
						_, err := restoreIn(g.state, "p", m.ID, []string{g.root}, true)
						var inc *IncompleteError
						if err == nil || errors.As(err, &inc) || !strings.Contains(err.Error(), "profile root") {
							t.Fatalf("run %d: the whole restore must be refused up front: %v", run, err)
						}
						if _, err := os.Stat(filepath.Join(g.root, "CLAUDE.md")); err == nil {
							t.Fatalf("run %d: something was written", run)
						}
						if fi, err := os.Lstat(g.root); err == nil && fi.Mode()&os.ModeSymlink != 0 {
							t.Fatalf("run %d: the link was created", run)
						}
						sameTree(t, "the outside directory", before, tree(t, g.outside))
					}
				})
			}
		}
	}
}

type linkScene struct {
	name    string
	allowed func(g guardFixture) []string
	at      func(g guardFixture) string // where the link entry is
	disk    func(t *testing.T, g guardFixture)
}

// A link entry with an allowed path below it is not created, replaced or
// retargeted: a restore that did would, from then on, resolve that allowed
// path through the link and admit the directory it leads to.
func TestRestoreDoesNotCreateALinkThatHasAnAllowedPathBelowIt(t *testing.T) {
	nested := func(g guardFixture) []string { return []string{g.root, filepath.Join(g.root, "a", "b", "t.md")} }
	atA := func(g guardFixture) string { return filepath.Join(g.root, "a") }
	scenes := []linkScene{
		{"nothing on disk", nested, atA, func(t *testing.T, g guardFixture) {}},
		{"a file on disk", nested, atA, func(t *testing.T, g guardFixture) { writeFile(t, atA(g), "mine", 0o644) }},
		{"an empty directory on disk", nested, atA, func(t *testing.T, g guardFixture) { must(t, os.Mkdir(atA(g), 0o755)) }},
		{"a directory with files on disk", nested, atA, func(t *testing.T, g guardFixture) {
			must(t, os.MkdirAll(filepath.Join(atA(g), "b"), 0o755))
			writeFile(t, filepath.Join(atA(g), "b", "stale.txt"), "stale", 0o644)
			writeFile(t, filepath.Join(atA(g), "b", "t.md"), "mine", 0o644)
		}},
		{"another link on disk", nested, atA, func(t *testing.T, g guardFixture) {
			elsewhere := filepath.Join(g.root, "elsewhere")
			must(t, os.Mkdir(elsewhere, 0o755))
			testutil.DirLink(t, elsewhere, atA(g))
		}},
		{"in another case", nested, func(g guardFixture) string { return filepath.Join(g.root, "A") }, func(t *testing.T, g guardFixture) {}},
		{"a top allowed path with another allowed path below it", func(g guardFixture) []string {
			rules := filepath.Join(filepath.Dir(g.root), "rules")
			return []string{g.root, rules, filepath.Join(rules, "x", "t.md")}
		}, func(g guardFixture) string { return filepath.Join(filepath.Dir(g.root), "rules") }, func(t *testing.T, g guardFixture) {}},
		{"the target of a user link leads to it", func(g guardFixture) []string {
			return []string{g.root, filepath.Join(g.root, "u", "t.md")}
		}, func(g guardFixture) string { return filepath.Join(g.root, "b") }, func(t *testing.T, g guardFixture) {
			must(t, os.Mkdir(filepath.Join(g.root, "b"), 0o755)) // so the user link leads somewhere that exists
			testutil.DirLink(t, filepath.Join(g.root, "b"), filepath.Join(g.root, "u"))
		}},
		{"the target of a user link that leads nowhere yet", func(g guardFixture) []string {
			return []string{g.root, filepath.Join(g.root, "u", "t.md")}
		}, func(g guardFixture) string { return filepath.Join(g.root, "b") }, func(t *testing.T, g guardFixture) {
			if runtime.GOOS == "windows" {
				t.Skip("a junction cannot lead nowhere")
			}
			must(t, os.Symlink(filepath.Join(g.root, "b"), filepath.Join(g.root, "u")))
		}},
		{"a path that goes through a user link", func(g guardFixture) []string {
			return []string{g.root, filepath.Join(g.root, "real", "b", "t.md")}
		}, func(g guardFixture) string { return filepath.Join(g.root, "via", "b") }, func(t *testing.T, g guardFixture) {
			must(t, os.Mkdir(filepath.Join(g.root, "real"), 0o755))
			testutil.DirLink(t, filepath.Join(g.root, "real"), filepath.Join(g.root, "via"))
		}},
		{"a user link with a relative target", func(g guardFixture) []string {
			return []string{g.root, filepath.Join(g.root, "u", "t.md")}
		}, func(g guardFixture) string { return filepath.Join(g.root, "b") }, func(t *testing.T, g guardFixture) {
			testutil.NeedSymlinks(t)
			must(t, os.Symlink("b", filepath.Join(g.root, "u")))
		}},
		{"a chain of two user links", func(g guardFixture) []string {
			return []string{g.root, filepath.Join(g.root, "u", "t.md")}
		}, func(g guardFixture) string { return filepath.Join(g.root, "c") }, func(t *testing.T, g guardFixture) {
			if runtime.GOOS == "windows" {
				t.Skip("a junction cannot lead nowhere")
			}
			must(t, os.Symlink(filepath.Join(g.root, "b"), filepath.Join(g.root, "u")))
			must(t, os.Symlink(filepath.Join(g.root, "c"), filepath.Join(g.root, "b")))
		}},
	}
	for _, sc := range scenes {
		for _, target := range []string{"existing", "missing now"} {
			t.Run(sc.name+"/"+target, func(t *testing.T) {
				g := newGuardFixture(t)
				sc.disk(t, g)
				allowed, at := sc.allowed(g), sc.at(g)
				to := g.outside
				if target == "missing now" {
					to = filepath.Join(filepath.Dir(g.root), "later")
				}
				below := filepath.Join(at, "b", "t.md")
				if strings.Contains(sc.name, "user link") || strings.Contains(sc.name, "chain") {
					below = filepath.Join(at, "t.md")
				}
				m := g.put(t, "20261216T000000Z", []Entry{
					lnk(at, to),
					fileEntryAt(filepath.Join(g.root, "CLAUDE.md")),
					fileEntryAt(below),
					fileEntryAt(filepath.Join(at, "b", "other.md")),
					{Path: filepath.Join(at, "b", "victim.txt"), Kind: kindAbsent},
				}, []string{filepath.Join(at, "b")})
				outBefore := tree(t, g.outside)
				for run := 1; run <= 2; run++ {
					atBefore, rootBefore := snap(t, at), tree(t, g.root)
					want := expectedOutcome(sc.name, target, run)
					res, err := restoreIn(g.state, "p", m.ID, allowed, true)
					var inc *IncompleteError
					switch want {
					case refusedWhole:
						if err == nil || errors.As(err, &inc) {
							t.Fatalf("run %d: want the whole restore refused, got %v", run, err)
						}
						sameTree(t, "the profile root (nothing may be written)", rootBefore, tree(t, g.root))
					case incompleteRestore:
						if !errors.As(err, &inc) {
							t.Fatalf("run %d: want an incomplete restore, got %v", run, err)
						}
						for _, w := range []string{at, to, "by hand", "restore again"} {
							if !strings.Contains(err.Error(), w) {
								t.Errorf("run %d: the report lacks %q:\n%v", run, w, err)
							}
						}
						if len(inc.NotRestored) < 3 || len(inc.NotRemoved) != 1 {
							t.Errorf("run %d: the link and what lies below it must be listed: %+v", run, inc)
						}
						if res.Restored != 1 {
							t.Errorf("run %d: the other files are still restored: %+v", run, res)
						}
					case noteInsteadOfLink:
						// A junction to a directory that does not exist is never created
						// (restoreLink), so nothing is on the way yet and what lies below
						// the entry is restored, through the user's link, to the allowed path.
						if err != nil || res.Restored != 3 || res.Removed != 1 {
							t.Errorf("run %d: want a complete restore of 3 files and 1 removal, got %+v, %v", run, res, err)
						}
						if !strings.Contains(strings.Join(res.Notes, "\n"), at+" was a junction (-> "+to+") and is not put back") {
							t.Errorf("run %d: the note about the junction is missing: %q", run, res.Notes)
						}
						for _, f := range []string{filepath.Join(g.root, "real", "b", "t.md"), filepath.Join(g.root, "real", "b", "b", "other.md")} {
							if read(t, f) != "planted" {
								t.Errorf("run %d: %s was not restored", run, f)
							}
						}
						if fi, err := os.Lstat(at); err != nil || !fi.IsDir() {
							t.Errorf("run %d: %s must be the plain directory its files were restored into: %v", run, at, err)
						}
					}
					// Whatever the system does, these hold on every run.
					if want != refusedWhole && read(t, filepath.Join(g.root, "CLAUDE.md")) != "planted" {
						t.Errorf("run %d: CLAUDE.md is restored whenever the restore ran", run)
					}
					sameTree(t, "the outside directory", outBefore, tree(t, g.outside))
					if _, err := os.Lstat(to); errors.Is(err, os.ErrNotExist) != (target == "missing now") {
						t.Errorf("run %d: the target of the link was created or removed", run)
					}
					now := snap(t, at)
					if want != noteInsteadOfLink && now != atBefore {
						t.Errorf("run %d: what is at the link's path changed:\nbefore %s\nafter  %s", run, atBefore, now)
					}
					if strings.HasPrefix(now, "link") && !strings.HasPrefix(atBefore, "link") {
						t.Errorf("run %d: a link was left at %s", run, at)
					}
				}
			})
		}
	}
}

type outcome int

const (
	incompleteRestore outcome = iota // the usual: the link and what lies below it listed, the rest restored
	refusedWhole                     // refused before anything is written
	noteInsteadOfLink                // restored in full, and a note says the junction was not put back
)

// expectedOutcome is what a restore does in a scene. Two scenes differ between
// systems because the file system answers differently, never because the
// program is looser:
//   - "a file on disk": the allowed path lies below a regular file. Unix says
//     ENOTDIR when it resolves that path, so allowedRoots fails and the restore
//     is refused whole; Windows says "not exist", so it resolves, and the
//     restore runs like any other here.
//   - "a path that goes through a user link", target missing: Unix creates the
//     symlink, finds it on the way right after and removes it again. Windows
//     never creates a junction to a directory that is not there: restoreLink
//     returns a note. The files below land in the user's own directory, so
//     from the second run on that directory is the entry's path, which now
//     holds the allowed path, and the entry is refused like any other.
func expectedOutcome(scene, target string, run int) outcome {
	windows := runtime.GOOS == "windows"
	switch {
	case scene == "a file on disk" && !windows:
		return refusedWhole
	case scene == "a path that goes through a user link" && target == "missing now" && windows && run == 1:
		return noteInsteadOfLink
	}
	return incompleteRestore
}

// snap says what is at p without following it: absent, a link and where it
// leads, a file and its content, or a directory and everything in it.
func snap(t *testing.T, p string) string {
	t.Helper()
	st, err := os.Lstat(p)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "absent"
	case err != nil:
		t.Fatal(err)
	case fsutil.LinkKind(p) != "":
		to, _ := os.Readlink(p)
		return "link -> " + to
	case st.IsDir():
		return "dir\n" + strings.Join(tree(t, p), "\n")
	}
	return "file " + read(t, p)
}

// What was on disk at the refused link is exactly as it was.
func TestRestoreLeavesWhatIsAtARefusedLinkUntouched(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, at string, g guardFixture){
		"file": func(t *testing.T, at string, g guardFixture) { writeFile(t, at, "mine", 0o600) },
		"directory with files": func(t *testing.T, at string, g guardFixture) {
			must(t, os.MkdirAll(filepath.Join(at, "b"), 0o755))
			writeFile(t, filepath.Join(at, "b", "stale.txt"), "stale", 0o644)
			writeFile(t, filepath.Join(at, "b", "t.md"), "mine", 0o644)
		},
		"link": func(t *testing.T, at string, g guardFixture) {
			must(t, os.Mkdir(filepath.Join(g.root, "elsewhere"), 0o755))
			testutil.DirLink(t, filepath.Join(g.root, "elsewhere"), at)
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGuardFixture(t)
			at := filepath.Join(g.root, "a")
			prepare(t, at, g)
			m := g.put(t, "20261216T000000Z", []Entry{lnk(at, g.outside), fileEntryAt(filepath.Join(at, "b", "t.md"))}, []string{filepath.Join(at, "b")})
			before := tree(t, g.root)
			targetBefore, _ := os.Readlink(at)
			_, err := restoreIn(g.state, "p", m.ID, []string{g.root, filepath.Join(at, "b", "t.md")}, true)
			if err == nil {
				t.Fatal("want an incomplete restore")
			}
			sameTree(t, "the profile root", before, tree(t, g.root))
			if now, _ := os.Readlink(at); now != targetBefore {
				t.Errorf("the link was retargeted: %q -> %q", targetBefore, now)
			}
		})
	}
}

// A link that is already on disk with the recorded target stays, and what lies
// below it is restored as before.
func TestRestoreKeepsALinkThatIsAlreadyThereWithAnAllowedPathBelowIt(t *testing.T) {
	g := newGuardFixture(t)
	at := filepath.Join(g.root, "a")
	store := filepath.Join(filepath.Dir(g.root), "store")
	must(t, os.MkdirAll(store, 0o755))
	testutil.DirLink(t, store, at)
	target, err := os.Readlink(at)
	must(t, err)
	m := g.put(t, "20261216T000000Z", []Entry{lnk(at, target), fileEntryAt(filepath.Join(at, "b", "t.md"))}, nil)
	res, err := restoreIn(g.state, "p", m.ID, []string{g.root, filepath.Join(at, "b", "t.md")}, false)
	if err != nil || res.LinksKept != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if read(t, filepath.Join(store, "b", "t.md")) != "planted" {
		t.Error("not restored below the kept link")
	}
}

// Every other link entry is created as before.
func TestRestoreCreatesLinksThatHaveNoAllowedPathBelowThem(t *testing.T) {
	for name, sc := range map[string]struct {
		allowed func(g guardFixture) []string
		at      func(g guardFixture) string
	}{
		"a linked file target outside the root": {func(g guardFixture) []string {
			return []string{g.root, filepath.Join(filepath.Dir(g.root), ".claude.json")}
		}, func(g guardFixture) string { return filepath.Join(filepath.Dir(g.root), ".claude.json") }},
		"a top directory target outside the root": {func(g guardFixture) []string {
			return []string{g.root, filepath.Join(filepath.Dir(g.root), "rules")}
		}, func(g guardFixture) string { return filepath.Join(filepath.Dir(g.root), "rules") }},
		"a nested directory target": {func(g guardFixture) []string {
			return []string{g.root, filepath.Join(g.root, "skills")}
		}, func(g guardFixture) string { return filepath.Join(g.root, "skills") }},
		"a name that only starts like an allowed path": {func(g guardFixture) []string {
			return []string{g.root, filepath.Join(g.root, "ab", "t.md")}
		}, func(g guardFixture) string { return filepath.Join(g.root, "a") }},
		"a nested path of no allowed path": {func(g guardFixture) []string { return []string{g.root} },
			func(g guardFixture) string { return filepath.Join(g.root, "any", "where") }},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGuardFixture(t)
			at := sc.at(g)
			m := g.put(t, "20261216T000000Z", []Entry{lnk(at, g.outside), fileEntryAt(filepath.Join(g.root, "CLAUDE.md"))}, nil)
			res, err := restoreIn(g.state, "p", m.ID, sc.allowed(g), true)
			if err != nil || res.Restored != 2 {
				t.Fatalf("res=%+v err=%v", res, err)
			}
			if to, err := os.Readlink(at); err != nil || filepath.Clean(to) != g.outside {
				t.Errorf("the link was not created: %q %v", to, err)
			}
		})
	}
}

// A link created by one restore at a top allowed path with nothing below it is
// never followed by a later restore, which refuses what lies below it.
func TestALinkAtATopAllowedPathIsNeverFollowedByALaterRestore(t *testing.T) {
	g := newGuardFixture(t)
	rules := filepath.Join(filepath.Dir(g.root), "rules")
	allowed := []string{g.root, rules}
	m1 := g.put(t, "20261216T000000Z", []Entry{lnk(rules, g.outside)}, nil)
	if _, err := restoreIn(g.state, "p", m1.ID, allowed, true); err != nil {
		t.Fatal(err)
	}
	m2 := g.put(t, "20261216T000001Z", []Entry{
		fileEntryAt(filepath.Join(rules, "pwned.txt")),
		{Path: filepath.Join(rules, "victim.txt"), Kind: kindAbsent},
	}, []string{filepath.Join(rules, "sub")})
	before := tree(t, g.outside)
	for run := 1; run <= 2; run++ {
		if _, err := restoreIn(g.state, "p", m2.ID, allowed, true); err == nil || !strings.Contains(err.Error(), "outside the configured profile paths") {
			t.Fatalf("run %d: %v", run, err)
		}
		sameTree(t, "the outside directory", before, tree(t, g.outside))
	}
}

// The older form: a link at a parent of a nested allowed path, put back by one
// restore, must not make the next one resolve that allowed path through it.
func TestALinkAtAParentOfANestedAllowedPathIsNotCreated(t *testing.T) {
	g := newGuardFixture(t)
	target := filepath.Join(g.root, "a", "b", "t.md")
	allowed := []string{g.root, target}
	m1 := g.put(t, "20261216T000000Z", []Entry{lnk(filepath.Join(g.root, "a"), g.outside)}, nil)
	_, _ = restoreIn(g.state, "p", m1.ID, allowed, true)
	m2 := g.put(t, "20261216T000001Z", []Entry{fileEntryAt(target)}, nil)
	before := tree(t, g.outside)
	for run := 1; run <= 2; run++ {
		_, _ = restoreIn(g.state, "p", m2.ID, allowed, true)
		sameTree(t, "the outside directory", before, tree(t, g.outside))
	}
	if read(t, target) != "planted" {
		t.Error("the allowed path itself is restored inside the root")
	}
}

// checkPaths runs the checks Restore makes before its first write.
func (m *Manifest) checkPaths(allowed []string) error {
	roots, err := allowedRoots(allowed[0], allowed[1:])
	if err != nil {
		return err
	}
	if err := m.checkNoRootLink(roots[0]); err != nil {
		return err
	}
	return m.checkAgainst(roots)
}

// Resolving a path never loops: a loop of links ends the walk.
func TestReachEndsAtALoopOfLinks(t *testing.T) {
	testutil.NeedSymlinks(t)
	d, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Symlink(filepath.Join(d, "l2"), filepath.Join(d, "l1")))
	must(t, os.Symlink(filepath.Join(d, "l1"), filepath.Join(d, "l2")))
	if got := reach(filepath.Join(d, "l1", "t.md")); len(got) < 2 || len(got) > 50 {
		t.Errorf("the walk must stop: %d paths", len(got))
	}
}

// An entry that cannot be resolved is not the profile root: the paths check
// refuses it for its own reason.
func TestALinkEntryThatCannotBeResolvedIsRefusedByThePathsCheckNotAsTheRoot(t *testing.T) {
	g := newGuardFixture(t)
	writeFile(t, filepath.Join(g.root, "file"), "x", 0o644)
	m := g.put(t, "20261216T000000Z", []Entry{lnk(filepath.Join(g.root, "file", "x", "y"), g.outside)}, nil)
	_, err := restoreIn(g.state, "p", m.ID, []string{g.root}, true)
	if err == nil || strings.Contains(err.Error(), "profile root") {
		t.Fatalf("err=%v", err)
	}
}

// A file entry at the profile root is not a link at the profile root.
func TestAFileEntryAtTheProfileRootIsNotRefusedAsALink(t *testing.T) {
	g := newGuardFixture(t)
	m := g.put(t, "20261216T000000Z", []Entry{fileEntryAt(g.root)}, nil)
	_, err := restoreIn(g.state, "p", m.ID, []string{g.root}, true)
	if err == nil || strings.Contains(err.Error(), "profile root") {
		t.Fatalf("err=%v", err)
	}
}

// Pruning a directory above a refused link leaves what is below that link alone.
func TestPruneLeavesWhatIsBelowARefusedLinkAlone(t *testing.T) {
	g := newGuardFixture(t)
	at := filepath.Join(g.root, "a")
	must(t, os.MkdirAll(filepath.Join(at, "b"), 0o755))
	writeFile(t, filepath.Join(at, "b", "stale.txt"), "stale", 0o644)
	writeFile(t, filepath.Join(g.root, "new.txt"), "new", 0o644)
	m := g.put(t, "20261216T000000Z", []Entry{lnk(at, g.outside), fileEntryAt(filepath.Join(at, "b", "t.md"))}, []string{g.root})
	_, err := restoreIn(g.state, "p", m.ID, []string{g.root, filepath.Join(at, "b", "t.md")}, true)
	if err == nil {
		t.Fatal("want an incomplete restore")
	}
	if read(t, filepath.Join(at, "b", "stale.txt")) != "stale" {
		t.Error("something below the refused link was pruned")
	}
	if _, err := os.Stat(filepath.Join(g.root, "new.txt")); err == nil {
		t.Error("the new file next to it is pruned as usual")
	}
}

// The profile root counts as an allowed path below a link too: a link at a
// directory that holds the root would redirect the root.
func TestARootBelowALinkEntryIsAnAllowedPathBelowIt(t *testing.T) {
	g := newGuardFixture(t)
	outer := filepath.Join(filepath.Dir(g.root), "outer")
	mid := filepath.Join(outer, "mid")
	root := filepath.Join(mid, "root")
	must(t, os.MkdirAll(root, 0o755))
	m := g.put(t, "20261216T000000Z", []Entry{lnk(mid, g.outside), fileEntryAt(filepath.Join(root, "CLAUDE.md"))}, nil)
	_, err := Restore(g.state, "p", m.ID, root, []string{outer}, false)
	var inc *IncompleteError
	if !errors.As(err, &inc) || len(inc.NotRestored) != 2 {
		t.Fatalf("err=%v", err)
	}
	if fi, err := os.Lstat(mid); err != nil || !fi.IsDir() {
		t.Errorf("the directory that holds the root must stay: %v %v", fi, err)
	}
}
