package backup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// dirLinkFixture has one managed directory link (a symlink on unix, a junction
// on Windows, where file symlinks need a privilege): the link-record checks
// below run on every system.
type dirLinkFixture struct {
	fixture
	shared, skills string
	word           string // how the link is called in reports
}

func newDirLinkFixture(t *testing.T) dirLinkFixture {
	t.Helper()
	d := t.TempDir()
	f := fixture{state: filepath.Join(d, "state"), root: filepath.Join(d, "root")}
	l := dirLinkFixture{fixture: f, shared: filepath.Join(d, "dotfiles"), word: "symlink"}
	if runtime.GOOS == "windows" {
		l.word = "junction"
	}
	must(t, os.MkdirAll(f.root, 0o755))
	writeFile(t, filepath.Join(f.root, "plain.md"), "plain", 0o644)
	must(t, os.MkdirAll(filepath.Join(l.shared, "skills", "a"), 0o755))
	writeFile(t, filepath.Join(l.shared, "skills", "a", "SKILL.md"), "skill-a", 0o644)
	l.skills = filepath.Join(f.root, "skills")
	testutil.DirLink(t, filepath.Join(l.shared, "skills"), l.skills)
	l.targets = []Target{{Path: filepath.Join(f.root, "plain.md")}, {Path: l.skills, Dir: true}}
	return l
}

func (l dirLinkFixture) create(t *testing.T) *Manifest {
	t.Helper()
	m, err := Create(l.state, "work", t0, l.targets, "v")
	must(t, err)
	if len(m.Links) != 1 {
		t.Fatalf("links=%+v", m.Links)
	}
	return m
}

func TestDirLinkRecordsAreValidatedOnEverySystem(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(l dirLinkFixture, m *Manifest)
		want string
	}{
		"path outside the roots": {func(l dirLinkFixture, m *Manifest) {
			m.Links[0].Path = filepath.Join(filepath.Dir(l.root), "secret.txt")
		}, "link record"},
		"relative path": {func(l dirLinkFixture, m *Manifest) { m.Links[0].Path = "skills" }, "absolute"},
		"another target": {func(l dirLinkFixture, m *Manifest) {
			m.Links[0].Target = filepath.Join(filepath.Dir(l.root), "elsewhere")
		}, "link record"},
		"path is not clean": {func(l dirLinkFixture, m *Manifest) {
			m.Links[0].Path = l.root + "/skills/../../secret.txt"
		}, "clean"},
		"record without a link entry": {func(l dirLinkFixture, m *Manifest) {
			m.Links = append(m.Links, LinkRecord{Path: filepath.Join(l.root, "plain.md"), Target: "x", Status: StatusUnavailable})
		}, "link record"},
		"the same link recorded twice": {func(l dirLinkFixture, m *Manifest) {
			m.Links = append(m.Links, m.Links[0])
		}, "link record"},
		"another kind": {func(l dirLinkFixture, m *Manifest) {
			if l.word == "junction" {
				m.Links[0].Kind = ""
			} else {
				m.Links[0].Kind = kindJunction
			}
		}, "link record"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newDirLinkFixture(t)
			m := l.create(t)
			tamper(t, l.fixture, m, func(m *Manifest) { tc.edit(l, m) })
			if _, err := Load(l.state, "work", m.ID); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Load: err=%v, want it to mention %q", err, tc.want)
			}
			res, err := Restore(l.state, "work", m.ID, l.root, nil, true)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
			if len(res.Notes) != 0 {
				t.Errorf("nothing may be reported or read through a rejected record: %v", res.Notes)
			}
		})
	}
	// An untouched manifest restores.
	l := newDirLinkFixture(t)
	m := l.create(t)
	if _, err := Restore(l.state, "work", m.ID, l.root, nil, true); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreReportsTheDirLinkItCreates(t *testing.T) {
	l := newDirLinkFixture(t)
	m := l.create(t)
	must(t, os.Remove(l.skills))
	must(t, os.Mkdir(l.skills, 0o755)) // an empty directory took the link's place
	res, err := Restore(l.state, "work", m.ID, l.root, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	want := "created " + l.word + " " + l.skills + " -> " + m.Links[0].Target
	if out := strings.Join(res.Notes, "\n"); !strings.Contains(out, want) || !strings.Contains(out, "not checked") {
		t.Errorf("notes lack %q:\n%s", want, out)
	}
}

func TestLinkedScanSetsSeeContentWrittenThroughADirLink(t *testing.T) {
	l := newDirLinkFixture(t)
	m := l.create(t)
	if got := m.LinkedScanSets(l.state); len(got) != 0 {
		t.Fatalf("unchanged: %+v", got)
	}
	writeFile(t, filepath.Join(l.shared, "skills", "a", "new.md"), "through the link", 0o644)
	got := m.LinkedScanSets(l.state)
	if len(got) != 1 || len(got[0].Files) != 2 || got[0].Copy == "" || got[0].Path != l.skills {
		t.Fatalf("sets=%+v", got)
	}
}

// Entry and record changed together still end at the allowed roots.
func TestRestoreRejectsADirLinkRecordAndEntryOutsideTheRoots(t *testing.T) {
	l := newDirLinkFixture(t)
	m := l.create(t)
	outside := filepath.Join(filepath.Dir(l.root), "secret")
	tamper(t, l.fixture, m, func(m *Manifest) {
		m.Links[0].Path = outside
		m.Entries[fileEntry(t, m, "skills")].Path = outside
	})
	if _, err := Restore(l.state, "work", m.ID, l.root, nil, false); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err=%v", err)
	}
}

// checkPaths judges the record paths itself, not only through the entries.
func TestCheckPathsJudgesDirLinkRecordPaths(t *testing.T) {
	l := newDirLinkFixture(t)
	m := l.create(t)
	m.Links[0].Path = filepath.Join(filepath.Dir(l.root), "secret")
	if err := m.checkPaths([]string{l.root}); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err=%v", err)
	}
}

// Backups without link records (older ones) and with matching records still
// load and put the link back when something else took its place.
func TestOlderBackupsOfADirLinkStillRestore(t *testing.T) {
	for _, name := range []string{"no records", "matching records"} {
		t.Run(name, func(t *testing.T) {
			l := newDirLinkFixture(t)
			m := l.create(t)
			if name == "no records" {
				raw, err := os.ReadFile(filepath.Join(l.state, "backups", "work", m.ID, "manifest.json"))
				must(t, err)
				var doc map[string]any
				must(t, json.Unmarshal(raw, &doc))
				delete(doc, "links")
				raw, err = json.Marshal(doc)
				must(t, err)
				must(t, os.WriteFile(filepath.Join(l.state, "backups", "work", m.ID, "manifest.json"), raw, 0o600))
			}
			must(t, os.Remove(l.skills))
			must(t, os.Mkdir(l.skills, 0o755)) // an empty directory took the link's place
			if _, err := Restore(l.state, "work", m.ID, l.root, nil, false); err != nil {
				t.Fatal(err)
			}
			if kind := fsutil.LinkKind(l.skills); kind == "" {
				t.Error("the link must be put back")
			}
		})
	}
}
