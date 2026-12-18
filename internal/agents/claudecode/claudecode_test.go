package claudecode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/reconcile"
)

func TestDriverIdentityAndStockRootIgnoresClaudeConfigDir(t *testing.T) {
	d := New()
	home := filepath.Join(t.TempDir(), "h")
	if d.ID() != "claude-code" || d.InstructionFile() != "CLAUDE.md" || d.InstructionAlias() != "claude_md" || d.ConfigRootRel() != ".claude" {
		t.Errorf("identity: %s %s %s %s", d.ID(), d.InstructionFile(), d.InstructionAlias(), d.ConfigRootRel())
	}
	if d.DefaultRoot(home) != filepath.Join(home, ".claude") {
		t.Errorf("default root %s", d.DefaultRoot(home))
	}
	// gentle-ai always writes $HOME/.claude, whatever CLAUDE_CONFIG_DIR says.
	if got := d.StockRoot(home, func(string) string { return "/other" }); got != filepath.Join(home, ".claude") {
		t.Errorf("stock root %s", got)
	}
	if got := d.EnvDrop(); len(got) != 1 || got[0] != "CLAUDE_CONFIG_DIR" {
		t.Errorf("EnvDrop=%v", got)
	}
	if got := d.GlobalKeys(); len(got) != 1 || got[0] != "mcp_plugin_map" {
		t.Errorf("GlobalKeys=%v", got)
	}
	if d.RootNoise() != nil {
		t.Errorf("RootNoise=%v", d.RootNoise())
	}
}

func TestIsolateLinksDotClaudeToTheRootAndSkipsIt(t *testing.T) {
	dir := t.TempDir()
	root, tmpHome := filepath.Join(dir, "root"), filepath.Join(dir, "home")
	for _, p := range []string{root, tmpHome} {
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	lay, err := New().Isolate(agents.Profile{Name: "w", Root: root, Home: "/real"}, tmpHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(lay.Skip) != 1 || lay.Skip[0] != ".claude" || lay.Env != nil || lay.Watch != nil {
		t.Errorf("layout=%+v", lay)
	}
	if b, err := os.ReadFile(filepath.Join(tmpHome, ".claude", "f")); err != nil || string(b) != "x" {
		t.Errorf("the link must reach the root: %q %v", b, err)
	}
	if _, err := New().Isolate(agents.Profile{Root: root}, tmpHome); err == nil {
		t.Error("isolating twice must fail on the existing link")
	}
}

func TestOutsideAndTargetsDifferForDefaultAndExtraProfiles(t *testing.T) {
	d := New()
	def := agents.Profile{Name: "d", Root: "/h/.claude", Home: "/h", Default: true}
	ext := agents.Profile{Name: "e", Root: "/h/.claude-alt", Home: "/h"}
	if d.Outside(def) != nil || d.Outside(ext) == nil {
		t.Error("only extra profiles merge state outside the root")
	}
	has := func(p agents.Profile, want string, dir bool) bool {
		for _, tg := range d.Targets(p) {
			if tg.Path == filepath.FromSlash(want) && tg.Dir == dir {
				return true
			}
		}
		return false
	}
	if !has(def, "/h/.claude.json", false) || has(def, "/h/.claude/.claude.json", false) {
		t.Error("default profile state is ~/.claude.json")
	}
	if !has(ext, "/h/.claude-alt/.claude.json", false) || has(ext, "/h/.claude.json", false) {
		t.Error("extra profile state is <root>/.claude.json")
	}
	for _, want := range []string{"CLAUDE.md", "settings.json"} {
		if !has(ext, "/h/.claude-alt/"+want, false) {
			t.Errorf("missing file target %s", want)
		}
	}
	for _, want := range []string{"output-styles", "skills", "agents", "commands"} {
		if !has(ext, "/h/.claude-alt/"+want, true) {
			t.Errorf("missing dir target %s", want)
		}
	}
}

func TestAllowlistSkipsTheLinkAndMergesTheStateFile(t *testing.T) {
	allow := New().Allowlist("darwin")
	if a, _ := reconcile.Classify(allow, ".claude"); a != reconcile.Skip {
		t.Error(".claude must be skipped")
	}
	if a, _ := reconcile.Classify(allow, ".claude.json"); a != reconcile.Merge {
		t.Error(".claude.json must be merged")
	}
	for _, e := range allow {
		if e.Reason == "" {
			t.Errorf("entry %s lacks a reason", e.Pattern)
		}
	}
}

func TestParseRulesRejectsKeysOfOtherAgentsAndBadValues(t *testing.T) {
	m := func(post string) error { _, err := parse(post); return err }
	if err := m("keep_blocks: [x]"); err == nil || !strings.Contains(err.Error(), "not supported by agent claude-code: keep_blocks") {
		t.Errorf("unknown key: %v", err)
	}
	if err := m("output_style: [a]"); err == nil {
		t.Error("output_style must be a string")
	}
	if err := m("native_review: {target: /t, template: /p, source_block: b, bogus: 1}"); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Errorf("unknown key inside native_review: %v", err)
	}
	for name, tc := range map[string]struct{ post, want string }{
		"target":       {"native_review: {template: /p, source_block: b}", "native_review.target is required"},
		"template":     {"native_review: {target: /t, source_block: b}", "native_review.template is required"},
		"source":       {"native_review: {target: /t, template: /p}", "native_review.source_block is required"},
		"hash":         {"native_review: {target: /t, template: /p, source_block: b, adapted_sections: [{heading: h, upstream_sha256: xyz}]}", "upstream_sha256"},
		"empty header": {"native_review: {target: /t, template: /p, source_block: b, adapted_sections: [{heading: '', upstream_sha256: " + strings.Repeat("a", 64) + "}]}", "heading is required"},
	} {
		if _, err := parse(tc.post); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseRulesExpandsTildeAndReadsPluginMap(t *testing.T) {
	r := parseRules(t, "/home/u", "native_review: {target: '~/.claude/rules/n.md', template: '~/t.md', source_block: b}")
	nr := r.NativeReview
	if nr.Target != filepath.Join("/home/u", ".claude", "rules", "n.md") || nr.Template != filepath.Join("/home/u", "t.md") {
		t.Errorf("not expanded: %+v", nr)
	}
	if r.plugins["engram"] != "engram@engram" || len(r.plugins) != 1 {
		t.Errorf("default plugin map: %v", r.plugins)
	}
	if len(r.Targets()) != 1 || len(r.Allowed()) != 1 || !r.NeedsInstruction() {
		t.Error("native_review adds a target, an allowed path and needs the instruction text")
	}
	none := parseRules(t, "/h", "")
	if none.NeedsInstruction() || none.Targets() != nil || none.Allowed() != nil {
		t.Error("no native_review adds nothing")
	}
	if out, err := none.Before(agents.RuleCtx{}); err != nil || len(out.Lines) != 0 {
		t.Errorf("Before without native_review: %v %v", out, err)
	}
	if plan, err := none.PlanAccept(agents.RuleCtx{}); plan != nil || err != nil {
		t.Errorf("PlanAccept without native_review: %v %v", plan, err)
	}
}
