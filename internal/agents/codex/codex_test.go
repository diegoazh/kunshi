package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/reconcile"
	"github.com/diegoazh/kunshi/internal/testutil"
)

func TestIdentity(t *testing.T) {
	d := New()
	home := filepath.Join(t.TempDir(), "h")
	if d.ID() != "codex" || d.InstructionFile() != "AGENTS.md" || d.InstructionAlias() != "" || d.ConfigRootRel() != ".codex" {
		t.Errorf("identity wrong: %s %s %q %s", d.ID(), d.InstructionFile(), d.InstructionAlias(), d.ConfigRootRel())
	}
	if d.DefaultRoot(home) != filepath.Join(home, ".codex") {
		t.Errorf("default root %s", d.DefaultRoot(home))
	}
	if got := d.EnvDrop(); len(got) != 1 || got[0] != "CODEX_HOME" {
		t.Errorf("EnvDrop=%v", got)
	}
	if got := d.RootNoise(); len(got) != 1 || got[0] != "tmp" {
		t.Errorf("RootNoise=%v", got)
	}
	if d.GlobalKeys() != nil || d.Outside(agents.Profile{}) != nil || d.Allowlist("linux") != nil {
		t.Error("codex has no global keys, outside state or own allowlist entries")
	}
}

func TestStockRootFollowsCodexHomeLikeGentleAI(t *testing.T) {
	d := New()
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	testutil.DirLink(t, real, link) // a junction on Windows

	get := func(v string) func(string) string { return func(string) string { return v } }
	home := filepath.Join(dir, "home")
	canon, _ := fsutil.Canonical(real)
	if got := d.StockRoot(home, get(link)); got != canon {
		t.Errorf("a symlinked CODEX_HOME resolves to %s, got %s", canon, got)
	}
	missing := filepath.Join(dir, "missing")
	if got := d.StockRoot(home, get(missing)); got != missing {
		t.Errorf("a CODEX_HOME that does not exist stays as given: %s", got)
	}
	if got := d.StockRoot(home, get("")); got != filepath.Join(home, ".codex") {
		t.Errorf("unset CODEX_HOME: %s", got)
	}
}

func TestIsolatePointsCodexHomeAtTheCanonicalRoot(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	testutil.DirLink(t, real, link) // a junction on Windows

	lay, err := New().Isolate(agents.Profile{Root: link}, filepath.Join(dir, "tmphome"))
	if err != nil {
		t.Fatal(err)
	}
	canon, _ := fsutil.Canonical(real)
	if lay.Env["CODEX_HOME"] != canon || len(lay.Env) != 1 || lay.Skip != nil || lay.Watch != nil {
		t.Errorf("layout=%+v", lay)
	}
	if _, err := New().Isolate(agents.Profile{Root: filepath.Join(dir, "missing")}, dir); err == nil {
		t.Error("a root that does not exist cannot be isolated: gentle-ai requires CODEX_HOME to exist")
	}
}

func TestTargetsCoverEveryFileGentleAIWritesInTheRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	got := map[string]bool{}
	for _, tg := range New().Targets(agents.Profile{Root: root}) {
		rel, _ := filepath.Rel(root, tg.Path)
		got[filepath.ToSlash(rel)] = tg.Dir
	}
	for rel, dir := range map[string]bool{"AGENTS.md": false, "config.toml": false, "hooks.json": false, "engram-instructions.md": false, "engram-compact-prompt.md": false, "gentle-ai": true, "skills": true} {
		if d, ok := got[rel]; !ok || d != dir {
			t.Errorf("target %s (dir=%v): present=%v dir=%v", rel, dir, ok, d)
		}
	}
	if _, ok := got["tmp"]; ok {
		t.Error("tmp is noise, not a target")
	}
}

func rulesInput(post string) agents.RulesInput {
	var m map[string]yaml.Node
	_ = yaml.Unmarshal([]byte(post), &m)
	return agents.RulesInput{Post: m}
}

func TestParseRulesAcceptsNothingAgentSpecific(t *testing.T) {
	r, err := New().ParseRules(rulesInput(""))
	if err != nil || r == nil {
		t.Fatalf("%v %v", r, err)
	}
	for _, key := range []string{"output_style: Neutral", "native_review: {}", "drop_mcp_duplicated_by_plugins: true"} {
		if _, err := New().ParseRules(rulesInput(key)); err == nil || !strings.Contains(err.Error(), "not supported by agent codex") {
			t.Errorf("%s must be rejected for codex: %v", key, err)
		}
	}
}

func TestSharedAllowlistStillAppliesToCodexRuns(t *testing.T) {
	allow := append(New().Allowlist("linux"), reconcile.SharedAllowlist("linux")...)
	if a, _ := reconcile.Classify(allow, ".config/gga/config"); a != reconcile.Discard {
		t.Error("gga config is global noise for every agent")
	}
	if a, _ := reconcile.Classify(allow, ".codex/config.toml"); a != reconcile.Unknown {
		t.Error("a stray .codex inside the temporary HOME must stop the run")
	}
}
