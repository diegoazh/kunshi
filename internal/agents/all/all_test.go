package all_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	_ "github.com/diegoazh/kunshi/internal/agents/all"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/testutil"
)

func TestRegistersEveryAgentAndTheDefault(t *testing.T) {
	if got := strings.Join(agents.IDs(), ","); got != "claude-code,codex,opencode" {
		t.Errorf("ids=%s", got)
	}
	if agents.Default() != "claude-code" {
		t.Errorf("default=%s", agents.Default())
	}
}

var home = testutil.Abs("/home/u")

// load parses a shipped config; the examples are written with Unix paths, which
// are made absolute for this OS first.
func load(t *testing.T, path string) *config.Config {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse([]byte(testutil.YAML(string(data))), home)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return c
}

// The v1 examples and the v1 config shape (no `agent`, `claude_md`, Claude
// post-rules) must keep loading unchanged and mean the same.
func TestV1ConfigsLoadAsClaudeCodeProfiles(t *testing.T) {
	for _, p := range []string{"testdata/v1-config.yaml", "testdata/v1-minimal.yaml", "testdata/v1-config-shape.yaml"} {
		c := load(t, p)
		for _, pr := range c.Profiles {
			if pr.Agent != "claude-code" || pr.Driver.ID() != "claude-code" {
				t.Errorf("%s: %s is %s", p, pr.Name, pr.Agent)
			}
		}
		if c.Profiles[0].Root != filepath.Join(home, ".claude") || !c.Profiles[0].Default {
			t.Errorf("%s: %+v", p, c.Profiles[0])
		}
	}
	c := load(t, "testdata/v1-config-shape.yaml")
	cm := c.Profiles[0].PostRules.InstructionFile
	if cm == nil || cm.FirstBlock != "my-rules:core" || len(cm.KeepBlocks) != 2 || cm.DropBlocks[0] != "gentle-ai:persona" {
		t.Errorf("claude_md alias not adopted: %+v", cm)
	}
	if c.Profiles[1].Default || c.Profiles[1].Root != filepath.Join(home, ".claude-work") {
		t.Errorf("work: %+v", c.Profiles[1])
	}
}

func TestShippedExamplesLoad(t *testing.T) {
	for _, p := range []string{"../../../examples/config.yaml", "../../../examples/minimal.yaml", "../../../examples/multi-agent.yaml"} {
		c := load(t, p)
		if len(c.Profiles) < 2 {
			t.Errorf("%s: %d profiles", p, len(c.Profiles))
		}
	}
}

func TestPostRulesAreValidatedByTheProfilesAgent(t *testing.T) {
	prof := func(agent, rules string) string {
		return testutil.YAML("gentle_ai: /x\nprofiles:\n  - name: p\n    agent: " + agent + "\n    root: /r\n    post_rules:\n      " + rules + "\n")
	}
	ok := map[string]string{
		"claude output_style":       prof("claude-code", "output_style: Neutral"),
		"claude native_review":      prof("claude-code", "native_review: {target: "+testutil.Slash("/t")+", template: "+testutil.Slash("/p")+", source_block: b}"),
		"claude mcp guard":          prof("claude-code", "drop_mcp_duplicated_by_plugins: true"),
		"claude alias":              prof("claude-code", "claude_md: {keep_blocks: [a], first_block: a}"),
		"codex instruction_file":    prof("codex", "instruction_file: {keep_blocks: [a], first_block: a}"),
		"opencode instruction_file": prof("opencode", "instruction_file: {keep_blocks: [a], first_block: a}"),
		"codex rewrite flag":        prof("codex", "rewrite_config_root_paths: false"),
	}
	for name, y := range ok {
		if _, err := config.Parse([]byte(y), testutil.Abs("/h")); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]string{
		"codex output_style":    prof("codex", "output_style: Neutral"),
		"opencode output_style": prof("opencode", "output_style: Neutral"),
		"codex native_review":   prof("codex", "native_review: {target: "+testutil.Slash("/t")+", template: "+testutil.Slash("/p")+", source_block: b}"),
		"opencode mcp guard":    prof("opencode", "drop_mcp_duplicated_by_plugins: true"),
		"codex claude_md alias": prof("codex", "claude_md: {keep_blocks: [a], first_block: a}"),
		"claude both keys":      prof("claude-code", "claude_md: {keep_blocks: [a], first_block: a}\n      instruction_file: {keep_blocks: [a], first_block: a}"),
		"claude unknown":        prof("claude-code", "bogus: 1"),
		"unknown agent":         prof("gemini", "rewrite_config_root_paths: false"),
	}
	for name, y := range bad {
		if _, err := config.Parse([]byte(y), testutil.Abs("/h")); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestDefaultsAreOnePerAgent(t *testing.T) {
	y := testutil.YAML(`gentle_ai: /x
profiles:
  - {name: a, root: /a, default: true}
  - {name: b, agent: codex, root: /b, default: true}
  - {name: c, agent: opencode, root: /c, default: true}
`)
	if _, err := config.Parse([]byte(y), testutil.Abs("/h")); err != nil {
		t.Errorf("one default per agent: %v", err)
	}
	if _, err := config.Parse([]byte(y+testutil.YAML("  - {name: d, agent: codex, root: /d, default: true}\n")), testutil.Abs("/h")); err == nil || !strings.Contains(err.Error(), "agent codex") {
		t.Errorf("second codex default: %v", err)
	}
}

func TestMCPPluginMapIsClaudeOwnedButAcceptedGlobally(t *testing.T) {
	y := testutil.YAML("gentle_ai: /x\nmcp_plugin_map: {foo: foo@bar}\nprofiles:\n  - {name: a, agent: codex, root: /a}\n")
	if _, err := config.Parse([]byte(y), testutil.Abs("/h")); err != nil {
		t.Errorf("the key is owned by the claude-code driver: %v", err)
	}
}

// agentNeutralDirs are the non-test sources that must not name an agent: every
// agent detail lives in internal/agents/<agent>, and the registration point.
// The rest of the tree may only mention agents in comments and documentation.
func TestNoAgentKnowledgeOutsideTheAgentPackages(t *testing.T) {
	forbidden := []string{"claude-code", "codex", "opencode", "CLAUDE.md", ".claude", "claude_md", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "OPENCODE_CONFIG_DIR", "settings.json", "AGENTS.md", "config.toml", "claude code"}
	root := filepath.Join("..", "..") // internal
	skipDirs := map[string]bool{"claudecode": true, "codex": true, "opencode": true, "all": true, "fakega": true}
	var scanned int
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		scanned++
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, _ := strconv.Unquote(lit.Value)
			for _, w := range forbidden {
				// Case-insensitive, so "Claude Code" and "Codex" in text shown to
				// users are caught as well as the identifiers.
				if strings.Contains(strings.ToLower(s), strings.ToLower(w)) {
					t.Errorf("%s: string literal names an agent detail (%q): %.60q", p, w, s)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 20 {
		t.Errorf("only %d files scanned: wrong root?", scanned)
	}
}
