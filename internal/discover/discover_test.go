package discover

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	_ "github.com/diegoazh/kunshi/internal/agents/all"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// mk creates dir (and, inside it, one empty file or folder per entry; a
// trailing "/" makes a folder).
func mk(t *testing.T, dir string, entries ...string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		p := filepath.Join(dir, e)
		if e[len(e)-1] == '/' {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.FromSlash(dir)
}

// find is Find without the notes.
func find(home string, getenv func(string) string, existing []config.Profile) []Found {
	got, _ := Find(home, getenv, existing)
	return got
}

func env(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

type brief struct{ Agent, Rel, Name string }

// view reduces a result to agent, root relative to home, and proposed name.
func view(home string, fs []Found) []brief {
	var out []brief
	for _, f := range fs {
		rel, _ := filepath.Rel(home, f.Root)
		out = append(out, brief{f.Agent, filepath.ToSlash(rel), f.Name})
	}
	return out
}

func TestFindsInstallsOfEveryAgentWithTheirSiblings(t *testing.T) {
	home := t.TempDir()
	mk(t, home+"/.claude", "CLAUDE.md")
	mk(t, home+"/.claude-work", "settings.json")
	mk(t, home+"/.codex", "config.toml")
	mk(t, home+"/.codex-lab", "auth.json")
	mk(t, home+"/.config/opencode", "opencode.json")
	mk(t, home+"/.config/opencode-staging", "tui.json")
	got := view(home, find(home, env(), nil))
	want := []brief{
		{"claude-code", ".claude", "claude"},
		{"claude-code", ".claude-work", "claude-work"},
		{"codex", ".codex", "codex"},
		{"codex", ".codex-lab", "codex-lab"},
		{"opencode", ".config/opencode", "opencode"},
		{"opencode", ".config/opencode-staging", "opencode-staging"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestFindSkipsWhatIsNotAnInstall(t *testing.T) {
	home := t.TempDir()
	mk(t, home+"/.claude-nomarker", "notes.txt")                                  // directory without a marker
	mk(t, home+"/.claude-ok", "CLAUDE.md")                                        // control
	mk(t, home+"/.claude-old", "CLAUDE.md")                                       // backup-like
	mk(t, home+"/.claude.bak", "CLAUDE.md")                                       // not a sibling pattern at all
	mk(t, home+"/.claude-x.LEGACY-merged-1", "CLAUDE.md")                         // backup-like token
	mk(t, home+"/.codex-bak", "config.toml")                                      // backup-like
	if err := os.WriteFile(home+"/.codex-file", []byte("x"), 0o644); err != nil { // a file, not a directory
		t.Fatal(err)
	}
	got := view(home, find(home, env(), nil))
	want := []brief{{"claude-code", ".claude-ok", "claude-ok"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestFindUsesTheEnvironmentDirectoriesWhenAbsolute(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	mk(t, other+"/cc", "CLAUDE.md")
	mk(t, other+"/cx", "config.toml")
	xdg := mk(t, other+"/xdg/opencode", "opencode.json")
	mk(t, other+"/xdg/opencode-x", "opencode.json")
	e := env("CLAUDE_CONFIG_DIR", other+"/cc", "CODEX_HOME", other+"/cx", "XDG_CONFIG_HOME", other+"/xdg")
	var roots []string
	for _, f := range find(home, e, nil) {
		roots = append(roots, f.Root)
	}
	for _, w := range []string{other + "/cc", other + "/cx", xdg, other + "/xdg/opencode-x"} {
		if !slices.Contains(roots, filepath.FromSlash(w)) {
			t.Errorf("roots %v lack %s", roots, w)
		}
	}
	rel := env("CLAUDE_CONFIG_DIR", "cc", "CODEX_HOME", "cx", "XDG_CONFIG_HOME", "xdg")
	if got := find(home, rel, nil); len(got) != 0 {
		t.Errorf("relative values are ignored, got %v", got)
	}
}

func TestFindDedupesByCanonicalPath(t *testing.T) {
	home := t.TempDir()
	real := mk(t, home+"/.claude", "CLAUDE.md")
	testutil.DirLink(t, real, home+"/via-link")
	got := find(home, env("CLAUDE_CONFIG_DIR", home+"/via-link"), nil)
	if len(got) != 1 || got[0].Root != real {
		t.Errorf("got %+v, want only %s", got, real)
	}
}

func TestFindMarksConfiguredRootsAndDefaults(t *testing.T) {
	home := t.TempDir()
	mk(t, home+"/.claude", "CLAUDE.md")
	mk(t, home+"/.claude-work", "CLAUDE.md")
	mk(t, home+"/.codex", "config.toml")
	existing := []config.Profile{{Name: "main", Agent: "claude-code", Root: home + "/.claude", Default: true}}
	got := find(home, env(), existing)
	by := map[string]Found{}
	for _, f := range got {
		by[filepath.Base(f.Root)] = f
	}
	if by[".claude"].ConfiguredAs != "main" || by[".claude-work"].ConfiguredAs != "" {
		t.Errorf("configured marks: %+v", got)
	}
	if by[".claude"].Default || by[".claude-work"].Default {
		t.Error("claude-code already has a default profile: nothing new may be proposed as default")
	}
	if !by[".codex"].Default {
		t.Error("the standard codex root is proposed as default when codex has none")
	}
}

func TestFindProposesTheStandardRootAsDefaultOnly(t *testing.T) {
	home := t.TempDir()
	mk(t, home+"/.claude", "CLAUDE.md")
	mk(t, home+"/.claude-work", "CLAUDE.md")
	for _, f := range find(home, env(), nil) {
		if want := filepath.Base(f.Root) == ".claude"; f.Default != want {
			t.Errorf("%s: Default=%v", f.Root, f.Default)
		}
	}
}

func TestFindAvoidsNameCollisions(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	mk(t, home+"/.claude", "CLAUDE.md")
	mk(t, other+"/claude", "CLAUDE.md") // via CLAUDE_CONFIG_DIR: base name "claude" again
	got := find(home, env("CLAUDE_CONFIG_DIR", other+"/claude"), []config.Profile{{Name: "claude-2", Agent: "claude-code", Root: "/elsewhere"}})
	var names []string
	for _, f := range got {
		names = append(names, f.Name)
	}
	if want := []string{"claude", "claude-3"}; !reflect.DeepEqual(names, want) {
		t.Errorf("names=%v want %v", names, want)
	}
}

func TestProposeName(t *testing.T) {
	for _, tc := range []struct {
		root, agent string
		taken       []string
		want        string
	}{
		{"/h/.claude", "claude-code", nil, "claude"},
		{"/h/.claude-work", "claude-code", nil, "claude-work"},
		{"/h/.config/opencode-staging", "opencode", nil, "opencode-staging"},
		{"/data/my config!", "codex", nil, "my-config"},
		{"/data/__x", "codex", nil, "x"},
		{"/data/..", "codex", nil, "codex"},
		{"/h/.claude", "claude-code", []string{"claude", "claude-2"}, "claude-3"},
	} {
		if got := ProposeName(filepath.FromSlash(tc.root), tc.agent, tc.taken); got != tc.want {
			t.Errorf("ProposeName(%s)=%q want %q", tc.root, got, tc.want)
		}
		if !config.ValidName(ProposeName(filepath.FromSlash(tc.root), tc.agent, tc.taken)) {
			t.Errorf("%s: proposal is not a valid name", tc.root)
		}
	}
}

func TestBackupLike(t *testing.T) {
	for name, want := range map[string]bool{
		".claude": false, ".claude-work": false, ".claude-personal": false, "opencode-staging": false,
		".claude.bak": true, ".claude.old": true, ".claude.orig": true, ".claude-backup": true, ".claude-bak": true,
		".claude~": true, ".claude.bak.2026": true, ".claude-old-2": true, ".claude.LEGACY-merged-20260531": true,
		".claude-BACKUP": true, ".claude-bak2": true, ".claude-bakery": false, ".claude-older": false, ".claude-bold": false,
	} {
		if got := backupLike(name); got != want {
			t.Errorf("backupLike(%q)=%v want %v", name, got, want)
		}
	}
}

func TestAnInstallReachedThroughALinkListsTheRealDirectory(t *testing.T) {
	home := t.TempDir()
	real := mk(t, home+"/.claude-work", "settings.json")
	testutil.DirLink(t, real, home+"/.claude-link") // sorts before the real one
	got, notes := Find(home, env(), nil)
	if len(got) != 1 || got[0].Root != real || got[0].Name != "claude-work" || len(notes) != 0 {
		t.Errorf("got %+v notes %v, want only the real %s", got, notes, real)
	}
}

func TestALinkToAnotherPlaceIsProposedAsItsRealDirectory(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	real := mk(t, other+"/store", "CLAUDE.md")
	testutil.DirLink(t, real, home+"/.claude") // even the standard root
	got, notes := Find(home, env(), nil)
	canon, _ := fsutil.Canonical(real)
	if len(got) != 1 || got[0].Root != canon || got[0].Name != "claude" || got[0].Default || len(notes) != 0 {
		t.Errorf("got %+v notes %v; want root %s, not default (sync refuses a default whose root is a link)", got, notes, canon)
	}
}

func TestALinkThatCannotBeAProfileIsSkippedWithTheReason(t *testing.T) {
	home, other := t.TempDir(), t.TempDir()
	mk(t, other+"/plain", "notes.txt")
	testutil.DirLink(t, other+"/plain", home+"/.claude-nomarker")
	mk(t, other+"/old", "CLAUDE.md")
	testutil.DirLink(t, other+"/old", home+"/.claude-moved")
	testutil.DirLink(t, other+"/missing", home+"/.claude-broken")
	if err := os.WriteFile(other+"/file", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.DirLink(t, other+"/file", home+"/.claude-file")
	got, notes := Find(home, env(), nil)
	if len(got) != 0 {
		t.Errorf("got %+v", got)
	}
	all := strings.Join(notes, "\n")
	for _, want := range []string{
		".claude-nomarker: it is a symlink to", "does not look like an agent install",
		".claude-moved: it is a symlink to", "looks like a backup copy",
		".claude-broken: it is a symlink to", "profile root", "is not a directory",
		".claude-file: it is a symlink to",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("notes lack %q:\n%s", want, all)
		}
	}
}

func TestInstallProblemNamesEachReasonWithItsText(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	mk(t, dir+"/old.bak", "CLAUDE.md")
	mk(t, dir+"/empty")
	mk(t, dir+"/ok", "CLAUDE.md")
	for path, want := range map[string]struct {
		p    problem
		text string
	}{
		file:             {notDirectory, "not a directory"},
		dir + "/missing": {notDirectory, "not a directory"},
		dir + "/old.bak": {backupCopy, "looks like a backup copy"},
		dir + "/empty":   {noMarker, "does not look like an agent install"},
		dir + "/ok":      {isInstall, ""},
	} {
		if got := installProblem(path, []string{"CLAUDE.md"}); got != want.p || got.String() != want.text {
			t.Errorf("%s: got %d %q; want %d %q", path, got, got.String(), want.p, want.text)
		}
	}
}

func TestAnUnreadableLinkIsNotedWithoutAnEmptyTarget(t *testing.T) {
	// Not a link at all, as when it vanished or changed after the walk: there is
	// no target text to show, and the note must not pretend there is.
	gone := filepath.Join(t.TempDir(), "gone")
	real, note := resolveLink(gone, []string{"CLAUDE.md"})
	if real != "" || !strings.Contains(note, gone) || strings.Contains(note, "symlink to ,") || strings.Contains(note, "root  ") {
		t.Errorf("real=%q note=%q", real, note)
	}
}
