package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fakega"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/runlock"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// install makes a fake agent install under the fake HOME.
func (x *fx) install(rel, marker string) string {
	x.t.Helper()
	d := filepath.Join(x.home, filepath.FromSlash(rel))
	if err := os.MkdirAll(d, 0o755); err != nil {
		x.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, marker), nil, 0o644); err != nil {
		x.t.Fatal(err)
	}
	return d
}

func (x *fx) read(p string) string {
	x.t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		x.t.Fatal(err)
	}
	return string(b)
}

func (x *fx) load(p string) *config.Config {
	x.t.Helper()
	c, err := config.Load(p, x.home)
	if err != nil {
		x.t.Fatal(err)
	}
	return c
}

// newCfg is a config path that does not exist yet, in a directory that does not either.
func (x *fx) newCfg() string { return filepath.Join(x.dir, "fresh", "kunshi", "config.yaml") }

func names(c *config.Config) []string {
	var n []string
	for _, p := range c.Profiles {
		n = append(n, p.Name)
	}
	return n
}

func eq(a []string, b ...string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

func has(t *testing.T, what, s string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, s)
		}
	}
}

func TestInitYesWritesAPrivateConfigWithEveryInstall(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.install(".codex", "config.toml")
	x.install(".claude-old", "settings.json") // a backup-like copy is never offered
	cfg := x.newCfg()
	code, out, errOut := x.run("init", "--yes", "--gentle-ai", x.ga(), "--config", cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	c := x.load(cfg)
	if !eq(names(c), "claude", "claude-work", "codex") || !c.Profiles[0].Default || c.Profiles[1].Default || !c.Profiles[2].Default {
		t.Errorf("profiles=%+v", c.Profiles)
	}
	raw := x.read(cfg)
	has(t, "config", raw, "https://diegoazh.github.io/kunshi/configuration", "root: ~/.claude\n", "root: ~/.claude-work\n", "root: ~/.codex\n")
	has(t, "stdout", out, cfg, "kunshi sync --dry-run")
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(cfg); st.Mode().Perm() != 0o600 {
			t.Errorf("file mode %v", st.Mode())
		}
		if st, _ := os.Stat(filepath.Dir(cfg)); st.Mode().Perm() != 0o700 {
			t.Errorf("dir mode %v", st.Mode())
		}
	}
}

func TestInitNeverOverwritesAnExistingConfig(t *testing.T) {
	x := newFx(t)
	before := x.read(x.cfg)
	code, _, errOut := x.run("init", "--yes", "--gentle-ai", x.ga(), "--config", x.cfg)
	if code != ExitError {
		t.Errorf("code=%d", code)
	}
	has(t, "stderr", errOut, "already exists", "kunshi profile discover")
	if x.read(x.cfg) != before {
		t.Error("the config changed")
	}
}

func TestInitFindsGentleAIInPathOrNeedsTheFlag(t *testing.T) {
	x := newFx(t)
	cfg := x.newCfg()
	if code, _, errOut := x.run("init", "--yes", "--config", cfg); code != ExitError || !strings.Contains(errOut, "--gentle-ai") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	if _, err := os.Stat(filepath.Dir(cfg)); !os.IsNotExist(err) {
		t.Error("nothing is created when gentle-ai is unknown")
	}
	x.onPath = filepath.Join(x.dir, "bin", "gentle-ai")
	if code, _, errOut := x.run("init", "--yes", "--config", cfg); code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if got := x.load(cfg).GentleAI; got != x.onPath {
		t.Errorf("gentle_ai=%q", got)
	}
}

func TestInitStoresARelativeGentleAIFlagAsAbsolute(t *testing.T) {
	x := newFx(t)
	t.Chdir(x.dir)
	cfg := x.newCfg()
	if code, _, errOut := x.run("init", "--yes", "--gentle-ai", "bin/"+gaName, "--config", cfg); code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if got := x.load(cfg).GentleAI; !filepath.IsAbs(got) || filepath.Base(got) != gaName {
		t.Errorf("gentle_ai=%q", got)
	}
}

func TestInitExpandsTildeInTheGentleAIFlag(t *testing.T) {
	x := newFx(t)
	fakega.Install(t, filepath.Join(x.home, "bin"))
	cfg := x.newCfg()
	if code, _, errOut := x.run("init", "--yes", "--gentle-ai", "~/bin/"+gaName, "--config", cfg); code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if got := x.load(cfg).GentleAI; got != filepath.Join(x.home, "bin", gaName) {
		t.Errorf("gentle_ai=%q", got)
	}
}

func TestInitAsksPerInstallOnATerminal(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.install(".codex", "config.toml")
	x.tty = true
	// claude: yes, keep name; claude-work: yes, bad names first; codex: no.
	x.stdin = "y\n\n" + "\nmy work\nclaude\nwork\n" + "n\n"
	cfg := x.newCfg()
	code, out, errOut := x.run("init", "--gentle-ai", x.ga(), "--config", cfg)
	if code != ExitOK {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	has(t, "stdout", out,
		"Add ~/.claude (claude-code) as claude? [Y/n] ", "Name [claude]: ",
		"Add ~/.claude-work (claude-code) as claude-work? [Y/n] ", "Name [claude-work]: ",
		"Add ~/.codex (codex) as codex? [Y/n] ")
	if strings.Count(out, "Name [claude-work]: ") != 3 {
		t.Errorf("an invalid or taken name is asked again (3 questions):\n%s", out)
	}
	has(t, "stdout", out, `invalid name "my work"`, `name "claude" is already taken`)
	if c := x.load(cfg); !eq(names(c), "claude", "work") {
		t.Errorf("profiles=%v", names(c))
	}
}

func TestInitNeedsYesWithoutATerminal(t *testing.T) {
	x := newFx(t)
	cfg := x.newCfg()
	code, out, errOut := x.run("init", "--gentle-ai", x.ga(), "--config", cfg)
	if code != ExitError {
		t.Errorf("code=%d", code)
	}
	has(t, "stdout", out, "~/.claude", "claude-code")
	has(t, "stderr", errOut, "--yes", "terminal")
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Error("nothing is written without confirmation")
	}
}

func TestInitWritesAnEmptyConfigWhenNothingIsFound(t *testing.T) {
	x := newFx(t)
	if err := os.RemoveAll(x.home); err != nil {
		t.Fatal(err)
	}
	cfg := x.newCfg()
	code, out, errOut := x.run("init", "--gentle-ai", x.ga(), "--config", cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "stdout", out, "no agent installs found", "kunshi profile add")
	if c := x.load(cfg); len(c.Profiles) != 0 {
		t.Errorf("profiles=%v", c.Profiles)
	}
}

func TestInitWritesNothingWhenTheInputEnds(t *testing.T) {
	x := newFx(t)
	x.tty, x.stdin = true, "" // end of input at the first question
	cfg := x.newCfg()
	code, _, errOut := x.run("init", "--gentle-ai", x.ga(), "--config", cfg)
	if code != ExitError || !strings.Contains(errOut, "input ended") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Error("nothing is written")
	}
}

func TestInitYesDoesNotReadInput(t *testing.T) {
	x := newFx(t)
	x.tty, x.stdin = true, "n\nn\nn\n"
	cfg := x.newCfg()
	if code, out, _ := x.run("init", "--yes", "--gentle-ai", x.ga(), "--config", cfg); code != ExitOK || strings.Contains(out, "[Y/n]") {
		t.Errorf("code=%d out=%s", code, out)
	}
	if c := x.load(cfg); !eq(names(c), "claude") {
		t.Errorf("profiles=%v", names(c))
	}
}

func TestInitReportsAnUnwritableConfigLocation(t *testing.T) {
	x := newFx(t)
	if err := os.WriteFile(filepath.Join(x.dir, "afile"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := x.run("init", "--yes", "--gentle-ai", x.ga(), "--config", filepath.Join(x.dir, "afile", "config.yaml"))
	if code != ExitError || !strings.HasPrefix(errOut, "init: ") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
}

func TestDiscoverNeedsAConfig(t *testing.T) {
	x := newFx(t)
	code, _, errOut := x.run("profile", "discover", "--yes", "--config", x.newCfg())
	if code != ExitError {
		t.Errorf("code=%d", code)
	}
	has(t, "stderr", errOut, "kunshi init")
}

func TestDiscoverListsAndAddsOnlyNewInstalls(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.install(".codex", "config.toml")
	before := x.read(x.cfg)
	code, out, errOut := x.run("profile", "discover", "--yes", "--config", x.cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "stdout", out, "~/.claude (claude-code): already configured as personal", "~/.claude-work (claude-code): new", "added claude-work")
	c := x.load(x.cfg)
	if !eq(names(c), "personal", "claude-work", "codex") {
		t.Fatalf("profiles=%v", names(c))
	}
	if c.Profiles[1].Default || !c.Profiles[2].Default {
		t.Errorf("only codex gets a default: %+v", c.Profiles)
	}
	if raw := x.read(x.cfg); !strings.HasPrefix(raw, "gentle_ai: ") || !strings.Contains(raw, "  - name: personal\n") || !strings.Contains(raw, "keep_blocks: [core]") || len(raw) <= len(before) {
		t.Errorf("the existing profile must be kept, new ones appended:\n%s", raw)
	}
}

func TestDiscoverWithNothingNewChangesNothing(t *testing.T) {
	x := newFx(t)
	before := x.read(x.cfg)
	code, out, _ := x.run("profile", "discover", "--config", x.cfg) // not a terminal, no --yes: nothing to ask
	if code != ExitOK {
		t.Errorf("code=%d", code)
	}
	has(t, "stdout", out, "already configured as personal", "nothing new")
	if x.read(x.cfg) != before {
		t.Error("the config changed")
	}
}

func TestDiscoverNeedsYesWithoutATerminal(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	before := x.read(x.cfg)
	code, out, errOut := x.run("profile", "discover", "--config", x.cfg)
	if code != ExitError {
		t.Errorf("code=%d", code)
	}
	has(t, "stdout", out, "~/.claude-work (claude-code): new")
	has(t, "stderr", errOut, "--yes", "kunshi profile add")
	if x.read(x.cfg) != before {
		t.Error("nothing is written without confirmation")
	}
}

func TestDiscoverAsksAndRefusesTakenNames(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.install(".claude-play", "settings.json")
	x.tty = true
	// claude-play comes first (sorted); take the name "personal" then a free one; decline the other.
	x.stdin = "y\npersonal\nplay\nn\n"
	code, out, errOut := x.run("profile", "discover", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d err=%q out=%s", code, errOut, out)
	}
	has(t, "stdout", out, `name "personal" is already taken`)
	if c := x.load(x.cfg); !eq(names(c), "personal", "play") {
		t.Errorf("profiles=%v", names(c))
	}
}

func TestDiscoverReAsksAnUnclearAnswer(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.tty, x.stdin = true, "maybe\nYES\n\n"
	if code, out, _ := x.run("profile", "discover", "--config", x.cfg); code != ExitOK || !strings.Contains(out, "please answer y or n") {
		t.Errorf("code=%d out=%s", code, out)
	}
	if c := x.load(x.cfg); !eq(names(c), "personal", "claude-work") {
		t.Errorf("profiles=%v", names(c))
	}
}

func TestDiscoverReportsAConfigItCannotEdit(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	bad := filepath.Join(x.dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("gentle_ai: relative\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := x.run("profile", "discover", "--yes", "--config", bad); code != ExitError || !strings.Contains(errOut, "config:") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
}

func TestProfileAddWritesTheProfileInHomeForm(t *testing.T) {
	x := newFx(t)
	root := filepath.Join(x.home, ".claude-work")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := x.run("profile", "add", "work", "--root", root, "--config", x.cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "stdout", out, "added work (claude-code) ~/.claude-work")
	has(t, "config", x.read(x.cfg), "name: work\n    agent: claude-code\n    root: ~/.claude-work\n")
	c := x.load(x.cfg)
	if c.Profiles[1].Agent != "claude-code" || c.Profiles[1].Default {
		t.Errorf("%+v", c.Profiles[1])
	}
}

func TestProfileAddTakesFlagsBeforeTheName(t *testing.T) {
	x := newFx(t)
	root := filepath.Join(x.home, ".codex")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := x.run("profile", "add", "--root", root, "--agent", "codex", "--default", "main-codex", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if p := x.load(x.cfg).Profiles[1]; p.Name != "main-codex" || p.Agent != "codex" || !p.Default {
		t.Errorf("%+v", p)
	}
}

func TestProfileAddWarnsAboutAMissingRootButAddsIt(t *testing.T) {
	x := newFx(t)
	root := filepath.Join(x.home, ".claude-later")
	code, _, errOut := x.run("profile", "add", "later", "--root", root, "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "stderr", errOut, "warning:", "does not exist")
	if c := x.load(x.cfg); !eq(names(c), "personal", "later") {
		t.Errorf("profiles=%v", names(c))
	}
	file := filepath.Join(x.home, "afile")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := x.run("profile", "add", "odd", "--root", file, "--config", x.cfg); code != ExitOK || !strings.Contains(errOut, "not a directory") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
}

func TestProfileAddRefusesBadInput(t *testing.T) {
	x := newFx(t)
	before := x.read(x.cfg)
	home := x.home
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no name":          {[]string{"--root", home + "/r"}, "NAME"},
		"two names":        {[]string{"a", "b", "--root", home + "/r"}, "unexpected argument"},
		"no root":          {[]string{"a"}, "--root"},
		"bad name":         {[]string{"a b", "--root", home + "/r"}, "invalid profile name"},
		"duplicate name":   {[]string{"personal", "--root", home + "/r"}, "duplicate profile name"},
		"relative root":    {[]string{"a", "--root", "rel/dir"}, "must be absolute"},
		"unknown agent":    {[]string{"a", "--agent", "gamma", "--root", home + "/r"}, `unknown agent "gamma"`},
		"root in use":      {[]string{"a", "--root", home + "/.claude"}, `already used by profile "personal"`},
		"default off root": {[]string{"a", "--agent", "codex", "--default", "--root", home + "/other"}, "default codex profile root must be " + filepath.Join(home, ".codex")},
		"second default":   {[]string{"a", "--default", "--root", home + "/.claude-x"}, "more than one default profile for agent claude-code"},
		"unknown flag":     {[]string{"a", "--nope"}, "flag provided but not defined"},
	} {
		code, out, errOut := x.run(append([]string{"profile", "add"}, append(tc.args, "--config", x.cfg)...)...)
		if code != ExitError || out != "" || !strings.Contains(errOut, tc.want) {
			t.Errorf("%s: code=%d out=%q err=%q", name, code, out, errOut)
		}
		if x.read(x.cfg) != before {
			t.Errorf("%s: the config changed", name)
		}
	}
}

func TestProfileAddNeedsAConfig(t *testing.T) {
	x := newFx(t)
	code, _, errOut := x.run("profile", "add", "a", "--root", x.home+"/r", "--config", x.newCfg())
	if code != ExitError || !strings.Contains(errOut, "kunshi init") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
}

func TestProfileListPrintsAColumnTable(t *testing.T) {
	x := newFx(t)
	if code, _, _ := x.run("profile", "add", "work", "--root", x.home+"/.claude-work", "--config", x.cfg); code != ExitOK {
		t.Fatal(code)
	}
	code, out, _ := x.run("profile", "list", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d", code)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("out=%q", out)
	}
	for i, want := range [][]string{{"NAME", "AGENT", "ROOT", "DEFAULT"}, {"personal", "claude-code", "~/.claude", "yes"}, {"work", "claude-code", "~/.claude-work", "-"}} {
		if got := strings.Fields(lines[i]); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("line %d: %v want %v", i, got, want)
		}
	}
}

func TestProfileListWithoutProfilesSuggestsHowToAddOne(t *testing.T) {
	x := newFx(t)
	if code, _, _ := x.run("profile", "remove", "personal", "--config", x.cfg); code != ExitOK {
		t.Fatal(code)
	}
	code, out, _ := x.run("profile", "list", "--config", x.cfg)
	if code != ExitOK {
		t.Errorf("code=%d", code)
	}
	has(t, "stdout", out, "no profiles configured", "kunshi profile discover", "kunshi profile add")
}

func TestProfileRemoveChangesTheConfigOnly(t *testing.T) {
	x := newFx(t)
	root := x.home + "/.claude"
	state := x.dir + "/state/backups/personal"
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := x.run("profile", "remove", "personal", "--config", x.cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "stdout", out, "removed profile personal", "backups stay", x.dir+"/state")
	if c := x.load(x.cfg); len(c.Profiles) != 0 {
		t.Errorf("profiles=%v", c.Profiles)
	}
	if x.md() != "old\n" {
		t.Error("the profile's folder was touched")
	}
	if _, err := os.Stat(state); err != nil {
		t.Error("the state directory was touched")
	}
	_ = root
}

func TestProfileRemoveRefusesAnUnknownNameOrMissingArgument(t *testing.T) {
	x := newFx(t)
	before := x.read(x.cfg)
	for _, args := range [][]string{{"ghost"}, {}, {"a", "b"}} {
		code, _, errOut := x.run(append([]string{"profile", "remove"}, append(args, "--config", x.cfg)...)...)
		if code != ExitError || errOut == "" {
			t.Errorf("%v: code=%d err=%q", args, code, errOut)
		}
	}
	if _, _, errOut := x.run("profile", "remove", "ghost", "--config", x.cfg); !strings.Contains(errOut, `unknown profile "ghost"`) {
		t.Errorf("err=%q", errOut)
	}
	if x.read(x.cfg) != before {
		t.Error("the config changed")
	}
}

func TestProfileActionsAndHelp(t *testing.T) {
	x := newFx(t)
	for _, args := range [][]string{{"profile"}, {"profile", "bogus"}} {
		code, _, errOut := x.run(args...)
		if code != ExitError {
			t.Errorf("%v: code=%d", args, code)
		}
		has(t, "stderr", errOut, "discover", "add", "list", "remove")
	}
	for _, args := range [][]string{{"profile", "-h"}, {"profile", "help"}} {
		if code, out, _ := x.run(args...); code != ExitOK {
			t.Errorf("%v: code=%d", args, code)
		} else {
			has(t, "stdout", out, "discover", "add", "list", "remove")
		}
	}
	for args, want := range map[string]string{
		"init":             "-gentle-ai",
		"profile discover": "-yes",
		"profile add":      "-root",
		"profile list":     "-config",
		"profile remove":   "-config",
	} {
		code, out, _ := x.run(append(strings.Fields(args), "-h")...)
		if code != ExitOK || !strings.Contains(out, "usage of "+args+":") || !strings.Contains(out, want) {
			t.Errorf("%s -h: code=%d out=%q", args, code, out)
		}
	}
	if code, out, _ := x.run("profile", "add", "-h"); code != ExitOK {
		t.Error(code)
	} else {
		has(t, "profile add -h", out, "claude-code, codex, opencode", "-agent", "-default")
	}
	if code, _, errOut := x.run("profile", "list", "extra", "--config", x.cfg); code != ExitError || !strings.Contains(errOut, "unexpected argument") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
}

func TestUsageListsTheProfileCommands(t *testing.T) {
	x := newFx(t)
	code, out, _ := x.run("help")
	if code != ExitOK {
		t.Fatal(code)
	}
	has(t, "usage", out,
		"kunshi init [--gentle-ai PATH] [--yes] [--config PATH]",
		"kunshi profile discover [--yes] [--config PATH]",
		"kunshi profile add NAME --root PATH [--agent AGENT] [--default] [--config PATH]",
		"kunshi profile list [--config PATH]",
		"kunshi profile remove NAME [--config PATH]")
}

func TestInitAndDiscoverRootsStayAbsoluteOnEveryOS(t *testing.T) {
	x := newFx(t)
	cfg := x.newCfg()
	if code, _, errOut := x.run("init", "--yes", "--gentle-ai", x.ga(), "--config", cfg); code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	c := x.load(cfg)
	if want := testutil.Slash(filepath.Join(x.home, ".claude")); testutil.Slash(c.Profiles[0].Root) != want {
		t.Errorf("root=%q", c.Profiles[0].Root)
	}
}

func TestIsTerminalTellsATerminalFromOtherDevicesPipesAndFiles(t *testing.T) {
	dev, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	if isTerminal(dev) {
		t.Error("the null device is a character device but not a terminal: init </dev/null must not prompt")
	}
	if tty, err := os.Open(ttyPath); err == nil {
		defer tty.Close()
		if !isTerminal(tty) {
			t.Error("a real terminal is a terminal")
		}
	} else {
		t.Logf("no controlling terminal here (%v): the positive case is not exercised", err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if isTerminal(r) {
		t.Error("a pipe is not a terminal")
	}
	f, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Error("a file is not a terminal")
	}
	f.Close()
	if isTerminal(f) {
		t.Error("a closed file is not a terminal")
	}
}

func TestDefaultRuntimeWiresTheProcessStreams(t *testing.T) {
	rt, err := DefaultRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if rt.Stdin != os.Stdin || rt.StdinIsTerminal == nil || rt.LookPath == nil {
		t.Errorf("%+v", rt)
	}
	rt.StdinIsTerminal() // must not panic, whatever the test runner's stdin is
}

func TestResolveGentleAIUsesExecLookPathByDefault(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := resolveGentleAI(Runtime{}, ""); err == nil || !strings.Contains(err.Error(), "--gentle-ai") {
		t.Errorf("err=%v", err)
	}
}

func TestProfileCommandsRejectStrayArguments(t *testing.T) {
	x := newFx(t)
	for _, args := range [][]string{{"init", "extra"}, {"profile", "discover", "extra"}} {
		if code, _, errOut := x.run(append(args, "--config", x.cfg)...); code != ExitError || !strings.Contains(errOut, `unexpected argument "extra"`) {
			t.Errorf("%v: code=%d err=%q", args, code, errOut)
		}
	}
}

func TestRemoveAndListPointToInitWhenThereIsNoConfig(t *testing.T) {
	x := newFx(t)
	for _, args := range [][]string{{"profile", "remove", "a"}, {"profile", "list"}} {
		code, _, errOut := x.run(append(args, "--config", x.newCfg())...)
		if code != ExitError || !strings.Contains(errOut, "kunshi init") {
			t.Errorf("%v: code=%d err=%q", args, code, errOut)
		}
	}
}

func TestDiscoverProposesAFreshNameWhenTheUserTookIt(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.install(".claude-play", "settings.json")
	x.tty = true
	x.stdin = "y\nclaude-work\ny\n\n" // play is asked first and renamed to the name proposed for work
	code, out, errOut := x.run("profile", "discover", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "stdout", out, "~/.claude-work (claude-code) as claude-work-2? [Y/n]")
	if c := x.load(x.cfg); !eq(names(c), "personal", "claude-work", "claude-work-2") {
		t.Errorf("profiles=%v", names(c))
	}
}

func TestInputEndingAtTheNameQuestionWritesNothing(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.tty, x.stdin = true, "y\n"
	before := x.read(x.cfg)
	if code, _, errOut := x.run("profile", "discover", "--config", x.cfg); code != ExitError || !strings.Contains(errOut, "input ended") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	if x.read(x.cfg) != before {
		t.Error("the config changed")
	}
}

func TestAnAnswerWithoutFinalNewlineIsStillAnAnswer(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.tty, x.stdin = true, "y\nbench"
	if code, _, errOut := x.run("profile", "discover", "--config", x.cfg); code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if c := x.load(x.cfg); !eq(names(c), "personal", "bench") {
		t.Errorf("profiles=%v", names(c))
	}
}

func TestFailedWritesAreReportedAndLeaveTheConfigAlone(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory this user cannot write to")
	}
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	ro := filepath.Join(x.dir, "ro")
	if err := os.MkdirAll(ro, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(ro, "config.yaml")
	if err := os.WriteFile(cfg, []byte(x.read(x.cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(ro, 0o755)
	if code, _, errOut := x.run("profile", "discover", "--yes", "--config", cfg); code != ExitError || !strings.HasPrefix(errOut, "profile discover: ") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	if code, _, errOut := x.run("init", "--yes", "--gentle-ai", x.ga(), "--config", filepath.Join(ro, "new", "config.yaml")); code != ExitError || !strings.HasPrefix(errOut, "init: ") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
}

func TestDiscoverSaysWhyALinkWasSkippedAndAddsLinksAsRealDirectories(t *testing.T) {
	x := newFx(t)
	real := x.install(".claude-work", "settings.json")
	testutil.DirLink(t, real, x.home+"/.claude-link")
	empty := filepath.Join(x.dir, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	testutil.DirLink(t, empty, x.home+"/.claude-hollow")
	code, out, errOut := x.run("profile", "discover", "--yes", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "stdout", out, "skipped", ".claude-hollow: it is a symlink to", "does not look like an agent install")
	c := x.load(x.cfg)
	if !eq(names(c), "personal", "claude-work") || c.Profiles[1].Root != real {
		t.Errorf("profiles=%+v", c.Profiles)
	}
}

func TestProfileAddRejectsASymlinkedRootLikeSync(t *testing.T) {
	x := newFx(t)
	real := x.install(".claude-work", "settings.json")
	testutil.DirLink(t, real, x.home+"/.claude-link")
	before := x.read(x.cfg)
	code, _, errOut := x.run("profile", "add", "link", "--root", x.home+"/.claude-link", "--config", x.cfg)
	kind := "symlink"
	if runtime.GOOS == "windows" {
		kind = "junction" // testutil.DirLink makes a junction there
	}
	if code != ExitError || !strings.Contains(errOut, "profile root "+filepath.FromSlash(x.home+"/.claude-link")+" is a "+kind+"; configure the real directory") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	if x.read(x.cfg) != before {
		t.Error("the config changed")
	}
}

func TestConfigEditsRefuseWhileAnotherRunHoldsTheLock(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	lock, err := runlock.Acquire(x.dir + "/state")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	before := x.read(x.cfg)
	fresh := x.newCfg()
	for name, args := range map[string][]string{
		"add":      {"profile", "add", "w", "--root", x.home + "/.claude-work", "--config", x.cfg},
		"remove":   {"profile", "remove", "personal", "--config", x.cfg},
		"discover": {"profile", "discover", "--yes", "--config", x.cfg},
		"init":     {"init", "--yes", "--gentle-ai", x.ga(), "--config", fresh},
	} {
		code, _, errOut := x.run(args...)
		if code != ExitError || !strings.Contains(errOut, "kunshi is already running") {
			t.Errorf("%s: code=%d err=%q", name, code, errOut)
		}
	}
	if x.read(x.cfg) != before {
		t.Error("the config changed")
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Error("init wrote a config while the lock was held")
	}
}

func TestParallelAddsNeverLoseAnUpdate(t *testing.T) {
	x := newFx(t)
	const n = 8
	var wg sync.WaitGroup
	okRuns := make([]bool, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("p%d", i)
			code, _, errOut := x.run("profile", "add", name, "--root", fmt.Sprintf("%s/.claude-p%d", x.home, i), "--config", x.cfg)
			okRuns[i] = code == ExitOK
			if code != ExitOK && !strings.Contains(errOut, "kunshi is already running") {
				t.Errorf("%s: code=%d err=%q", name, code, errOut)
			}
		}()
	}
	wg.Wait()
	reported := 0
	for _, ok := range okRuns {
		if ok {
			reported++
		}
	}
	// Whoever takes the lock first cannot be refused, so at least one add
	// succeeds; the others either succeed in turn or report the lock.
	if reported == 0 {
		t.Error("no add succeeded")
	}
	if got := len(x.load(x.cfg).Profiles) - 1; got != reported {
		t.Errorf("%d runs reported success but %d profiles were added", reported, got)
	}
}

func TestAnEditRefusedByTheLockSucceedsOnceTheLockIsReleased(t *testing.T) {
	x := newFx(t)
	root := x.home + "/.claude-work"
	args := []string{"profile", "add", "w", "--root", root, "--config", x.cfg}
	lock, err := runlock.Acquire(x.dir + "/state")
	if err != nil {
		t.Fatal(err)
	}
	before := x.read(x.cfg)
	code, _, errOut := x.run(args...)
	if code != ExitError || !strings.Contains(errOut, "kunshi is already running") {
		t.Errorf("held: code=%d err=%q", code, errOut)
	}
	if x.read(x.cfg) != before {
		t.Error("the refused edit changed the config")
	}
	lock.Release()
	if code, _, errOut := x.run(args...); code != ExitOK {
		t.Fatalf("after release: code=%d err=%q", code, errOut)
	}
	if got := names(x.load(x.cfg)); !eq(got, "personal", "w") {
		t.Errorf("profiles=%v", got)
	}
}

func TestDoubleDashMakesTheRestPositional(t *testing.T) {
	x := newFx(t)
	before := x.read(x.cfg)
	code, _, errOut := x.run("profile", "add", "--config", x.cfg, "--", "a", "-x")
	if code != ExitError || !strings.Contains(errOut, `unexpected argument "-x"`) || strings.Contains(errOut, "flag provided but not defined") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	// A name that looks like a flag reaches the name check instead of the flag parser.
	code, _, errOut = x.run("profile", "add", "--config", x.cfg, "--root", x.home+"/.claude-w", "--", "-weird")
	if code != ExitError || strings.Contains(errOut, "flag provided but not defined") || !strings.Contains(errOut, "-weird") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	if x.read(x.cfg) != before {
		t.Error("the config changed")
	}
}

func TestParseFlagsKeepsFlagsInterspersedAndTellsAValueFromTheTerminator(t *testing.T) {
	parse := func(inter bool, args ...string) (pos []string, code int, root string) {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		var yes bool
		fs.StringVar(&root, "root", "", "")
		fs.BoolVar(&yes, "yes", false, "")
		pos, code, _ = parseFlags(fs, "t", args, inter, io.Discard, io.Discard)
		return pos, code, root
	}
	cases := []struct {
		name  string
		inter bool
		args  []string
		pos   string
		code  int
		root  string
	}{
		{"flag after name", true, []string{"n", "--root", "P"}, "n", 0, "P"},
		{"flag before name", true, []string{"--root", "P", "n"}, "n", 0, "P"},
		{"terminator", true, []string{"--root", "P", "--", "a", "-x"}, "a,-x", 0, "P"},
		{"terminator after a name", true, []string{"a", "--", "-x"}, "a,-x", 0, ""},
		{"terminator after a bool flag", true, []string{"--yes", "--", "-x"}, "-x", 0, ""},
		{"terminator after a flag=value", true, []string{"--root=P", "--", "-x"}, "-x", 0, "P"},
		{"terminator without interspersing", false, []string{"--", "a", "-x"}, "a,-x", 0, ""},
		{"a -- value is not a terminator", true, []string{"--root", "--", "a", "-x"}, "", ExitError, "--"},
		{"a -- value after a -- value", true, []string{"--root", "--", "--root", "--", "a"}, "a", 0, "--"},
	}
	for _, c := range cases {
		pos, code, root := parse(c.inter, c.args...)
		if strings.Join(pos, ",") != c.pos || code != c.code || root != c.root {
			t.Errorf("%s: pos=%v code=%d root=%q", c.name, pos, code, root)
		}
	}
}

// gaName is the file name fakega.Install gives the fake gentle-ai.
var gaName = func() string {
	if runtime.GOOS == "windows" {
		return "gentle-ai.exe"
	}
	return "gentle-ai"
}()

func TestInitRefusesAGentleAIPathThatIsNotAnExecutableFile(t *testing.T) {
	x := newFx(t)
	dir := filepath.Join(x.dir, "adir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(x.dir, "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ path, want string }{
		"missing":   {filepath.Join(x.dir, "nope", "gentle-ai"), "does not exist"},
		"directory": {dir, "is a directory"},
	}
	if runtime.GOOS != "windows" {
		cases["not executable"] = struct{ path, want string }{plain, "is not executable"}
	}
	for name, c := range cases {
		cfg := filepath.Join(x.dir, strings.ReplaceAll(name, " ", "-"), "kunshi", "config.yaml")
		code, out, errOut := x.run("init", "--yes", "--gentle-ai", c.path, "--config", cfg)
		if code != ExitError || !strings.Contains(errOut, "--gentle-ai") || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: code=%d err=%q", name, code, errOut)
		}
		if out != "" {
			t.Errorf("%s: it printed before refusing: %q", name, out)
		}
		if _, err := os.Stat(filepath.Dir(cfg)); !os.IsNotExist(err) {
			t.Errorf("%s: something was created", name)
		}
	}
}

// ga is the fake gentle-ai newFx installed, as a user would pass it to --gentle-ai.
func (x *fx) ga() string { return filepath.Join(x.dir, "bin", gaName) }

func TestInteractiveRunsRefuseBeforeAskingWhileAnotherRunHoldsTheLock(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.tty, x.stdin = true, "y\n\ny\n\n"
	lock, err := runlock.Acquire(x.dir + "/state")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	before := x.read(x.cfg)
	fresh := x.newCfg()
	for name, args := range map[string][]string{
		"profile discover": {"profile", "discover", "--config", x.cfg},
		"init":             {"init", "--gentle-ai", x.ga(), "--config", fresh},
	} {
		code, out, errOut := x.run(args...)
		if code != ExitError || !strings.HasPrefix(errOut, name+": ") || !strings.Contains(errOut, "kunshi is already running") {
			t.Errorf("%s: code=%d err=%q", name, code, errOut)
		}
		if strings.Contains(out, "[Y/n]") || strings.Contains(out, "Name [") {
			t.Errorf("%s: it asked a question first:\n%s", name, out)
		}
	}
	if x.read(x.cfg) != before {
		t.Error("the config changed")
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Error("init wrote a config while the lock was held")
	}
}

// lockProbe is a terminal whose reads try the run lock, as a sync would while
// the user sits at a prompt.
type lockProbe struct {
	r     io.Reader
	state string
	errs  []error
}

func (p *lockProbe) Read(b []byte) (int, error) {
	l, err := runlock.Acquire(p.state)
	p.errs = append(p.errs, err)
	if err == nil {
		l.Release()
	}
	return p.r.Read(b)
}

func TestTheLockIsNotHeldWhileTheUserIsAsked(t *testing.T) {
	for _, args := range [][]string{{"profile", "discover"}, {"init", "--gentle-ai", ""}} {
		x := newFx(t)
		x.install(".claude-work", "settings.json")
		probe := &lockProbe{r: strings.NewReader("y\n\ny\n\n"), state: x.dir + "/state"}
		x.tty, x.stdinReader = true, probe
		cfg := x.cfg
		if args[0] == "init" {
			args[2], cfg = x.ga(), x.newCfg()
		}
		if code, _, errOut := x.run(append(args, "--config", cfg)...); code != ExitOK {
			t.Fatalf("%v: code=%d err=%q", args, code, errOut)
		}
		if len(probe.errs) == 0 {
			t.Fatalf("%v: nothing was asked", args)
		}
		for _, err := range probe.errs {
			if err != nil {
				t.Errorf("%v: a sync could not run while the user was asked: %v", args, err)
			}
		}
	}
}

func TestAReProposedNameFollowsTheLinkNotItsRealDirectory(t *testing.T) {
	x := newFx(t)
	x.install(".claude-play", "settings.json")
	store := filepath.Join(x.dir, "store")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "settings.json"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.DirLink(t, store, filepath.Join(x.home, ".claude-work"))
	x.tty = true
	x.stdin = "y\nclaude-work\ny\n\n" // play takes the name proposed for the link
	code, out, errOut := x.run("profile", "discover", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "stdout", out, " as claude-work-2? [Y/n]")
	c := x.load(x.cfg)
	if !eq(names(c), "personal", "claude-work", "claude-work-2") {
		t.Fatalf("profiles=%v", names(c))
	}
	real, err := fsutil.Canonical(store)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := c.Profiles[2].Root, real; !fsutil.SamePath(got, want) {
		t.Errorf("root=%q; want the real directory %q", got, want)
	}
}

// A config read before the lock can hold the file open while the run that has
// the lock renames over it (Windows refuses that rename), so `profile add`
// reads the config only after taking the lock. With the lock held by another
// run, a missing or unreadable config must not be reported: the lock is.
func TestProfileAddReadsTheConfigOnlyUnderTheLock(t *testing.T) {
	x := newFx(t)
	lock, err := runlock.Acquire(x.dir + "/state")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	garbage := filepath.Join(x.dir, "garbage.yaml")
	if err := os.WriteFile(garbage, []byte("profiles: [oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, cfg := range map[string]string{"missing": x.newCfg(), "garbage": garbage} {
		code, _, errOut := x.run("profile", "add", "a", "--root", x.home+"/r", "--config", cfg)
		if code != ExitError || !strings.Contains(errOut, "kunshi is already running") {
			t.Errorf("%s: code=%d err=%q", name, code, errOut)
		}
	}
}

// Like `profile add`, `profile discover` and `profile list` read the config
// only under the lock, and release it before asking anything. With another run
// holding the lock, a missing or unreadable config must not be reported: the
// lock is, with the same exit code as the other commands.
func TestDiscoverAndListReadTheConfigOnlyUnderTheLock(t *testing.T) {
	x := newFx(t)
	lock, err := runlock.Acquire(x.dir + "/state")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	garbage := filepath.Join(x.dir, "garbage.yaml")
	if err := os.WriteFile(garbage, []byte("profiles: [oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"discover", "list"} {
		for name, cfg := range map[string]string{"valid": x.cfg, "missing": x.newCfg(), "garbage": garbage} {
			code, out, errOut := x.run("profile", sub, "--config", cfg)
			if code != ExitError || !strings.Contains(errOut, "profile "+sub+": kunshi is already running") ||
				strings.Contains(errOut, "config:") || strings.Contains(errOut, "kunshi init") || out != "" {
				t.Errorf("%s %s: code=%d out=%q err=%q", sub, name, code, out, errOut)
			}
		}
	}
}

// Once the lock is free again both commands read the config as before,
// including the hint for a missing one.
func TestDiscoverAndListStillReportAMissingConfigWithoutTheLockHeld(t *testing.T) {
	x := newFx(t)
	for _, sub := range []string{"discover", "list"} {
		code, _, errOut := x.run("profile", sub, "--config", x.newCfg())
		if code != ExitError || !strings.Contains(errOut, "profile "+sub+": config:") || !strings.Contains(errOut, "run `kunshi init` to create it") {
			t.Errorf("%s: code=%d err=%q", sub, code, errOut)
		}
	}
}
