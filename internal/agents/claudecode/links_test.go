package claudecode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// linkTo replaces path by a symlink to a file with the given content kept in
// a "dotfiles" directory and returns that real file.
func linkTo(t *testing.T, path, content string) string {
	t.Helper()
	real := filepath.Join(t.TempDir(), "dotfiles", filepath.Base(path))
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path)
	if err := os.Symlink(real, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return real
}

func stillLinkTo(t *testing.T, path, real string) {
	t.Helper()
	if tgt, err := os.Readlink(path); err != nil || tgt != real {
		t.Errorf("%s must stay a link to %s: %q %v", path, real, tgt, err)
	}
}

func TestOutputStyleSkipsALinkedSettingsFile(t *testing.T) {
	x := newRfx(t, "output_style: Concise")
	real := linkTo(t, x.settings, `{"a":1}`)
	out, err := x.rules.After(x.ctx(""))
	if err != nil {
		t.Fatal(err)
	}
	if l := strings.Join(out.Lines, "\n"); !strings.Contains(l, "output_style: skipped, settings.json is a symlink to "+real) {
		t.Errorf("lines: %v", out.Lines)
	}
	stillLinkTo(t, x.settings, real)
	if x.read(real) != `{"a":1}` {
		t.Error("the shared file must not be written")
	}
}

func TestMCPGuardSkipsALinkedStateFile(t *testing.T) {
	x := newRfx(t, "drop_mcp_duplicated_by_plugins: true")
	x.write(x.settings, settingsWithPlugin)
	real := linkTo(t, x.claudeJSON, stateWithEngram)
	out, err := x.rules.After(x.ctx(""))
	if err != nil {
		t.Fatal(err)
	}
	if l := strings.Join(out.Lines, "\n"); !strings.Contains(l, "mcp_guard: skipped, .claude.json is a symlink to "+real) || !strings.Contains(l, "engram") {
		t.Errorf("lines: %v", out.Lines)
	}
	stillLinkTo(t, x.claudeJSON, real)
	if x.read(real) != stateWithEngram {
		t.Error("the shared file must not be written")
	}
}

func TestNativeReviewSkipsALinkedTarget(t *testing.T) {
	x := newRfx(t, "")
	real := linkTo(t, x.target, "mine\n")
	unf := mustRead(t, "testdata/CLAUDE.unfiltered.md")
	out, err := x.rules.Before(x.ctx(unf))
	if err != nil {
		t.Fatal(err)
	}
	if l := strings.Join(out.Lines, "\n"); !strings.Contains(l, "native_review: skipped, native-review.md is a symlink to "+real) {
		t.Errorf("lines: %v", out.Lines)
	}
	stillLinkTo(t, x.target, real)
	if x.read(real) != "mine\n" {
		t.Error("the shared file must not be written")
	}
}

func TestMergeDoesNotReplaceALinkedStateFile(t *testing.T) {
	f := newOfx(t)
	real := linkTo(t, f.dest, seedJSON)
	o := &outside{dest: f.dest}
	if err := o.Seed(f.tmpHome); err != nil {
		t.Fatal(err)
	}
	f.put(t, filepath.Join(f.tmpHome, ".claude.json"), `{"mcpServers":{"new":{"command":"n"}},"oauth":{"token":"SECRET-TOKEN"},"userID":"SECRET-ID"}`)
	desc, _, err := o.Merge(f.tmpHome)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(desc, "NOT merged") || !strings.Contains(desc, real) || strings.Contains(desc, "SECRET") {
		t.Errorf("desc=%q", desc)
	}
	stillLinkTo(t, f.dest, real)
	if f.get(t, real) != seedJSON {
		t.Error("the shared file must not be written")
	}
}

func TestNativeReviewReportsAStateDirectoryItCannotCreate(t *testing.T) {
	x := newRfx(t, "")
	if err := os.RemoveAll(x.state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x.state, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := x.rules.Before(x.ctx(mustRead(t, "testdata/CLAUDE.unfiltered.md"))); err == nil {
		t.Error("the snapshot cannot be stored below a regular file; that must be an error")
	}
}

// A linked .claude.json is not written, and the message says which servers the
// run added, changed and removed so they can be merged by hand: names only,
// never the values.
func TestMergeNamesTheServersItDidNotMergeIntoALinkedStateFile(t *testing.T) {
	f := newOfx(t)
	real := linkTo(t, f.dest, seedJSON)
	o := &outside{dest: f.dest}
	if err := o.Seed(f.tmpHome); err != nil {
		t.Fatal(err)
	}
	f.put(t, filepath.Join(f.tmpHome, ".claude.json"), `{"userID":"SECRET-ID","oauth":{"token":"SECRET-TOKEN"},"mcpServers":{"keep":{"command":"SECRET-CMD-CHANGED"},"same":{"command":"s"},"fresh":{"command":"SECRET-CMD-NEW"}}}`)
	desc, _, err := o.Merge(f.tmpHome)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"NOT merged", real, "added fresh", "changed keep", "removed old"} {
		if !strings.Contains(desc, want) {
			t.Errorf("message lacks %q: %q", want, desc)
		}
	}
	if strings.Contains(desc, "SECRET") || strings.Contains(desc, "same") {
		t.Errorf("only names of what changed, never values: %q", desc)
	}
}
