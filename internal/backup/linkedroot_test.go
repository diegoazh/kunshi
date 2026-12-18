package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

// engineAllowed is the flat list the engine passes: root, then every target.
func engineAllowed(f fixture) []string {
	return []string{f.root, filepath.Join(f.root, "CLAUDE.md"), filepath.Join(f.root, "skills")}
}

func linkedRootFixture(t *testing.T) (f fixture, real string) {
	t.Helper()
	f = newFixture(t)
	f.targets = f.targets[:4] // the files below the root only
	real = filepath.Join(filepath.Dir(f.root), "real")
	return f, real
}

func checkLinkedRootRestored(t *testing.T, f fixture, id string, prune bool) {
	t.Helper()
	writeFile(t, filepath.Join(f.root, "CLAUDE.md"), "changed", 0o644)
	writeFile(t, filepath.Join(f.root, "settings.json"), "{}", 0o644)
	res, err := restoreIn(f.state, "work", id, engineAllowed(f), prune)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(f.root, "CLAUDE.md")) != "claude" || res.Removed != 1 {
		t.Errorf("not restored: res=%+v", res)
	}
	if _, err := os.Stat(filepath.Join(f.root, "settings.json")); !os.IsNotExist(err) {
		t.Error("an entry recorded as absent must be removed")
	}
}

func TestRestoreAcceptsARootThatBecameALink(t *testing.T) {
	for _, prune := range []bool{false, true} {
		f, real := linkedRootFixture(t)
		m, err := Create(f.state, "work", t0, f.targets, "v")
		must(t, err)
		must(t, os.Rename(f.root, real))
		testutil.DirLink(t, real, f.root)
		checkLinkedRootRestored(t, f, m.ID, prune)
	}
}

func TestRestoreAcceptsABackupTakenWhileTheRootWasALink(t *testing.T) {
	f, real := linkedRootFixture(t)
	must(t, os.Rename(f.root, real))
	testutil.DirLink(t, real, f.root)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	checkLinkedRootRestored(t, f, m.ID, true)
}

func TestRestoreNeverWidensTheAllowedAreaThroughANestedLink(t *testing.T) {
	f, _ := linkedRootFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	outside := filepath.Join(filepath.Dir(f.root), "outside")
	must(t, os.MkdirAll(filepath.Join(outside, "a"), 0o755))
	writeFile(t, filepath.Join(outside, "a", "SKILL.md"), "other", 0o644)
	must(t, os.RemoveAll(filepath.Join(f.root, "skills")))
	testutil.DirLink(t, outside, filepath.Join(f.root, "skills"))
	writeFile(t, filepath.Join(f.root, "CLAUDE.md"), "changed", 0o644)
	for _, prune := range []bool{false, true} {
		_, err = restoreIn(f.state, "work", m.ID, engineAllowed(f), prune)
		if err == nil || !strings.Contains(err.Error(), "outside the configured profile paths") {
			t.Fatalf("err=%v", err)
		}
	}
	if read(t, filepath.Join(outside, "a", "SKILL.md")) != "other" || read(t, filepath.Join(f.root, "CLAUDE.md")) != "changed" {
		t.Error("a refused restore must write nothing")
	}
	if es, _ := os.ReadDir(outside); len(es) != 1 {
		t.Errorf("outside directory changed: %v", es)
	}
}

func TestRestoreGainsNothingFromAnUnusableLinkedTopPath(t *testing.T) {
	f := newFixture(t)
	d := filepath.Dir(f.root)
	m, err := Create(f.state, "work", t0, f.targets[:1], "v")
	must(t, err)
	gone := filepath.Join(d, "gone")
	must(t, os.Mkdir(gone, 0o755))
	dangling := filepath.Join(d, "dangling")
	testutil.DirLink(t, gone, dangling)
	must(t, os.Remove(gone))
	cases := map[string]string{"dangling": dangling}
	testutil.NeedSymlinks(t)
	cases["file"] = filepath.Join(d, "tofile")
	must(t, os.Symlink(filepath.Join(f.root, "CLAUDE.md"), cases["file"]))
	cases["loop"] = filepath.Join(d, "loop")
	must(t, os.Symlink(cases["loop"], cases["loop"]))
	for name, a := range cases {
		if err := m.checkPaths([]string{a}); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
	}
}
