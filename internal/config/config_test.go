package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

const validText = `
gentle_ai: ~/bin/gentle-ai
stubglobal: {a: b}
profiles:
  - name: personal
    root: ~/.alpha
    default: true
    post_rules:
      instruction_file:
        keep_blocks: [core, other]
        drop_blocks: [dropme]
        first_block: core
      stubrule: x
  - name: work
    root: /abs/.alpha-work
  - name: other-agent
    agent: beta
    root: /abs/beta
    default: true
`

// valid is the fixture with its Unix-style absolute paths made absolute for this OS.
var valid = testutil.YAML(validText)

var (
	home = testutil.Abs("/home/u")
	h    = testutil.Abs("/h")
)

func TestParseValidExpandsTildeAndAppliesAgentDefault(t *testing.T) {
	c, err := Parse([]byte(valid), home)
	if err != nil {
		t.Fatal(err)
	}
	if c.GentleAI != filepath.Join(home, "bin", "gentle-ai") {
		t.Errorf("GentleAI=%q", c.GentleAI)
	}
	p := c.Profiles[0]
	if p.Root != filepath.Join(home, ".alpha") || p.Agent != "alpha" || p.Driver.ID() != "alpha" || p.Rules == nil {
		t.Errorf("profile: %+v", p)
	}
	if c.Profiles[1].Root != testutil.Slash("/abs/.alpha-work") || c.Profiles[1].Agent != "alpha" {
		t.Errorf("work: %+v", c.Profiles[1])
	}
	if c.Profiles[2].Agent != "beta" || !c.Profiles[2].Default {
		t.Errorf("other-agent: %+v", c.Profiles[2])
	}
	ap := p.AgentProfile(home)
	if ap.Name != "personal" || ap.Root != p.Root || ap.Home != home || !ap.Default {
		t.Errorf("AgentProfile=%+v", ap)
	}
	if !p.PostRules.RewriteRoot() {
		t.Error("rewrite_config_root_paths defaults to on")
	}
}

func TestOneDefaultPerAgentIsAllowedNoDefaultIsToo(t *testing.T) {
	noDefault := strings.Replace(valid, "    default: true\n    post_rules:", "    post_rules:", 1)
	if _, err := Parse([]byte(noDefault), h); err != nil {
		t.Errorf("a config without defaults is valid: %v", err)
	}
}

func TestParseAcceptsAConfigWithoutProfiles(t *testing.T) {
	for name, y := range map[string]string{
		"empty list":    "gentle_ai: /x\nprofiles: []\n",
		"key absent":    "gentle_ai: /x\n",
		"key left null": "gentle_ai: /x\nprofiles:\n",
	} {
		c, err := Parse([]byte(testutil.YAML(y)), home)
		if err != nil {
			t.Errorf("%s: a config with zero profiles is valid: %v", name, err)
			continue
		}
		if len(c.Profiles) != 0 {
			t.Errorf("%s: profiles=%v", name, c.Profiles)
		}
	}
	if _, err := Parse([]byte("profiles: []\n"), home); err == nil || !strings.Contains(err.Error(), "gentle_ai is required") {
		t.Errorf("gentle_ai stays required without profiles, got %v", err)
	}
}

func TestParseRejects(t *testing.T) {
	sub := func(old, new string) string { return strings.Replace(valid, old, new, 1) }
	cases := map[string]struct{ yaml, want string }{
		"duplicate name":          {sub("name: work", "name: personal"), "duplicate profile name"},
		"two defaults same agent": {sub(testutil.YAML("root: /abs/.alpha-work"), testutil.YAML("root: /abs/w\n    default: true")), "more than one default profile for agent alpha"},
		"relative root":           {sub(testutil.YAML("root: /abs/.alpha-work"), "root: rel/dir"), "must be absolute"},
		"empty root":              {sub(testutil.YAML("root: /abs/.alpha-work"), "root: ''"), "root is required"},
		"empty name":              {sub("name: work", "name: ''"), "name is required"},
		"no gentle_ai":            {sub("gentle_ai: ~/bin/gentle-ai", "gentle_ai: ''"), "gentle_ai is required"},
		"relative gentle_ai":      {sub("gentle_ai: ~/bin/gentle-ai", "gentle_ai: gentle-ai"), "gentle_ai must be absolute"},
		"unknown post rule":       {sub("stubrule: x", "stubrul: x"), "stubrul"},
		"driver rejects value":    {sub("stubrule: x", "stubrule: bad"), "stubrule: bad value"},
		"unknown top key":         {"bogus: 1\n" + valid, "unknown top-level key(s): bogus"},
		"unknown profile key":     {sub("name: work", "name: work\n    bogus: 1"), "bogus"},
		"first not in keep":       {sub("first_block: core", "first_block: nope"), "first_block"},
		"empty keep":              {sub("keep_blocks: [core, other]", "keep_blocks: []"), "keep_blocks is empty"},
		"keep and drop":           {sub("drop_blocks: [dropme]", "drop_blocks: [core]"), "both keep_blocks and drop_blocks"},
		"unknown agent":           {sub("agent: beta", "agent: gamma"), `unknown agent "gamma" (known: alpha, beta)`},
		"not yaml":                {"::: not yaml [", ""},
	}
	for name, tc := range cases {
		_, err := Parse([]byte(tc.yaml), home)
		if err == nil {
			t.Errorf("%s: expected error", name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not contain %q", name, err, tc.want)
		}
	}
}

func TestGlobalKeyOfAnotherAgentIsAcceptedBecauseItsDriverOwnsIt(t *testing.T) {
	// stubglobal belongs to alpha; the profile list only uses beta.
	cfg := testutil.YAML("gentle_ai: /x\nstubglobal: 1\nprofiles:\n  - {name: p, agent: beta, root: /r}\n")
	if _, err := Parse([]byte(cfg), h); err != nil {
		t.Errorf("a registered driver owns the key: %v", err)
	}
}

func TestInstructionAliasIsAdoptedAndRejectedWhenAmbiguousOrForAgentsWithoutOne(t *testing.T) {
	alias := testutil.YAML(`
gentle_ai: /x
profiles:
  - name: p
    root: /r
    post_rules:
      alpha_md:
        keep_blocks: [core]
        first_block: core
`)
	c, err := Parse([]byte(alias), h)
	if err != nil {
		t.Fatal(err)
	}
	pr := c.Profiles[0].PostRules
	if pr.InstructionFile == nil || pr.InstructionFile.FirstBlock != "core" || len(pr.Rest) != 0 {
		t.Errorf("alias not adopted: %+v", pr)
	}
	both := strings.Replace(alias, "      alpha_md:", "      instruction_file: {keep_blocks: [core], first_block: core}\n      alpha_md:", 1)
	if _, err := Parse([]byte(both), h); err == nil || !strings.Contains(err.Error(), "both instruction_file and alpha_md") {
		t.Errorf("both set: %v", err)
	}
	beta := strings.Replace(alias, "name: p\n", "name: p\n    agent: beta\n", 1)
	if _, err := Parse([]byte(beta), h); err == nil || !strings.Contains(err.Error(), "alpha_md") {
		t.Errorf("alias of another agent: %v", err)
	}
	bad := strings.Replace(alias, "first_block: core", "first_blok: core", 1)
	if _, err := Parse([]byte(bad), h); err == nil || !strings.Contains(err.Error(), "alpha_md") {
		t.Errorf("unknown key inside alias: %v", err)
	}
}

func TestRewriteConfigRootPathsCanBeDisabled(t *testing.T) {
	off := strings.Replace(valid, "      stubrule: x", "      stubrule: x\n      rewrite_config_root_paths: false", 1)
	c, err := Parse([]byte(off), h)
	if err != nil || c.Profiles[0].PostRules.RewriteRoot() {
		t.Fatalf("err=%v", err)
	}
}

func TestValidateRejectsUnsafeProfileNames(t *testing.T) {
	for _, name := range []string{"../x", "a/b", ".hidden", "a b"} {
		bad := strings.Replace(valid, "name: work", "name: \""+name+"\"", 1)
		if _, err := Parse([]byte(bad), h); err == nil || !strings.Contains(err.Error(), "name") {
			t.Errorf("%q: err=%v", name, err)
		}
	}
}

func TestLoadReadsFileAndReportsMissing(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(filepath.Join(dir, "nope.yaml"), dir); err == nil {
		t.Fatal("expected error for missing file")
	}
	bad := filepath.Join(dir, "bad.yaml")
	os.WriteFile(bad, []byte("bogus: 1\n"), 0o600)
	if _, err := Load(bad, dir); err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("errors must name the file: %v", err)
	}
}

func TestExpandOnlyLeadingTilde(t *testing.T) {
	for in, want := range map[string]string{"~": h, "/a/~/b": "/a/~/b", "~other/x": "~other/x", "~/x": filepath.Join(h, "x"), `~\x`: filepath.Join(h, "x")} {
		if got := expand(in, h); got != want {
			t.Errorf("expand(%q)=%q want %q", in, got, want)
		}
	}
}

func TestFirstBlockIsOptional(t *testing.T) {
	c, err := Parse([]byte(strings.Replace(valid, "        first_block: core\n", "", 1)), home)
	if err != nil {
		t.Fatal(err)
	}
	if c.Profiles[0].PostRules.InstructionFile.FirstBlock != "" {
		t.Error("an omitted first_block stays empty; the filter uses keep order")
	}
}

func TestValidName(t *testing.T) {
	for n, want := range map[string]bool{"work": true, "a.b_c-d": true, "9x": true, "": false, "-x": false, ".x": false, "a b": false, "a/b": false} {
		if got := ValidName(n); got != want {
			t.Errorf("ValidName(%q)=%v", n, got)
		}
	}
}
