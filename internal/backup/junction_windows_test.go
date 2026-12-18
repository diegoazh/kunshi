//go:build windows

package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/link"
)

// A junction is the usual directory link on Windows (no privilege needed), and
// gentle-ai can write through it, so it is handled exactly like a symlink: the
// link is recorded, the linked content is copied for manual recovery, and
// rollback and restore never write through it or delete what it leads to.

type junctionFixture struct {
	fixture
	shared string // the linked content
	skills string // root/skills -> shared/skills
}

func newJunctionFixture(t *testing.T) junctionFixture {
	t.Helper()
	d := t.TempDir()
	f := fixture{state: filepath.Join(d, "state"), root: filepath.Join(d, "root")}
	j := junctionFixture{fixture: f, shared: filepath.Join(d, "dotfiles")}
	must(t, os.MkdirAll(filepath.Join(f.root), 0o755))
	writeFile(t, filepath.Join(f.root, "plain.md"), "plain", 0o644)
	must(t, os.MkdirAll(filepath.Join(j.shared, "skills", "a"), 0o755))
	writeFile(t, filepath.Join(j.shared, "skills", "SENTINEL"), "sentinel", 0o644)
	writeFile(t, filepath.Join(j.shared, "skills", "a", "SKILL.md"), "skill-a", 0o644)
	j.skills = filepath.Join(f.root, "skills")
	if err := link.Dir(filepath.Join(j.shared, "skills"), j.skills); err != nil {
		t.Fatal(err)
	}
	j.targets = []Target{{Path: filepath.Join(f.root, "plain.md")}, {Path: j.skills, Dir: true}}
	return j
}

func (j junctionFixture) create(t *testing.T) *Manifest {
	t.Helper()
	m, err := Create(j.state, "work", t0, j.targets, "v")
	if err != nil {
		t.Fatalf("a junction among the managed paths must never abort the backup: %v", err)
	}
	return m
}

func (j junctionFixture) sentinelsIntact(t *testing.T) {
	t.Helper()
	if read(t, filepath.Join(j.shared, "skills", "SENTINEL")) != "sentinel" || read(t, filepath.Join(j.shared, "skills", "a", "SKILL.md")) != "skill-a" {
		t.Error("the linked content was changed or deleted")
	}
}

func TestJunctionIsRecordedAsAJunctionAndItsContentCopied(t *testing.T) {
	j := newJunctionFixture(t)
	m := j.create(t)
	var e *Entry
	for i := range m.Entries {
		if m.Entries[i].Path == j.skills {
			e = &m.Entries[i]
		}
	}
	if e == nil || e.Kind != kindJunction || e.Link == "" || e.Blob != "" {
		t.Fatalf("entry=%+v", e)
	}
	if len(m.Links) != 1 || m.Links[0].Kind != kindJunction || m.Links[0].Status != StatusCopied || m.Links[0].Copy == "" {
		t.Fatalf("links=%+v", m.Links)
	}
	copyDir := filepath.Join(j.state, "backups", "work", m.ID, "linked", m.Links[0].Copy)
	if read(t, filepath.Join(copyDir, "skills", "SENTINEL")) != "sentinel" || read(t, filepath.Join(copyDir, "skills", "a", "SKILL.md")) != "skill-a" {
		t.Error("the linked content was not copied for manual recovery")
	}
	if got := m.LinkedChanged(); len(got) != 0 {
		t.Errorf("nothing changed yet: %v", got)
	}
	out := strings.Join(m.DescribeLinks(j.state, true), "\n")
	if !strings.Contains(out, "junction "+j.skills+" -> ") || !strings.Contains(out, "never restored automatically") || strings.Contains(out, "CHANGED") {
		t.Errorf("report:\n%s", out)
	}
	j.sentinelsIntact(t)
}

func TestWritesThroughAJunctionAreDetectedAndReported(t *testing.T) {
	j := newJunctionFixture(t)
	m := j.create(t)
	writeFile(t, filepath.Join(j.skills, "a", "SKILL.md"), "written through the junction", 0o644)
	got := m.LinkedChanged()
	if len(got) != 1 || got[0] != j.skills {
		t.Fatalf("LinkedChanged=%v", got)
	}
	if out := strings.Join(m.DescribeLinks(j.state, true), "\n"); !strings.Contains(out, "CHANGED during this run") {
		t.Errorf("report:\n%s", out)
	}
	// Restore never writes the old text back through the junction.
	if _, err := Restore(j.state, "work", m.ID, j.root, nil, true); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(j.shared, "skills", "a", "SKILL.md")) != "written through the junction" {
		t.Error("restore wrote through the junction")
	}
}

func TestNestedJunctionsAreRecordedNotFollowed(t *testing.T) {
	j := newJunctionFixture(t)
	other := filepath.Join(filepath.Dir(j.shared), "other")
	must(t, os.MkdirAll(other, 0o755))
	writeFile(t, filepath.Join(other, "OTHER-SENTINEL"), "other", 0o644)
	must(t, link.Dir(other, filepath.Join(j.shared, "skills", "a", "elsewhere")))
	loop := filepath.Join(j.shared, "skills", "loop")
	must(t, link.Dir(j.shared, loop)) // back to the parent: a cycle if it were followed
	m := j.create(t)
	rec := m.Links[0]
	if len(rec.Nested) != 2 || rec.Nested[0].Kind != kindJunction {
		t.Fatalf("nested=%+v", rec.Nested)
	}
	copyDir := filepath.Join(j.state, "backups", "work", m.ID, "linked", rec.Copy)
	if _, err := os.Stat(filepath.Join(copyDir, "skills", "a", "elsewhere", "OTHER-SENTINEL")); err == nil {
		t.Error("a nested junction was followed")
	}
	if out := strings.Join(m.DescribeLinks(j.state, true), "\n"); !strings.Contains(out, "nested junction") {
		t.Errorf("report:\n%s", out)
	}
	if read(t, filepath.Join(other, "OTHER-SENTINEL")) != "other" {
		t.Error("the nested target changed")
	}
}

func TestABrokenJunctionIsListedAsNotBackedUp(t *testing.T) {
	j := newJunctionFixture(t)
	must(t, os.RemoveAll(filepath.Join(j.shared, "skills")))
	m := j.create(t)
	if len(m.Links) != 1 || m.Links[0].Status != StatusUnavailable {
		t.Fatalf("links=%+v", m.Links)
	}
	if out := strings.Join(m.DescribeLinks(j.state, true), "\n"); !strings.Contains(out, "could not be backed up") {
		t.Errorf("report:\n%s", out)
	}
}

func TestRestoreLeavesAnUnchangedJunctionAlone(t *testing.T) {
	j := newJunctionFixture(t)
	m := j.create(t)
	writeFile(t, filepath.Join(j.root, "plain.md"), "changed", 0o644)
	res, err := Restore(j.state, "work", m.ID, j.root, nil, true)
	if err != nil || res.LinksKept != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if fsutil.LinkKind(j.skills) != fsutil.KindJunction {
		t.Error("the junction was replaced")
	}
	j.sentinelsIntact(t)
	if read(t, filepath.Join(j.root, "plain.md")) != "plain" {
		t.Error("plain file not restored")
	}
}

func TestRestorePutsAJunctionBackWhenItWasRemovedOrRepointed(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, j junctionFixture){
		"removed": func(t *testing.T, j junctionFixture) { must(t, os.Remove(j.skills)) },
		"repointed": func(t *testing.T, j junctionFixture) {
			elsewhere := filepath.Join(filepath.Dir(j.shared), "elsewhere")
			must(t, os.MkdirAll(elsewhere, 0o755))
			writeFile(t, filepath.Join(elsewhere, "ELSE"), "else", 0o644)
			must(t, os.Remove(j.skills))
			must(t, link.Dir(elsewhere, j.skills))
		},
		"replaced by an empty directory": func(t *testing.T, j junctionFixture) {
			must(t, os.Remove(j.skills))
			must(t, os.Mkdir(j.skills, 0o755))
		},
	} {
		t.Run(name, func(t *testing.T) {
			j := newJunctionFixture(t)
			m := j.create(t)
			damage(t, j)
			if _, err := Restore(j.state, "work", m.ID, j.root, nil, true); err != nil {
				t.Fatal(err)
			}
			if fsutil.LinkKind(j.skills) != fsutil.KindJunction {
				t.Fatalf("the junction was not put back")
			}
			want, _ := fsutil.Canonical(filepath.Join(j.shared, "skills"))
			if got, _ := fsutil.Canonical(j.skills); !fsutil.EqualPath(got, want) {
				t.Errorf("junction leads to %s, want %s", got, want)
			}
			j.sentinelsIntact(t)
		})
	}
}

func TestRestoreNeverDeletesANonEmptyDirectoryThatReplacedAJunction(t *testing.T) {
	j := newJunctionFixture(t)
	m := j.create(t)
	must(t, os.Remove(j.skills))
	must(t, os.Mkdir(j.skills, 0o755))
	writeFile(t, filepath.Join(j.skills, "mine.md"), "precious", 0o644)
	res, err := Restore(j.state, "work", m.ID, j.root, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(j.skills, "mine.md")) != "precious" || fsutil.LinkKind(j.skills) != "" {
		t.Error("the directory that took the junction's place was touched")
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "was a junction") {
		t.Errorf("notes=%v", res.Notes)
	}
	j.sentinelsIntact(t)
}

func TestRestoreReportsAJunctionWhoseTargetIsGone(t *testing.T) {
	j := newJunctionFixture(t)
	m := j.create(t)
	must(t, os.Remove(j.skills))
	must(t, os.RemoveAll(filepath.Join(j.shared, "skills")))
	res, err := Restore(j.state, "work", m.ID, j.root, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "no longer exists") {
		t.Errorf("notes=%v", res.Notes)
	}
}

func TestAJunctionThatTookThePlaceOfARegularFileIsRemovedNotFollowed(t *testing.T) {
	j := newJunctionFixture(t)
	m := j.create(t)
	// plain.md was a regular file; a junction (to the shared content) took its place.
	must(t, os.Remove(filepath.Join(j.root, "plain.md")))
	must(t, link.Dir(filepath.Join(j.shared, "skills"), filepath.Join(j.root, "plain.md")))
	if _, err := Restore(j.state, "work", m.ID, j.root, nil, true); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(j.root, "plain.md")) != "plain" || fsutil.LinkKind(filepath.Join(j.root, "plain.md")) != "" {
		t.Error("the file was not put back")
	}
	j.sentinelsIntact(t)
}
