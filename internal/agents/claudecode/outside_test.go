package claudecode

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const seedJSON = `{
  "userID": "SECRET-ID",
  "oauth": {"token": "SECRET-TOKEN"},
  "mcpServers": {"keep": {"command": "k"}, "old": {"command": "o"}, "same": {"command": "s"}}
}
`

type ofx struct{ tmpHome, dest string }

func newOfx(t *testing.T) ofx {
	t.Helper()
	d := t.TempDir()
	f := ofx{tmpHome: filepath.Join(d, "home"), dest: filepath.Join(d, "root", ".claude.json")}
	for _, p := range []string{f.tmpHome, filepath.Dir(f.dest)} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f ofx) put(t *testing.T, p, c string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f ofx) get(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSeedCopiesTheProfileStateIntoTheTempHome(t *testing.T) {
	f := newOfx(t)
	o := &outside{dest: f.dest}
	if err := o.Seed(f.tmpHome); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.tmpHome, ".claude.json")); !os.IsNotExist(err) {
		t.Error("no profile state, nothing to seed")
	}
	f.put(t, f.dest, seedJSON)
	if err := o.Seed(f.tmpHome); err != nil || f.get(t, filepath.Join(f.tmpHome, ".claude.json")) != seedJSON {
		t.Errorf("seed: %v", err)
	}
	// dest/x/y has a regular file as a parent: reading it fails with ENOTDIR,
	// not ErrNotExist. Windows reports that as "path not found", which is
	// indistinguishable from an absent file, so there it is "nothing to seed".
	if err := (&outside{dest: filepath.Join(f.dest, "x", "y")}).Seed(f.tmpHome); err == nil && runtime.GOOS != "windows" {
		t.Error("an unreadable state file must be an error")
	}
}

func TestMergeAppliesOnlyMCPServersAndKeepsTheRestByteForByte(t *testing.T) {
	f := newOfx(t)
	f.put(t, f.dest, seedJSON)
	o := &outside{dest: f.dest}
	if err := o.Seed(f.tmpHome); err != nil {
		t.Fatal(err)
	}
	// gentle-ai reformatted the file: one server changed, one added, one removed.
	f.put(t, filepath.Join(f.tmpHome, ".claude.json"),
		`{"mcpServers":{"same":{"command":"s"},"keep":{"command":"k2"},"context7":{"command":"npx","args":["-y"]}},"oauth":{"token":"SECRET-TOKEN"},"userID":"SECRET-ID"}`)
	desc, _, err := o.Merge(f.tmpHome)
	if err != nil {
		t.Fatal(err)
	}
	if desc != "merged mcpServers (added context7; changed keep; removed old)" {
		t.Errorf("desc=%q", desc)
	}
	out := f.get(t, f.dest)
	if !strings.Contains(out, `"userID": "SECRET-ID"`) || !strings.Contains(out, `"token": "SECRET-TOKEN"`) {
		t.Errorf("the rest of the file must be preserved byte-for-byte:\n%s", out)
	}
	if strings.Contains(out, `"old"`) || !strings.Contains(out, `"context7"`) || !strings.Contains(out, `"k2"`) {
		t.Errorf("mcpServers not merged:\n%s", out)
	}
}

func TestMergeUnchangedAndMissingTempFile(t *testing.T) {
	f := newOfx(t)
	o := &outside{dest: f.dest}
	if desc, _, err := o.Merge(f.tmpHome); err != nil || desc != "mcpServers unchanged" {
		t.Errorf("no temp file: %q %v", desc, err)
	}
	f.put(t, f.dest, seedJSON)
	if err := o.Seed(f.tmpHome); err != nil {
		t.Fatal(err)
	}
	if desc, _, err := o.Merge(f.tmpHome); err != nil || desc != "mcpServers unchanged" {
		t.Errorf("identical copy: %q %v", desc, err)
	}
	if err := os.Remove(filepath.Join(f.tmpHome, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.tmpHome, ".claude.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := o.Merge(f.tmpHome); err == nil {
		t.Error("a directory where the state file should be is an error")
	}
}

func TestMergeCreatesMissingDestinationAndMCPServersKey(t *testing.T) {
	f := newOfx(t)
	o := &outside{dest: f.dest}
	f.put(t, filepath.Join(f.tmpHome, ".claude.json"), `{"mcpServers":{"a":{"command":"x"}}}`)
	if desc, _, err := o.Merge(f.tmpHome); err != nil || desc != "merged mcpServers (added a)" {
		t.Fatalf("%q %v", desc, err)
	}
	if !strings.Contains(f.get(t, f.dest), `"a"`) {
		t.Error("destination must be created")
	}
	// A destination without mcpServers gets the key.
	f.put(t, f.dest, `{"userID": "U"}`)
	if _, _, err := o.Merge(f.tmpHome); err != nil {
		t.Fatal(err)
	}
	if out := f.get(t, f.dest); !strings.Contains(out, `"U"`) || !strings.Contains(out, `"a"`) {
		t.Errorf("out=%s", out)
	}
}

func TestMergeNeverMergesOtherTopLevelKeysNorPrintsValues(t *testing.T) {
	f := newOfx(t)
	f.put(t, f.dest, seedJSON)
	o := &outside{dest: f.dest}
	if err := o.Seed(f.tmpHome); err != nil {
		t.Fatal(err)
	}
	f.put(t, filepath.Join(f.tmpHome, ".claude.json"), `{"userID":"CHANGED-SECRET","extra":1,"mcpServers":{}}`)
	_, notices, err := o.Merge(f.tmpHome)
	if err != nil || len(notices) != 1 || !strings.Contains(notices[0].Text, `"extra", "oauth", "userID"`) || strings.Contains(notices[0].Text, "SECRET") {
		t.Fatalf("notices=%v err=%v", notices, err)
	}
	if got := f.get(t, f.dest); strings.Contains(got, "CHANGED") || strings.Contains(got, "extra") {
		t.Errorf("only mcpServers may be written: %s", got)
	}
}

func TestMergeErrors(t *testing.T) {
	f := newOfx(t)
	f.put(t, f.dest, seedJSON)
	o := &outside{dest: f.dest}
	f.put(t, filepath.Join(f.tmpHome, ".claude.json"), `not json`)
	if _, _, err := o.Merge(f.tmpHome); err == nil || !strings.Contains(err.Error(), "not a valid JSON object") {
		t.Errorf("invalid temp json: %v", err)
	}
	o = &outside{dest: f.dest, seed: []byte("not json")}
	f.put(t, filepath.Join(f.tmpHome, ".claude.json"), `{}`)
	if _, _, err := o.Merge(f.tmpHome); err == nil {
		t.Error("invalid seed")
	}
	f.put(t, f.dest, `{"mcpServers": []}`)
	o = &outside{dest: f.dest}
	f.put(t, filepath.Join(f.tmpHome, ".claude.json"), `{"mcpServers":{"a":{}}}`)
	if _, _, err := o.Merge(f.tmpHome); err == nil || !strings.Contains(err.Error(), "mcpServers is not an object") {
		t.Errorf("array mcpServers: %v", err)
	}
	f.put(t, f.dest, `garbage`)
	if _, _, err := o.Merge(f.tmpHome); err == nil {
		t.Error("garbage destination")
	}
	d := &outside{dest: f.tmpHome} // a directory: reading it fails
	if _, _, err := d.Merge(f.tmpHome); err == nil {
		t.Error("unreadable destination")
	}
}
