package opencode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/reconcile"
)

func TestIdentity(t *testing.T) {
	d := New()
	home := filepath.Join(t.TempDir(), "h")
	if d.ID() != "opencode" || d.InstructionFile() != "AGENTS.md" || d.InstructionAlias() != "" || d.ConfigRootRel() != ".config/opencode" {
		t.Errorf("identity wrong: %s %s %q %s", d.ID(), d.InstructionFile(), d.InstructionAlias(), d.ConfigRootRel())
	}
	if d.DefaultRoot(home) != filepath.Join(home, ".config", "opencode") {
		t.Errorf("default root %s", d.DefaultRoot(home))
	}
	drop := strings.Join(d.EnvDrop(), ",")
	if drop != "XDG_CONFIG_HOME,OPENCODE_CONFIG_DIR" {
		t.Errorf("EnvDrop=%s: OPENCODE_CONFIG_DIR must never reach gentle-ai, it splits its writes", drop)
	}
	if d.GlobalKeys() != nil || d.RootNoise() != nil || d.Outside(agents.Profile{}) != nil {
		t.Error("opencode has no global keys, noise or outside state")
	}
}

func TestStockRootFollowsAbsoluteXDGConfigHome(t *testing.T) {
	d := New()
	home := filepath.Join(t.TempDir(), "h")
	xdg := filepath.Join(t.TempDir(), "xdg")
	get := func(v string) func(string) string { return func(string) string { return v } }
	if got := d.StockRoot(home, get(xdg)); got != filepath.Join(xdg, "opencode") {
		t.Errorf("absolute XDG_CONFIG_HOME: %s", got)
	}
	for _, v := range []string{"", "relative/xdg", "  "} {
		if got := d.StockRoot(home, get(v)); got != filepath.Join(home, ".config", "opencode") {
			t.Errorf("XDG_CONFIG_HOME=%q must be ignored: %s", v, got)
		}
	}
}

func TestIsolateUsesTheParentWhenTheRootIsNamedOpencode(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "work", "opencode")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	lay, err := New().Isolate(agents.Profile{Root: root}, filepath.Join(dir, "tmphome"))
	if err != nil {
		t.Fatal(err)
	}
	parent, _ := filepath.EvalSymlinks(filepath.Join(dir, "work"))
	if lay.Env["XDG_CONFIG_HOME"] != parent || len(lay.Watch) != 1 || lay.Watch[0] != parent || lay.Skip != nil {
		t.Errorf("layout=%+v", lay)
	}
}

func TestIsolateLinksOtherRootsUnderTheTempHome(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "oc-work")
	tmp := filepath.Join(dir, "tmphome")
	for _, p := range []string{root, tmp} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "opencode.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	lay, err := New().Isolate(agents.Profile{Root: root}, tmp)
	if err != nil {
		t.Fatal(err)
	}
	if lay.Env["XDG_CONFIG_HOME"] != filepath.Join(tmp, ".config") || len(lay.Skip) != 1 || lay.Skip[0] != ".config/opencode" || lay.Watch != nil {
		t.Errorf("layout=%+v", lay)
	}
	if b, err := os.ReadFile(filepath.Join(tmp, ".config", "opencode", "opencode.json")); err != nil || string(b) != "{}" {
		t.Errorf("link must reach the root: %q %v", b, err)
	}
	// The root gentle-ai resolves from that environment is the profile root.
	got := New().StockRoot(tmp, func(k string) string { return lay.Env[k] })
	if a, _ := fsutil.Canonical(got); a != mustEval(t, root) {
		t.Errorf("stock root %s does not lead to %s", got, root)
	}
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	r, err := fsutil.Canonical(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestIsolateErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := New().Isolate(agents.Profile{Root: filepath.Join(dir, "missing")}, dir); err == nil {
		t.Error("missing root")
	}
	root := filepath.Join(dir, "r")
	os.Mkdir(root, 0o755)
	blocker := filepath.Join(dir, "blocked")
	os.WriteFile(blocker, nil, 0o644)
	if _, err := New().Isolate(agents.Profile{Root: root}, blocker); err == nil {
		t.Error("a temporary HOME that is a file cannot hold .config")
	}
	tmp := filepath.Join(dir, "tmp")
	os.MkdirAll(filepath.Join(tmp, ".config", "opencode"), 0o755)
	if _, err := New().Isolate(agents.Profile{Root: root}, tmp); err == nil {
		t.Error("the link target already exists")
	}
}

func TestTargetsAndAllowlist(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	got := map[string]bool{}
	for _, tg := range New().Targets(agents.Profile{Root: root}) {
		rel, _ := filepath.Rel(root, tg.Path)
		got[filepath.ToSlash(rel)] = tg.Dir
	}
	for rel, dir := range map[string]bool{"opencode.json": false, "AGENTS.md": false, ".gentle-ai-default-agent.json": false, ".gentle-ai-telemetry-runtime.json": false, "commands": true, "plugins": true, "skills": true} {
		if d, ok := got[rel]; !ok || d != dir {
			t.Errorf("target %s (dir=%v): present=%v dir=%v", rel, dir, ok, d)
		}
	}
	allow := append(New().Allowlist("darwin"), reconcile.SharedAllowlist("darwin")...)
	if a, r := reconcile.Classify(allow, ".gentle-ai/bin/opencode"); a != reconcile.Discard || r == "" {
		t.Error("the opencode launcher is global output")
	}
	if a, _ := reconcile.Classify(allow, ".gentle-ai/state.json"); a != reconcile.Unknown {
		t.Error("anything else under .gentle-ai stays an error")
	}
}

func TestOpenCodeLogsAreDiscardedButCredentialsStayUnknown(t *testing.T) {
	allow := append(New().Allowlist("darwin"), reconcile.SharedAllowlist("darwin")...)
	for _, rel := range []string{".local/share/opencode/log/opencode.log", ".local/share/opencode/log/2026/x.log"} {
		if a, r := reconcile.Classify(allow, rel); a != reconcile.Discard || r == "" {
			t.Errorf("%s: want a documented Discard, got %v %q", rel, a, r)
		}
	}
	for _, rel := range []string{".local/share/opencode/auth.json", ".local/share/opencode/log", ".local/share/opencode/storage/x", ".local/share/opencode/logs/x"} {
		if a, _ := reconcile.Classify(allow, rel); a != reconcile.Unknown {
			t.Errorf("%s must stay Unknown (credentials live in this directory), got %v", rel, a)
		}
	}
}

func TestParseRulesAcceptsNothingAgentSpecific(t *testing.T) {
	in := func(post string) agents.RulesInput {
		var m map[string]yaml.Node
		_ = yaml.Unmarshal([]byte(post), &m)
		return agents.RulesInput{Post: m}
	}
	if r, err := New().ParseRules(in("")); err != nil || r == nil {
		t.Fatalf("%v %v", r, err)
	}
	if _, err := New().ParseRules(in("output_style: x")); err == nil || !strings.Contains(err.Error(), "not supported by agent opencode") {
		t.Errorf("err=%v", err)
	}
}
