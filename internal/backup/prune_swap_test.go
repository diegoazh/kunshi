package backup

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

// swapAt makes the removal of the file at path swap something first, once: it is
// the moment a process of the same user changes the tree while a prune runs.
func swapAt(t *testing.T, path string, swap func()) {
	t.Helper()
	old := pruneRemove
	done := false
	pruneRemove = func(r *os.Root, name string) error {
		if filepath.Join(r.Name(), name) == path && !done {
			done = true
			swap()
		}
		return old(r, name)
	}
	t.Cleanup(func() { pruneRemove = old })
}

// swapForLink replaces the directory dir by a link to target, keeping the
// directory itself next to it.
func swapForLink(t *testing.T, dir, target string) {
	t.Helper()
	must(t, os.Rename(dir, dir+".orig"))
	testutil.DirLink(t, target, dir)
}

// victimDir is a directory outside the profile with files of the same names as
// the new files of the profile.
func victimDir(t *testing.T, names ...string) string {
	t.Helper()
	v := t.TempDir()
	for _, n := range names {
		writeFile(t, filepath.Join(v, n), "outside the profile", 0o644)
	}
	return v
}

func mustSurvive(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		if !exists(filepath.Join(dir, n)) {
			t.Errorf("%s was deleted: pruning reached outside the profile", filepath.Join(dir, n))
		}
	}
}

// A directory that is swapped for a link before it is walked is not entered:
// the link is removed as a new file and what it pointed at stays.
func TestPruneDoesNotEnterADirectorySwappedForALinkBeforeItIsWalked(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	skills := filepath.Join(f.root, "skills")
	sub := filepath.Join(skills, "sub")
	must(t, os.MkdirAll(sub, 0o755))
	writeFile(t, filepath.Join(skills, "a.md"), "new", 0o644)
	writeFile(t, filepath.Join(sub, "victim.md"), "new", 0o644)
	victim := victimDir(t, "victim.md")
	swapAt(t, filepath.Join(skills, "a.md"), func() { swapForLink(t, sub, victim) })
	_, err = Restore(f.state, "work", m.ID, f.root, nil, true)
	must(t, err)
	mustSurvive(t, victim, "victim.md")
}

// A directory that is swapped for a link while its files are being removed: the
// removals go through the directory that was opened, not through its path.
func TestPruneRemovesThroughTheOpenDirectoryWhenItsPathIsSwapped(t *testing.T) {
	skipWhereOpenDirectoriesCannotBeRenamed(t)
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	skills := filepath.Join(f.root, "skills")
	sub := filepath.Join(skills, "sub")
	must(t, os.MkdirAll(sub, 0o755))
	writeFile(t, filepath.Join(sub, "new1.md"), "new", 0o644)
	writeFile(t, filepath.Join(sub, "new2.md"), "new", 0o644)
	victim := victimDir(t, "new1.md", "new2.md")
	swapAt(t, filepath.Join(sub, "new1.md"), func() { swapForLink(t, sub, victim) })
	res, err := Restore(f.state, "work", m.ID, f.root, nil, true)
	must(t, err)
	mustSurvive(t, victim, "new1.md", "new2.md")
	if exists(filepath.Join(sub+".orig", "new1.md")) || exists(filepath.Join(sub+".orig", "new2.md")) || res.Pruned < 2 {
		t.Errorf("the new files of the directory that was opened are removed: %+v", res)
	}
}

// The same for the removal of an empty directory.
func TestPruneRemovesEmptyDirectoriesThroughTheOpenDirectoryWhenItsPathIsSwapped(t *testing.T) {
	skipWhereOpenDirectoriesCannotBeRenamed(t)
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	skills := filepath.Join(f.root, "skills")
	sub := filepath.Join(skills, "sub")
	must(t, os.MkdirAll(filepath.Join(sub, "empty"), 0o755))
	victim := t.TempDir()
	must(t, os.Mkdir(filepath.Join(victim, "empty"), 0o755))
	swapAt(t, filepath.Join(sub, "empty"), func() { swapForLink(t, sub, victim) })
	_, err = Restore(f.state, "work", m.ID, f.root, nil, true)
	must(t, err)
	mustSurvive(t, victim, "empty")
	if exists(filepath.Join(sub+".orig", "empty")) {
		t.Error("the empty directory of the directory that was opened is removed")
	}
}

func skipWhereOpenDirectoriesCannotBeRenamed(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a directory that is open cannot be renamed on Windows, so it cannot be swapped either")
	}
}

// Empty directories are removed bottom-up and the managed directory stays; a
// directory with something kept in it stays, and so does a known file.
func TestPruneRemovesEmptyDirectoriesAndKeepsTheRest(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	skills := filepath.Join(f.root, "skills")
	must(t, os.MkdirAll(filepath.Join(skills, "x", "y", "z"), 0o755))
	must(t, os.MkdirAll(filepath.Join(skills, "n", "m"), 0o755))
	writeFile(t, filepath.Join(skills, "n", "new.md"), "new", 0o644)
	agents := filepath.Join(f.root, "agents")
	must(t, os.MkdirAll(filepath.Join(agents, "e"), 0o755))
	res, err := Restore(f.state, "work", m.ID, f.root, nil, true)
	must(t, err)
	for _, gone := range []string{filepath.Join(skills, "x"), filepath.Join(skills, "n"), filepath.Join(agents, "e")} {
		if exists(gone) {
			t.Errorf("%s should have been removed", gone)
		}
	}
	if !exists(agents) || !exists(filepath.Join(skills, "a", "SKILL.md")) || res.Pruned != 1 {
		t.Errorf("the managed directories and the known files stay: %+v", res)
	}
}

// A managed directory that is now a link is not entered: a link the failed run
// created is removed as a new file and its target is left alone.
func TestPruneRemovesANewLinkWhereAManagedDirectoryWasAbsent(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	agents := filepath.Join(f.root, "agents")
	victim := victimDir(t, "x.md")
	testutil.DirLink(t, victim, agents)
	res, err := Restore(f.state, "work", m.ID, f.root, nil, true)
	must(t, err)
	mustSurvive(t, victim, "x.md")
	if exists(agents) || res.Pruned != 1 {
		t.Errorf("the new link is removed as a new file: %+v", res)
	}
}

func TestPruneReportsALinkItCannotRemove(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	agents := filepath.Join(f.root, "agents")
	victim := victimDir(t, "x.md")
	testutil.DirLink(t, victim, agents)
	failPrune(t, agents)
	_, err = Restore(f.state, "work", m.ID, f.root, nil, true)
	inc := asIncomplete(t, err)
	if len(inc.NotRemoved) != 1 || inc.NotRemoved[0] != agents {
		t.Errorf("%+v", inc)
	}
	mustSurvive(t, victim, "x.md")
}

// A managed directory that cannot be opened is reported and the others are
// still pruned.
func TestPruneReportsAManagedDirectoryItCannotOpen(t *testing.T) {
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("permission bits do not stop this user")
	}
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	agents := filepath.Join(f.root, "agents")
	fresh := filepath.Join(f.root, "skills", "new.md")
	must(t, os.Mkdir(agents, 0o755))
	writeFile(t, fresh, "x", 0o644)
	must(t, os.Chmod(agents, 0))
	t.Cleanup(func() { os.Chmod(agents, 0o755) })
	_, err = Restore(f.state, "work", m.ID, f.root, nil, true)
	inc := asIncomplete(t, err)
	if len(inc.NotWalked) != 1 || inc.NotWalked[0] != agents || exists(fresh) {
		t.Errorf("%+v", inc)
	}
}

// An entry that disappears between the listing and its inspection is skipped.
func TestPruneSkipsAnEntryThatIsGoneSinceItWasListed(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	skills := filepath.Join(f.root, "skills")
	writeFile(t, filepath.Join(skills, "a.md"), "new", 0o644)
	writeFile(t, filepath.Join(skills, "z.md"), "new", 0o644)
	swapAt(t, filepath.Join(skills, "a.md"), func() { must(t, os.Remove(filepath.Join(skills, "z.md"))) })
	res, err := Restore(f.state, "work", m.ID, f.root, nil, true)
	must(t, err)
	if res.Pruned != 1 || exists(filepath.Join(skills, "a.md")) {
		t.Errorf("%+v", res)
	}
}

// A directory that is not the one that was inspected is not entered.
func TestPruneDoesNotEnterADirectoryThatIsNotTheOneInspected(t *testing.T) {
	d, other := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(d, "new.md"), "x", 0o644)
	root, err := os.OpenRoot(d)
	must(t, err)
	defer root.Close()
	st, err := os.Lstat(other)
	must(t, err)
	var res pruneResult
	never := func(string) bool { return false }
	res.walk(root, st, d, never, never)
	if len(res.notWalked) != 1 || res.notWalked[0].path != d || res.pruned != 0 || !exists(filepath.Join(d, "new.md")) {
		t.Errorf("%+v", res)
	}
}

// A managed directory that cannot be inspected is reported, not mistaken for a
// missing one.
func TestPruneReportsAManagedDirectoryItCannotInspect(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows reports a path below a file as not found")
	}
	f := filepath.Join(t.TempDir(), "f")
	writeFile(t, f, "x", 0o644)
	res := pruneDir(filepath.Join(f, "below"), func(string) bool { return false }, func(string) bool { return false })
	if len(res.notWalked) != 1 {
		t.Errorf("%+v", res)
	}
}

// replaceLinkByDirectory puts a non-empty directory, with an empty
// subdirectory and a file, where the link at path was.
func replaceLinkByDirectory(t *testing.T, path string) (emptySub, file string) {
	t.Helper()
	must(t, os.Remove(path))
	emptySub, file = filepath.Join(path, "empty"), filepath.Join(path, "kept.md")
	must(t, os.MkdirAll(emptySub, 0o755))
	writeFile(t, file, "kept", 0o644)
	return emptySub, file
}

// A link that became a non-empty directory is reported and left alone at every
// level: its empty subdirectories stay too, while new files elsewhere are pruned.
func TestPruneLeavesAReplacedManagedLinkAloneAtEveryLevel(t *testing.T) {
	t.Run("the managed directory itself", func(t *testing.T) {
		l := newDirLinkFixture(t)
		other := filepath.Join(l.root, "other")
		l.targets = append(l.targets, Target{Path: other, Dir: true})
		m := l.create(t)
		emptySub, file := replaceLinkByDirectory(t, l.skills)
		must(t, os.MkdirAll(other, 0o755))
		fresh := filepath.Join(other, "new.md")
		writeFile(t, fresh, "new", 0o644)
		res, err := Restore(l.state, "work", m.ID, l.root, nil, true)
		must(t, err)
		if !exists(emptySub) || !exists(file) {
			t.Errorf("the directory that replaced the link was changed: empty=%v file=%v", exists(emptySub), exists(file))
		}
		if exists(fresh) || res.Pruned != 1 {
			t.Errorf("new files outside it are still pruned: %+v", res)
		}
	})
	t.Run("a link below a managed directory", func(t *testing.T) {
		d := t.TempDir()
		root, shared := filepath.Join(d, "root"), filepath.Join(d, "dotfiles")
		skills := filepath.Join(root, "skills")
		must(t, os.MkdirAll(skills, 0o755))
		must(t, os.MkdirAll(filepath.Join(shared, "x"), 0o755))
		writeFile(t, filepath.Join(shared, "x", "f.md"), "f", 0o644)
		nested := filepath.Join(skills, "shared")
		testutil.DirLink(t, shared, nested)
		state := filepath.Join(d, "state")
		m, err := Create(state, "work", t0, []Target{{Path: skills, Dir: true}}, "v")
		must(t, err)
		emptySub, file := replaceLinkByDirectory(t, nested)
		fresh := filepath.Join(skills, "new.md")
		writeFile(t, fresh, "new", 0o644)
		res, err := Restore(state, "work", m.ID, root, nil, true)
		must(t, err)
		if !exists(emptySub) || !exists(file) {
			t.Errorf("the directory that replaced the link was changed: empty=%v file=%v", exists(emptySub), exists(file))
		}
		if exists(fresh) || res.Pruned != 1 {
			t.Errorf("new files outside it are still pruned: %+v", res)
		}
	})
}
