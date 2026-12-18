package backup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A link record is data on disk like every other manifest field: Restore (and
// Load) must reject a record that could make the tool read or hash a path it
// has no business with, before anything is read through it.
func TestLoadAndRestoreRejectTamperedLinkRecords(t *testing.T) {
	cases := []struct {
		name string
		edit func(l linkFixture, m *Manifest)
		want string
	}{
		{"record path outside the roots", func(l linkFixture, m *Manifest) {
			m.Links[0].Path = filepath.Join(filepath.Dir(l.root), "secret.txt")
		}, "link record"},
		{"record path is relative", func(l linkFixture, m *Manifest) { m.Links[0].Path = "AGENTS.md" }, "absolute"},
		{"record path is not clean", func(l linkFixture, m *Manifest) {
			m.Links[0].Path = l.root + "/skills/../../secret.txt"
		}, "clean"},
		{"record without a link entry", func(l linkFixture, m *Manifest) {
			m.Links = append(m.Links, LinkRecord{Path: filepath.Join(l.root, "plain.md"), Target: "x", Status: StatusUnavailable})
		}, "link record"},
		{"record of another kind than the entry", func(l linkFixture, m *Manifest) { m.Links[0].Kind = kindJunction }, "link record"},
		{"record with another target than the entry", func(l linkFixture, m *Manifest) { m.Links[0].Target = "/etc" }, "link record"},
		{"the same link recorded twice", func(l linkFixture, m *Manifest) {
			m.Links = append(m.Links, m.Links[0])
		}, "link record"},
		{"a link entry without a record while others have one", func(l linkFixture, m *Manifest) {
			m.Links = m.Links[:1]
		}, "link record"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := newLinkFixture(t)
			m := l.create(t)
			tamper(t, l.fixture, m, func(m *Manifest) { tc.edit(l, m) })
			if _, err := Load(l.state, "work", m.ID); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Load: err=%v, want it to mention %q", err, tc.want)
			}
			res, err := Restore(l.state, "work", m.ID, l.root, nil, true)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Restore: err=%v, want it to mention %q", err, tc.want)
			}
			if len(res.Notes) != 0 {
				t.Errorf("nothing may be reported or read through a rejected record: %v", res.Notes)
			}
		})
	}
}

// Entry and record changed together still end at the allowed roots.
func TestRestoreRejectsALinkRecordAndEntryOutsideTheRoots(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	outside := filepath.Join(filepath.Dir(l.root), "secret.txt")
	tamper(t, l.fixture, m, func(m *Manifest) {
		m.Links[0].Path = outside
		m.Entries[fileEntry(t, m, filepath.Base(l.instr))].Path = outside
	})
	if _, err := Restore(l.state, "work", m.ID, l.root, nil, false); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err=%v", err)
	}
}

// checkPaths judges the record paths itself, not only through the entries.
func TestCheckPathsJudgesLinkRecordPaths(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	m.Links[0].Path = filepath.Join(filepath.Dir(l.root), "secret.txt")
	if err := m.checkPaths([]string{l.root}); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err=%v", err)
	}
}

// Backups taken by master (symlink entries, no link records) and by the
// release before this one (records that match their entries) still load and restore.
func TestOlderBackupsWithAndWithoutLinkRecordsStillRestore(t *testing.T) {
	for _, name := range []string{"master: no records", "0296c17: matching records"} {
		t.Run(name, func(t *testing.T) {
			l := newLinkFixture(t)
			m := l.create(t)
			if strings.HasPrefix(name, "master") {
				tamper(t, l.fixture, m, func(m *Manifest) { m.Links = nil })
				raw, _ := os.ReadFile(filepath.Join(l.state, "backups", "work", m.ID, "manifest.json"))
				var doc map[string]any
				must(t, json.Unmarshal(raw, &doc))
				delete(doc, "links")
				raw, _ = json.Marshal(doc)
				must(t, os.WriteFile(filepath.Join(l.state, "backups", "work", m.ID, "manifest.json"), raw, 0o600))
			}
			must(t, os.Remove(l.instr))
			writeFile(t, l.instr, "replaced by a regular file", 0o644)
			res, err := Restore(l.state, "work", m.ID, l.root, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			if tgt, err := os.Readlink(l.instr); err != nil || tgt != filepath.Join(l.shared, "AGENTS.md") {
				t.Errorf("link not put back: %q %v (%+v)", tgt, err, res)
			}
		})
	}
}

// Restore reports every link it creates, with the target it took from the
// manifest: the target location cannot be judged, so the report says it.
func TestRestoreReportsEachLinkItCreatesWithItsTarget(t *testing.T) {
	l := newLinkFixture(t)
	m := l.create(t)
	must(t, os.Remove(l.instr))
	writeFile(t, l.instr, "now a regular file", 0o644)
	res, err := Restore(l.state, "work", m.ID, l.root, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	out := strings.Join(res.Notes, "\n")
	want := "created symlink " + l.instr + " -> " + filepath.Join(l.shared, "AGENTS.md")
	if !strings.Contains(out, want) || !strings.Contains(out, "not checked") {
		t.Errorf("notes lack %q:\n%s", want, out)
	}
	if strings.Contains(out, "created symlink "+l.skills) {
		t.Errorf("a link that already had the right target was not created:\n%s", out)
	}
}
