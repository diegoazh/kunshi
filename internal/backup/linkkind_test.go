package backup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeManifest stores a hand-made manifest the way Create would.
func writeManifest(t *testing.T, state string, m Manifest) {
	t.Helper()
	dir := filepath.Join(state, "backups", m.Profile, m.ID)
	must(t, os.MkdirAll(filepath.Join(dir, "files"), 0o700))
	data, err := json.Marshal(m)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o600))
}

func TestManifestsWithAndWithoutALinkKindLoadAndBadKindsAreRejected(t *testing.T) {
	base := func() Manifest {
		link := filepath.Join(t.TempDir(), "skills")
		return Manifest{Version: 1, ID: "20261216T000000Z", Profile: "p",
			Entries: []Entry{{Path: link, Kind: kindSymlink, Link: "x"}},
			Links:   []LinkRecord{{Path: link, Target: "x", Status: StatusUnavailable, Nested: []NestedLink{{Path: "a", Target: "b"}}}}}
	}
	for name, tc := range map[string]struct {
		edit func(*Manifest)
		want string // "" = loads
	}{
		"older manifest, no kind anywhere": {func(m *Manifest) {}, ""},
		"junction entry and record": {func(m *Manifest) {
			m.Entries[0].Kind = kindJunction
			m.Links[0].Kind = kindJunction
			m.Links[0].Nested[0].Kind = kindJunction
		}, ""},
		"junction entry without a target": {func(m *Manifest) { m.Entries[0].Kind = kindJunction; m.Entries[0].Link = "" }, "junction"},
		"unknown record kind":             {func(m *Manifest) { m.Links[0].Kind = "hardlink" }, "link kind"},
		"unknown nested kind":             {func(m *Manifest) { m.Links[0].Nested[0].Kind = "device" }, "nested link kind"},
		"junction entry with a blob":      {func(m *Manifest) { m.Entries[0].Kind = kindJunction; m.Entries[0].Blob = "0000" }, "must not have a blob"},
	} {
		t.Run(name, func(t *testing.T) {
			state := t.TempDir()
			m := base()
			tc.edit(&m)
			writeManifest(t, state, m)
			_, err := Load(state, "p", m.ID)
			if tc.want == "" && err != nil {
				t.Fatalf("must load: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("err=%v, want it to mention %q", err, tc.want)
			}
		})
	}
}
