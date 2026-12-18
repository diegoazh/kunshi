package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

// tamper rewrites the stored manifest the way an attacker (or a corrupted
// disk) could: restore must not trust anything in it.
func tamper(t *testing.T, f fixture, m *Manifest, edit func(*Manifest)) {
	t.Helper()
	edit(m)
	data, err := json.Marshal(m)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(f.state, "backups", m.Profile, m.ID, "manifest.json"), data, 0o600))
}

func sha(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// untrustedFixture is a backup plus an outside area that no restore may touch.
func untrustedFixture(t *testing.T) (fixture, *Manifest, string) {
	t.Helper()
	f := newFixture(t)
	m, err := Create(f.state, "work", t0, f.targets, "v")
	must(t, err)
	outside := filepath.Join(filepath.Dir(f.root), "outside")
	must(t, os.MkdirAll(outside, 0o755))
	return f, m, outside
}

func assertUntouched(t *testing.T, f fixture, outside string) {
	t.Helper()
	// victim.txt is planted by a test case; it must still be there.
	var extra []string
	ents, _ := os.ReadDir(outside)
	for _, e := range ents {
		if e.Name() != "victim.txt" {
			extra = append(extra, e.Name())
		}
	}
	if len(extra) != 0 {
		t.Errorf("a file appeared outside the allowed roots: %v", extra)
	}
	if v := filepath.Join(outside, "victim.txt"); exists(v) && read(t, v) != "x" {
		t.Error("victim.txt was modified")
	}
	if read(t, filepath.Join(f.root, "CLAUDE.md")) != "claude" {
		// the fixture still holds the original; a rejected restore writes nothing
		t.Error("CLAUDE.md changed")
	}
	for _, p := range []string{filepath.Join(filepath.Dir(f.root), "pwned.txt"), filepath.Join(f.root, "pwned.txt")} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s was written", p)
		}
	}
}

func TestRestoreRejectsEverythingBeforeAnyWriteWhenTheManifestIsUntrusted(t *testing.T) {
	secret := "FAKE-SECRET-123"
	cases := []struct {
		name string
		edit func(f fixture, outside string, m *Manifest)
		want string
	}{
		{"blob traversal with matching hash (PoC)", func(f fixture, outside string, m *Manifest) {
			sf := filepath.Join(filepath.Dir(f.root), "secret.txt")
			must(t, os.WriteFile(sf, []byte(secret), 0o600))
			rel, _ := filepath.Rel(filepath.Join(f.state, "backups", "work", m.ID, "files"), sf)
			i := fileEntry(t, m, "CLAUDE.md")
			m.Entries[i].Blob, m.Entries[i].SHA256 = rel, sha(secret)
			m.Entries[i].Path = f.root + "/link/../pwned.txt"
		}, "blob"},
		{"blob traversal only", func(f fixture, outside string, m *Manifest) {
			sf := filepath.Join(filepath.Dir(f.root), "secret.txt")
			must(t, os.WriteFile(sf, []byte(secret), 0o600))
			rel, _ := filepath.Rel(filepath.Join(f.state, "backups", "work", m.ID, "files"), sf)
			i := fileEntry(t, m, "CLAUDE.md")
			m.Entries[i].Blob, m.Entries[i].SHA256 = rel, sha(secret)
		}, "blob"},
		{"absolute blob", func(f fixture, outside string, m *Manifest) {
			i := fileEntry(t, m, "CLAUDE.md")
			m.Entries[i].Blob = filepath.Join(filepath.Dir(f.root), "secret.txt")
		}, "blob"},
		{"blob with dot segments", func(f fixture, outside string, m *Manifest) {
			m.Entries[fileEntry(t, m, "CLAUDE.md")].Blob = "0000/../0000"
		}, "blob"},
		{"file entry without a blob", func(f fixture, outside string, m *Manifest) {
			m.Entries[fileEntry(t, m, "CLAUDE.md")].Blob = ""
		}, "blob"},
		{"relative path", func(f fixture, outside string, m *Manifest) {
			m.Entries[fileEntry(t, m, "CLAUDE.md")].Path = "CLAUDE.md"
		}, "absolute"},
		{"unclean path with dot dot", func(f fixture, outside string, m *Manifest) {
			m.Entries[fileEntry(t, m, "CLAUDE.md")].Path = f.root + "/skills/../../outside/pwned.txt"
		}, "clean"},
		{"unclean dir", func(f fixture, outside string, m *Manifest) {
			m.Dirs[0] = f.root + "/skills/."
		}, "clean"},
		{"dir outside the roots", func(f fixture, outside string, m *Manifest) {
			m.Dirs = append(m.Dirs, outside)
		}, "outside"},
		{"path through a symlinked parent", func(f fixture, outside string, m *Manifest) {
			testutil.DirLink(t, outside, filepath.Join(f.root, "evil"))
			m.Entries[fileEntry(t, m, "CLAUDE.md")].Path = filepath.Join(f.root, "evil", "pwned.txt")
		}, "outside"},
		{"path through a symlinked parent that does not exist yet", func(f fixture, outside string, m *Manifest) {
			testutil.DirLink(t, outside, filepath.Join(f.root, "evil"))
			m.Entries[fileEntry(t, m, "CLAUDE.md")].Path = filepath.Join(f.root, "evil", "new", "deeper", "pwned.txt")
		}, "outside"},
		{"absent entry through a symlinked parent", func(f fixture, outside string, m *Manifest) {
			must(t, os.WriteFile(filepath.Join(outside, "victim.txt"), []byte("x"), 0o600))
			testutil.DirLink(t, outside, filepath.Join(f.root, "evil"))
			i := fileEntry(t, m, "settings.json")
			m.Entries[i].Path = filepath.Join(f.root, "evil", "victim.txt")
		}, "outside"},
		{"unknown kind", func(f fixture, outside string, m *Manifest) {
			m.Entries[fileEntry(t, m, "CLAUDE.md")].Kind = "device"
		}, "kind"},
		{"empty kind", func(f fixture, outside string, m *Manifest) {
			m.Entries[fileEntry(t, m, "CLAUDE.md")].Kind = ""
		}, "kind"},
		{"blob on an absent entry", func(f fixture, outside string, m *Manifest) {
			m.Entries[fileEntry(t, m, "settings.json")].Blob = "0000"
		}, "blob"},
		{"symlink entry without a target", func(f fixture, outside string, m *Manifest) {
			m.Entries[fileEntry(t, m, "link")].Link = ""
		}, "link"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, m, outside := untrustedFixture(t)
			if tc.name == "symlink entry without a target" && !f.hasLink {
				t.Skip("the fixture has no symlink here: symbolic links need a privilege this account lacks")
			}
			tamper(t, f, m, func(m *Manifest) { tc.edit(f, outside, m) })
			// A valid first entry must not be restored when a later one is bad.
			must(t, os.WriteFile(filepath.Join(f.root, "CLAUDE.md"), []byte("claude"), 0o644))
			_, err := Restore(f.state, "work", m.ID, f.root, nil, true)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), secret) {
				t.Fatalf("err=%v, want it to mention %q", err, tc.want)
			}
			assertUntouched(t, f, outside)
			if tc.name == "absent entry through a symlinked parent" && !exists(filepath.Join(outside, "victim.txt")) {
				t.Error("an outside file was removed through a link")
			}
			if _, err := os.Stat(filepath.Join(f.root, "settings.json")); err == nil {
				t.Error("settings.json must not appear")
			}
		})
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func fileEntry(t *testing.T, m *Manifest, base string) int {
	t.Helper()
	for i, e := range m.Entries {
		if filepath.Base(e.Path) == base {
			return i
		}
	}
	t.Fatalf("no entry %s", base)
	return -1
}

func TestRestoreMasksModesToPermissionBits(t *testing.T) {
	f, m, _ := untrustedFixture(t)
	tamper(t, f, m, func(m *Manifest) {
		m.Entries[fileEntry(t, m, "CLAUDE.md")].Mode = uint32(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) | 0o4755
	})
	must(t, os.WriteFile(filepath.Join(f.root, "CLAUDE.md"), []byte("changed"), 0o644))
	if _, err := Restore(f.state, "work", m.ID, f.root, nil, false); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(f.root, "CLAUDE.md"))
	if want := testutil.Perm(0o755); st.Mode() != want {
		t.Errorf("mode %v (%o), want only permission bits %o", st.Mode(), st.Mode(), want)
	}
}

// An old manifest written by the first release (no later fields) restores.
func TestRestoreAcceptsAnOldValidManifest(t *testing.T) {
	d := t.TempDir()
	state, root := filepath.Join(d, "state"), filepath.Join(d, "root")
	must(t, os.MkdirAll(root, 0o755))
	bdir := filepath.Join(state, "backups", "p", "20261203T190422Z")
	must(t, os.MkdirAll(filepath.Join(bdir, "files"), 0o700))
	must(t, os.WriteFile(filepath.Join(bdir, "files", "0000"), []byte("old text"), 0o600))
	old := map[string]any{
		"version": 1, "id": "20261203T190422Z", "profile": "p", "created": "2026-12-03T19:04:22Z", "gentle_ai_version": "gentle-ai 5.1.0",
		"entries": []map[string]any{
			{"path": filepath.Join(root, "CLAUDE.md"), "kind": "file", "mode": 420, "sha256": sha("old text"), "blob": "0000"},
			{"path": filepath.Join(root, "settings.json"), "kind": "absent"},
		},
		"dirs": []string{filepath.Join(root, "skills")},
	}
	wantRestored := 1
	if probe := filepath.Join(d, "probe"); os.Symlink("x", probe) == nil {
		// The first release also recorded symlinks; Windows accounts without the
		// privilege cannot restore one, so only there the entry is left out.
		old["entries"] = append(old["entries"].([]map[string]any), map[string]any{"path": filepath.Join(root, "l"), "kind": "symlink", "link": "CLAUDE.md"})
		wantRestored = 2
	}
	data, _ := json.Marshal(old)
	must(t, os.WriteFile(filepath.Join(bdir, "manifest.json"), data, 0o600))
	must(t, os.WriteFile(filepath.Join(root, "settings.json"), []byte("{}"), 0o644))
	res, err := Restore(state, "p", "20261203T190422Z", root, nil, false)
	if err != nil || res.Restored != wantRestored || res.Removed != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if read(t, filepath.Join(root, "CLAUDE.md")) != "old text" {
		t.Error("not restored")
	}
}

func TestRestoreAllowsRootsReachedThroughSymlinkedAncestors(t *testing.T) {
	// The temp dir itself may sit behind a link (macOS /var); both sides resolve alike.
	f, m, _ := untrustedFixture(t)
	alias := filepath.Join(t.TempDir(), "alias")
	testutil.DirLink(t, filepath.Dir(f.root), alias)
	must(t, os.WriteFile(filepath.Join(f.root, "CLAUDE.md"), []byte("changed"), 0o644))
	if _, err := Restore(f.state, "work", m.ID, f.root, nil, false); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(f.root, "CLAUDE.md")) != "claude" {
		t.Error("not restored")
	}
}
