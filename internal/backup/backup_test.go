package backup

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/testutil"
)

var t0 = time.Date(2026, 12, 3, 19, 4, 22, 0, time.UTC)

type fixture struct {
	state, root, cj string
	targets         []Target
	hasLink         bool // skills/link, a file symlink; false where symlinks cannot be created (Windows without the privilege)
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	d := t.TempDir()
	f := fixture{state: filepath.Join(d, "state"), root: filepath.Join(d, "root"), cj: filepath.Join(d, "root", ".claude.json")}
	must(t, os.MkdirAll(filepath.Join(f.root, "skills", "a"), 0o755))
	writeFile(t, filepath.Join(f.root, "CLAUDE.md"), "claude", 0o644)
	writeFile(t, filepath.Join(f.root, "skills", "a", "SKILL.md"), "skill-a", 0o644)
	writeFile(t, f.cj, `{"secret":"TOKEN-123"}`, 0o600)
	if err := os.Symlink("a/SKILL.md", filepath.Join(f.root, "skills", "link")); err == nil {
		f.hasLink = true
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	f.targets = []Target{
		{Path: filepath.Join(f.root, "CLAUDE.md")},
		{Path: filepath.Join(f.root, "settings.json")}, // absent
		{Path: filepath.Join(f.root, "skills"), Dir: true},
		{Path: filepath.Join(f.root, "agents"), Dir: true}, // absent dir
		{Path: f.cj},
	}
	return f
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, p, c string, mode os.FileMode) {
	t.Helper()
	must(t, os.WriteFile(p, []byte(c), mode))
	must(t, os.Chmod(p, mode))
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	must(t, err)
	return string(b)
}

func TestCreateStoresPrivateBackupWithManifest(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "gentle-ai 5.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "20261203T190422Z" || m.Profile != "work" || m.GentleAIVersion != "gentle-ai 5.1.0" {
		t.Fatalf("m=%+v", m)
	}
	dir := filepath.Join(f.state, "backups", "work", m.ID)
	// Windows has no permission bits; there the access list is checked instead
	// (internal/fsutil and internal/engine tests).
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
			t.Errorf("dir mode %v", st.Mode())
		}
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			st, _ := os.Stat(p)
			want := os.FileMode(0o600)
			if d.IsDir() {
				want = 0o700
			}
			if st.Mode().Perm() != want {
				t.Errorf("%s mode %v want %v", p, st.Mode().Perm(), want)
			}
			return nil
		})
	}
	kinds := map[string]string{}
	for _, e := range m.Entries {
		rel, _ := filepath.Rel(f.root, e.Path)
		kinds[filepath.ToSlash(rel)] = e.Kind
	}
	want := map[string]string{"CLAUDE.md": "file", "settings.json": "absent", "skills/a/SKILL.md": "file", ".claude.json": "file"}
	if f.hasLink {
		want["skills/link"] = "symlink"
	}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds=%v", kinds)
	}
	if !reflect.DeepEqual(m.Dirs, []string{filepath.Join(f.root, "skills"), filepath.Join(f.root, "agents")}) {
		t.Errorf("dirs=%v", m.Dirs)
	}
	if err := m.Verify(f.state); err != nil {
		t.Fatal(err)
	}
	for _, e := range m.Entries {
		if e.Kind == "file" && len(e.SHA256) != 64 {
			t.Errorf("entry %s hash %q", e.Path, e.SHA256)
		}
	}
}

func TestCreateSameSecondGetsDistinctID(t *testing.T) {
	f := newFixture(t)
	a, _ := Create(f.state, "work", t0, f.targets, "v")
	b, err := Create(f.state, "work", t0, f.targets, "v")
	if err != nil || a.ID == b.ID {
		t.Fatalf("a=%s b=%s err=%v", a.ID, b.ID, err)
	}
	ids, err := List(f.state, "work")
	if err != nil || !reflect.DeepEqual(ids, []string{a.ID, b.ID}) {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	if ids, err := List(f.state, "none"); err != nil || len(ids) != 0 {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
}

func TestRestoreRollsBackExactlyTheManifest(t *testing.T) {
	f := newFixture(t)
	m, _ := Create(f.state, "work", t0, f.targets, "v")
	writeFile(t, filepath.Join(f.root, "CLAUDE.md"), "changed", 0o600)
	writeFile(t, filepath.Join(f.root, "settings.json"), "{}", 0o644)
	must(t, os.Remove(filepath.Join(f.root, "skills", "a", "SKILL.md")))
	if f.hasLink {
		must(t, os.Remove(filepath.Join(f.root, "skills", "link")))
	}
	writeFile(t, filepath.Join(f.root, "skills", "new.md"), "new", 0o644)
	must(t, os.MkdirAll(filepath.Join(f.root, "agents"), 0o755))
	writeFile(t, filepath.Join(f.root, "agents", "x.md"), "x", 0o644)
	writeFile(t, filepath.Join(f.root, "unrelated.txt"), "keep", 0o644)

	res, err := Restore(f.state, "work", m.ID, f.root, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(f.root, "CLAUDE.md")) != "claude" || read(t, filepath.Join(f.root, "skills", "a", "SKILL.md")) != "skill-a" {
		t.Error("files not restored")
	}
	if st, _ := os.Stat(filepath.Join(f.root, "CLAUDE.md")); st.Mode().Perm() != testutil.Perm(0o644) {
		t.Errorf("mode %v", st.Mode())
	}
	if f.hasLink {
		if l, err := os.Readlink(filepath.Join(f.root, "skills", "link")); err != nil || l != filepath.FromSlash("a/SKILL.md") {
			t.Errorf("symlink %q %v", l, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.root, "settings.json")); !os.IsNotExist(err) {
		t.Error("file that did not exist at backup time must be removed")
	}
	for _, keep := range []string{"skills/new.md", "agents/x.md", "unrelated.txt"} {
		if _, err := os.Stat(filepath.Join(f.root, keep)); err != nil {
			t.Errorf("%s must be left alone without prune: %v", keep, err)
		}
	}
	wantRestored := 4 // CLAUDE.md, SKILL.md, .claude.json and the link
	if !f.hasLink {
		wantRestored = 3
	}
	if res.Restored != wantRestored || res.Removed != 1 || res.Pruned != 0 {
		t.Errorf("res=%+v", res)
	}
}

func TestRestorePruneNewRemovesFilesCreatedInBackedUpDirs(t *testing.T) {
	f := newFixture(t)
	m, _ := Create(f.state, "work", t0, f.targets, "v")
	writeFile(t, filepath.Join(f.root, "skills", "new.md"), "new", 0o644)
	must(t, os.MkdirAll(filepath.Join(f.root, "agents"), 0o755))
	writeFile(t, filepath.Join(f.root, "agents", "x.md"), "x", 0o644)
	writeFile(t, filepath.Join(f.root, "unrelated.txt"), "keep", 0o644)
	res, err := Restore(f.state, "work", m.ID, f.root, nil, true)
	if err != nil || res.Pruned != 2 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	for _, gone := range []string{"skills/new.md", "agents/x.md"} {
		if _, err := os.Stat(filepath.Join(f.root, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should be pruned", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(f.root, "unrelated.txt")); err != nil {
		t.Error("files outside backed-up dirs must survive")
	}
}

func TestRestoreVerifiesHashesBeforeWritingAnything(t *testing.T) {
	f := newFixture(t)
	m, _ := Create(f.state, "work", t0, f.targets, "v")
	writeFile(t, filepath.Join(f.root, "CLAUDE.md"), "changed", 0o644)
	dir := filepath.Join(f.state, "backups", "work", m.ID, "files")
	ents, _ := os.ReadDir(dir)
	must(t, os.WriteFile(filepath.Join(dir, ents[len(ents)-1].Name()), []byte("tampered"), 0o600))
	_, err := Restore(f.state, "work", m.ID, f.root, nil, false)
	if err == nil || !strings.Contains(err.Error(), "hash") {
		t.Fatalf("err=%v", err)
	}
	if read(t, filepath.Join(f.root, "CLAUDE.md")) != "changed" {
		t.Error("nothing may be restored when verification fails")
	}
	if err := m.Verify(f.state); err == nil {
		t.Error("Verify must fail on tampered blob")
	}
}

func TestRestoreRefusesPathsOutsideAllowedAndNeverPrintsSecrets(t *testing.T) {
	f := newFixture(t)
	m, _ := Create(f.state, "work", t0, f.targets, "v")
	_, err := Restore(f.state, "work", m.ID, filepath.Join(f.root, "skills"), nil, false)
	if err == nil || !strings.Contains(err.Error(), "outside") || strings.Contains(err.Error(), "TOKEN-123") {
		t.Fatalf("err=%v", err)
	}
}

func TestRestoreErrors(t *testing.T) {
	f := newFixture(t)
	if _, err := Restore(f.state, "work", "nope", f.root, nil, false); err == nil {
		t.Error("unknown backup id")
	}
	for _, id := range []string{"../x", "a/b", ""} {
		if _, err := Restore(f.state, "work", id, f.root, nil, false); err == nil || !strings.Contains(err.Error(), "invalid") {
			t.Errorf("id %q: err=%v", id, err)
		}
	}
	m, _ := Create(f.state, "work", t0, f.targets, "v")
	if _, err := Restore(f.state, "other", m.ID, f.root, nil, false); err == nil {
		t.Error("backup of another profile must not be found")
	}
	mp := filepath.Join(f.state, "backups", "work", m.ID, "manifest.json")
	must(t, os.WriteFile(mp, []byte("{"), 0o600))
	if _, err := Restore(f.state, "work", m.ID, f.root, nil, false); err == nil {
		t.Error("corrupt manifest")
	}
}

func TestChangedReportsModifiedAddedAndCreatedPaths(t *testing.T) {
	f := newFixture(t)
	m, _ := Create(f.state, "work", t0, f.targets, "v")
	got, err := Changed(m)
	if err != nil || len(got) != 0 {
		t.Fatalf("got=%v err=%v", got, err)
	}
	writeFile(t, filepath.Join(f.root, "CLAUDE.md"), "changed", 0o644)
	writeFile(t, filepath.Join(f.root, "settings.json"), "{}", 0o644)
	writeFile(t, filepath.Join(f.root, "skills", "new.md"), "n", 0o644)
	if f.hasLink {
		must(t, os.Remove(filepath.Join(f.root, "skills", "link")))
		must(t, os.Symlink("elsewhere", filepath.Join(f.root, "skills", "link")))
	}
	writeFile(t, f.cj, `{"secret":"other"}`, 0o600)
	got, err = Changed(m)
	rel := []string{}
	for _, p := range got {
		r, _ := filepath.Rel(f.root, p)
		rel = append(rel, filepath.ToSlash(r))
	}
	want := []string{".claude.json", "CLAUDE.md", "settings.json", "skills/link", "skills/new.md"}
	if !f.hasLink {
		want = []string{".claude.json", "CLAUDE.md", "settings.json", "skills/new.md"}
	}
	if err != nil || !reflect.DeepEqual(rel, want) {
		t.Fatalf("got=%v err=%v", rel, err)
	}
}

func TestBlob(t *testing.T) {
	f := newFixture(t)
	m, _ := Create(f.state, "work", t0, f.targets, "v")
	b, ok, err := m.Blob(f.state, filepath.Join(f.root, "CLAUDE.md"))
	if err != nil || !ok || string(b) != "claude" {
		t.Fatalf("b=%q ok=%v err=%v", b, ok, err)
	}
	if _, ok, _ := m.Blob(f.state, filepath.Join(f.root, "settings.json")); ok {
		t.Error("absent entries have no blob")
	}
}

func TestCreateErrors(t *testing.T) {
	f := newFixture(t)
	if _, err := Create(f.state, "../evil", t0, f.targets, "v"); err == nil {
		t.Error("unsafe profile name")
	}
	if _, err := Create(f.state, "work", t0, []Target{{Path: "relative"}}, "v"); err == nil {
		t.Error("relative target")
	}
	must(t, os.WriteFile(f.state+"x", nil, 0o600))
	if _, err := Create(f.state+"x", "work", t0, f.targets, "v"); err == nil {
		t.Error("state dir is a file")
	}
}

func TestRestorePruneNewRemovesDirectoriesEmptiedByPruning(t *testing.T) {
	f := newFixture(t)
	m, _ := Create(f.state, "work", t0, f.targets, "v")
	must(t, os.MkdirAll(filepath.Join(f.root, "skills", "created", "deep"), 0o755))
	writeFile(t, filepath.Join(f.root, "skills", "created", "deep", "x.md"), "x", 0o644)
	must(t, os.MkdirAll(filepath.Join(f.root, "agents", "sub"), 0o755))
	writeFile(t, filepath.Join(f.root, "agents", "sub", "y.md"), "y", 0o644)
	if _, err := Restore(f.state, "work", m.ID, f.root, nil, true); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"skills/created", "agents/sub"} {
		if _, err := os.Stat(filepath.Join(f.root, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should be removed once empty", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(f.root, "skills", "a", "SKILL.md")); err != nil {
		t.Error("backed-up content must survive")
	}
	if st, err := os.Stat(filepath.Join(f.root, "skills")); err != nil || !st.IsDir() {
		t.Error("the backed-up directory itself stays")
	}
}

func TestRemoveDeletesOneBackupAndRejectsUnsafeNames(t *testing.T) {
	f := newFixture(t)
	m, err := Create(f.state, "p", time.Unix(0, 0), nil, "v")
	must(t, err)
	must(t, Remove(f.state, "p", m.ID))
	if ids, _ := List(f.state, "p"); len(ids) != 0 {
		t.Errorf("backup not removed: %v", ids)
	}
	for _, bad := range [][2]string{{"../x", m.ID}, {"p", "../x"}, {"p", ""}} {
		if err := Remove(f.state, bad[0], bad[1]); err == nil {
			t.Errorf("Remove(%q, %q) must fail", bad[0], bad[1])
		}
	}
}

func TestListOrdersSuffixedIDsNumerically(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"20260101T000000Z-10", "20260101T000000Z-2", "20260101T000000Z", "20250101T000000Z"} {
		must(t, os.MkdirAll(filepath.Join(f.state, "backups", "p", id), 0o700))
	}
	got, err := List(f.state, "p")
	must(t, err)
	want := []string{"20250101T000000Z", "20260101T000000Z", "20260101T000000Z-2", "20260101T000000Z-10"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestCreateRecordsSymlinksAndRejectsUnsupportedTypes(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "t")
	writeFile(t, target, "x", 0o644)
	link := filepath.Join(dir, "l")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	m, err := Create(f.state, "p", time.Unix(0, 0), []Target{{Path: link}}, "v")
	must(t, err)
	if len(m.Entries) != 1 || m.Entries[0].Kind != kindSymlink || m.Entries[0].Link != target || m.Entries[0].Blob != "" {
		t.Errorf("entries=%+v", m.Entries)
	}
	if _, err := Create(f.state, "p", time.Unix(1, 0), []Target{{Path: dir}}, "v"); err == nil || !strings.Contains(err.Error(), "unsupported file type") {
		t.Errorf("a directory given as a file target must be refused: %v", err)
	}
}

func TestCreateFailsWhenAFileCannotBeRead(t *testing.T) {
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("permission bits are not enforced here")
	}
	f := newFixture(t)
	p := filepath.Join(t.TempDir(), "secret")
	writeFile(t, p, "x", 0o000)
	if _, err := Create(f.state, "p", time.Unix(0, 0), []Target{{Path: p}}, "v"); err == nil {
		t.Error("an unreadable file must fail the backup, never be skipped")
	}
}

func TestCreateFailsWhenTheStateDirIsAFile(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "state")
	writeFile(t, blocker, "x", 0o644)
	if _, err := Create(blocker, "p", time.Unix(0, 0), nil, "v"); err == nil {
		t.Error("state dir that is a file must fail")
	}
}
