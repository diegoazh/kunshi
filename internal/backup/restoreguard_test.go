package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

// linkEntryKind is the kind a restore can create here: a symlink on Unix, a
// junction on Windows (a file symlink needs a privilege there).
func linkEntryKind() string {
	if runtime.GOOS == "windows" {
		return kindJunction
	}
	return kindSymlink
}

// tree lists every path below dir with its type and, for a file, its content,
// so a test can prove a directory is byte-for-byte what it was.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		line := rel + " " + d.Type().String()
		if d.Type().IsRegular() {
			b, rerr := os.ReadFile(p)
			must(t, rerr)
			line += " " + string(b)
		}
		out = append(out, line)
		return nil
	}))
	sort.Strings(out)
	return out
}

// guardFixture is a profile root and an outside directory with a file that no
// restore may touch. The manifest it builds has a link entry for a name that
// does not exist under the root (so nothing is resolved through it while the
// paths are checked), pointing outside, followed by the entries of the case.
type guardFixture struct {
	state, root, outside, evil string
}

func newGuardFixture(t *testing.T) guardFixture {
	t.Helper()
	d := t.TempDir()
	g := guardFixture{state: filepath.Join(d, "state"), root: filepath.Join(d, "root"), outside: filepath.Join(d, "outside")}
	g.evil = filepath.Join(g.root, "evil")
	must(t, os.MkdirAll(g.root, 0o755))
	must(t, os.MkdirAll(filepath.Join(g.outside, "sub"), 0o755))
	writeFile(t, filepath.Join(g.outside, "victim.txt"), "victim", 0o644)
	writeFile(t, filepath.Join(g.outside, "sub", "stale.txt"), "stale", 0o644)
	return g
}

func (g guardFixture) manifest(t *testing.T, entries []Entry, dirs []string) Manifest {
	t.Helper()
	m := Manifest{Version: 1, ID: "20261216T000000Z", Profile: "p", Dirs: dirs,
		Entries: append([]Entry{{Path: g.evil, Kind: linkEntryKind(), Link: g.outside}}, entries...)}
	writeManifest(t, g.state, m)
	must(t, os.WriteFile(filepath.Join(g.state, "backups", "p", m.ID, "files", "0000"), []byte("planted"), 0o600))
	return m
}

func fileEntryAt(p string) Entry {
	return Entry{Path: p, Kind: kindFile, Mode: 0o644, SHA256: sha("planted"), Blob: "0000"}
}

// A link entry for a missing name is accepted when the paths are checked, since
// nothing exists there yet; restoring it must not turn the entries below it
// into writes, removals or pruning outside the allowed area.
func TestRestoreRefusesPathsBelowALinkItCreatedThatLeavesTheAllowedArea(t *testing.T) {
	for name, tc := range map[string]struct {
		entries func(g guardFixture) ([]Entry, []string)
		list    func(inc *IncompleteError) []string
	}{
		"write": {func(g guardFixture) ([]Entry, []string) {
			return []Entry{fileEntryAt(filepath.Join(g.evil, "pwned.txt")), fileEntryAt(filepath.Join(g.evil, "deeper", "pwned.txt"))}, nil
		}, func(inc *IncompleteError) []string { return inc.NotRestored }},
		"overwrite": {func(g guardFixture) ([]Entry, []string) {
			return []Entry{fileEntryAt(filepath.Join(g.evil, "victim.txt"))}, nil
		}, func(inc *IncompleteError) []string { return inc.NotRestored }},
		"removal": {func(g guardFixture) ([]Entry, []string) {
			return []Entry{{Path: filepath.Join(g.evil, "victim.txt"), Kind: kindAbsent}}, nil
		}, func(inc *IncompleteError) []string { return inc.NotRemoved }},
		"prune": {func(g guardFixture) ([]Entry, []string) {
			return nil, []string{filepath.Join(g.evil, "sub")}
		}, func(inc *IncompleteError) []string { return inc.NotWalked }},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGuardFixture(t)
			entries, dirs := tc.entries(g)
			m := g.manifest(t, entries, dirs)
			before := tree(t, g.outside)
			res, err := Restore(g.state, "p", m.ID, g.root, nil, true)
			var inc *IncompleteError
			if !errors.As(err, &inc) {
				t.Fatalf("the refusal must be collected as a failure of the restore, got %v (res=%+v)", err, res)
			}
			if len(tc.list(inc)) == 0 {
				t.Errorf("the refused path is not listed where it belongs: %+v", inc)
			}
			if !strings.Contains(err.Error(), "was not touched") {
				t.Errorf("the reason is missing: %v", err)
			}
			if after := tree(t, g.outside); strings.Join(after, "\n") != strings.Join(before, "\n") {
				t.Errorf("the outside directory changed:\nbefore %q\nafter  %q", before, after)
			}
		})
	}
}

// A rule target (native_review) may live behind a link that is already there:
// it is an allowed path of its own and is restored through the link in one go.
func TestRestoreStillWritesAnAllowedTargetBehindALinkThatIsOnDisk(t *testing.T) {
	g := newGuardFixture(t)
	target := filepath.Join(g.evil, "native.md")
	m := g.manifest(t, []Entry{fileEntryAt(target)}, nil)
	testutil.DirLink(t, g.outside, g.evil)
	res, err := restoreIn(g.state, "p", m.ID, []string{g.root, target}, true)
	if err != nil {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if read(t, filepath.Join(g.outside, "native.md")) != "planted" || read(t, filepath.Join(g.outside, "victim.txt")) != "victim" {
		t.Error("the target behind the link was not restored, or something else changed")
	}
}

// When that link is missing, the restore does not create it, because an
// allowed path lies below it: the link and the file behind it are reported as
// not restored, with a reason that says what to do. Once the user has created
// the link, the next restore keeps it and writes the target.
func TestRestoreOfATargetBehindAMissingLinkAsksForTheLinkByHand(t *testing.T) {
	g := newGuardFixture(t)
	target := filepath.Join(g.evil, "native.md")
	m := g.manifest(t, []Entry{fileEntryAt(target)}, nil)
	allowed := []string{g.root, target}
	before := tree(t, g.outside)
	_, err := restoreIn(g.state, "p", m.ID, allowed, true)
	var inc *IncompleteError
	if !errors.As(err, &inc) || len(inc.NotRestored) != 2 || inc.NotRestored[0] != g.evil || inc.NotRestored[1] != target {
		t.Fatalf("first run: %v", err)
	}
	for _, want := range []string{g.evil + ": not restored: evil is a link to " + g.outside, "create the link by hand and restore again", "lies below " + g.evil + ", a link that was not created"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the reason must say what happened and what to do, missing %q: %v", want, err)
		}
	}
	if _, err := os.Lstat(g.evil); err == nil {
		t.Error("the link was created")
	}
	sameTree(t, "the outside directory", before, tree(t, g.outside))
	testutil.DirLink(t, g.outside, g.evil)
	if res, err := restoreIn(g.state, "p", m.ID, allowed, true); err != nil || res.LinksKept != 1 {
		t.Fatalf("second run: res=%+v err=%v", res, err)
	}
	if read(t, filepath.Join(g.outside, "native.md")) != "planted" {
		t.Error("the second restore must write the target")
	}
}

// The link entry of a tampered manifest sits at an allowed path itself (the
// root, a rule target outside the root) or at a parent of a nested allowed
// target. The restore fails (the root is refused up front, the paths below a
// rule target that is a link are outside the allowed area, the link at a parent
// of a nested target is not created) and no path is written, removed or pruned
// through a link.
func TestRestoreNeverWritesThroughALinkItCreatedAtAnAllowedPath(t *testing.T) {
	type scene struct {
		name    string
		prepare func(g guardFixture) (linkAt string, allowed []string, below string)
	}
	scenes := []scene{
		{"missing root", func(g guardFixture) (string, []string, string) {
			must(t, os.RemoveAll(g.root))
			return g.root, []string{g.root}, g.root
		}},
		{"empty directory as root", func(g guardFixture) (string, []string, string) {
			return g.root, []string{g.root}, g.root
		}},
		{"rule target outside the root", func(g guardFixture) (string, []string, string) {
			rules := filepath.Join(filepath.Dir(g.root), "rules")
			return rules, []string{g.root, rules}, rules
		}},
		{"parent of a nested allowed target", func(g guardFixture) (string, []string, string) {
			a := filepath.Join(g.root, "a")
			return a, []string{g.root, filepath.Join(a, "b", "target.md")}, filepath.Join(a, "b")
		}},
	}
	for _, sc := range scenes {
		for _, kind := range []string{"write", "removal", "prune"} {
			t.Run(sc.name+"/"+kind, func(t *testing.T) {
				g := newGuardFixture(t)
				must(t, os.MkdirAll(filepath.Join(g.outside, "b"), 0o755))
				writeFile(t, filepath.Join(g.outside, "b", "victim.txt"), "victim-b", 0o644)
				linkAt, allowed, below := sc.prepare(g)
				name := "victim.txt"
				if sc.name == "parent of a nested allowed target" {
					name = "target.md" // the allowed target itself
					writeFile(t, filepath.Join(g.outside, "b", name), "victim-t", 0o644)
				}
				var entries []Entry
				var dirs []string
				switch kind {
				case "write":
					entries = []Entry{fileEntryAt(filepath.Join(below, "pwned.txt")), fileEntryAt(filepath.Join(below, name))}
				case "removal":
					entries = []Entry{{Path: filepath.Join(below, name), Kind: kindAbsent}}
				case "prune":
					dirs = []string{filepath.Join(below, "sub")}
					if sc.name == "parent of a nested allowed target" {
						dirs = []string{below}
					}
				}
				m := Manifest{Version: 1, ID: "20261216T000000Z", Profile: "p", Dirs: dirs,
					Entries: append([]Entry{{Path: linkAt, Kind: linkEntryKind(), Link: g.outside}}, entries...)}
				writeManifest(t, g.state, m)
				must(t, os.WriteFile(filepath.Join(g.state, "backups", "p", m.ID, "files", "0000"), []byte("planted"), 0o600))
				before := tree(t, g.outside)
				_, err := restoreIn(g.state, "p", m.ID, allowed, true)
				// A link at an allowed path with paths below it is refused up front;
				// the nested case fails per path. Either way the restore fails.
				if err == nil {
					t.Fatal("the restore must fail")
				}
				if after := tree(t, g.outside); strings.Join(after, "\n") != strings.Join(before, "\n") {
					t.Errorf("the outside directory changed:\nbefore %q\nafter  %q", before, after)
				}
			})
		}
	}
}

// A directory that took a link's place is reported as "non-empty" only when it
// is; any other failure to remove it is an error of the restore.
func TestRestoreLinkReportsNonEmptyOnlyForANonEmptyDirectory(t *testing.T) {
	setup := func(t *testing.T) (guardFixture, Manifest) {
		g := newGuardFixture(t)
		m := g.manifest(t, nil, nil)
		must(t, os.Mkdir(g.evil, 0o755)) // a directory where the link was
		return g, m
	}
	t.Run("non-empty", func(t *testing.T) {
		g, m := setup(t)
		writeFile(t, filepath.Join(g.evil, "mine.txt"), "mine", 0o644)
		res, err := Restore(g.state, "p", m.ID, g.root, nil, false)
		if err != nil || !strings.Contains(strings.Join(res.Notes, "\n"), "non-empty directory") {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		if read(t, filepath.Join(g.evil, "mine.txt")) != "mine" {
			t.Error("the directory was touched")
		}
	})
	t.Run("another failure", func(t *testing.T) {
		g, m := setup(t)
		old := restoreRemoveDir
		restoreRemoveDir = func(p string) error { return &fs.PathError{Op: "remove", Path: p, Err: fs.ErrPermission} }
		defer func() { restoreRemoveDir = old }()
		res, err := Restore(g.state, "p", m.ID, g.root, nil, false)
		var inc *IncompleteError
		if !errors.As(err, &inc) || len(inc.NotRestored) != 1 || inc.NotRestored[0] != g.evil {
			t.Fatalf("the failure must reach the IncompleteError: err=%v res=%+v", err, res)
		}
		if strings.Contains(strings.Join(res.Notes, "\n"), "non-empty") {
			t.Errorf("not a non-empty directory: %v", res.Notes)
		}
	})
}
