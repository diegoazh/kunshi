package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
)

// multi is a configuration with one default and extra profiles for Codex and
// OpenCode, next to the Claude Code ones of newT.
type multi struct {
	*tt
	cxMain, cxWork, ocMain, ocLink, ocDirect string
}

const multiYAML = `
gentle_ai: %[1]s
profiles:
  - name: cx-main
    agent: codex
    root: %[2]s
    default: true
  - name: cx-work
    agent: codex
    root: %[3]s
    post_rules:
      instruction_file:
        keep_blocks: [acme:core, gentle-ai:engram-protocol]
        drop_blocks: [gentle-ai:persona, gentle-ai:orchestrator, gentle-ai:agent-routing, gentle-ai:codegraph-guidance, gentle-ai:remote-authorization]
        first_block: acme:core
  - name: oc-main
    agent: opencode
    root: %[4]s
    default: true
  - name: oc-link
    agent: opencode
    root: %[5]s
  - name: oc-direct
    agent: opencode
    root: %[6]s
  - name: cc-main
    root: %[7]s
    default: true
`

func newMulti(t *testing.T) *multi {
	x := newT(t)
	m := &multi{tt: x, cxMain: x.home + "/.codex", cxWork: x.home + "/.codex-work", ocMain: x.home + "/.config/opencode", ocLink: x.home + "/.oc-work", ocDirect: x.home + "/profiles/work/opencode"}
	for _, r := range []string{m.cxMain, m.cxWork, m.ocMain, m.ocLink, m.ocDirect} {
		wr(t, r+"/AGENTS.md", "old\n")
	}
	x.useConfig(fmt.Sprintf(multiYAML, x.bin, m.cxMain, m.cxWork, m.ocMain, m.ocLink, m.ocDirect, x.personalRoot))
	return m
}

// recordEnv returns the extended record of the last fake run as a map.
func (m *multi) recordEnv() map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(rd(m.t, m.record+".env")), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			out[k] = v
		}
	}
	return out
}

func (m *multi) one(name string) ProfileResult {
	m.t.Helper()
	rep, err := m.sync(SyncOptions{Profiles: []string{name}})
	if err != nil {
		m.t.Fatal(err)
	}
	return m.result(rep, name)
}

func canon(t *testing.T, p string) string {
	t.Helper()
	c, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCodexExtraProfileUsesCodexHomeAndLeavesNoTempPathBehind(t *testing.T) {
	m := newMulti(t)
	m.set("FAKE_PATHFILES", "config.toml,tmp/arg0-abc/helper")
	r := m.one("cx-work")
	if r.Status != StatusOK {
		t.Fatalf("%s", joined(r))
	}
	env := m.recordEnv()
	root := canon(t, m.cxWork)
	if env["CODEX_HOME"] != root || env["ROOT"] != root {
		t.Errorf("CODEX_HOME and the root gentle-ai resolves must be the real root: %v", env)
	}
	tmpHome := strings.TrimPrefix(m.records()[0], "HOME=")
	if tmpHome == m.home || exists(filepath.Dir(tmpHome)) {
		t.Errorf("a temporary HOME was used and removed afterwards: %s", tmpHome)
	}
	if toml := rd(t, m.cxWork+"/config.toml"); toml != "path="+filepath.Join(root, "config.toml")+"\n" && toml != "path="+filepath.Join(m.cxWork, "config.toml")+"\n" {
		t.Errorf("config.toml must point into the real root, got %q", toml)
	}
	if got := rd(t, m.cxWork+"/AGENTS.md"); !strings.Contains(got, "acme:core") || strings.Contains(got, "gentle-ai:persona") {
		t.Errorf("instruction_file filter must apply to AGENTS.md:\n%s", got)
	}
	if strings.Contains(joined(r), "notice") {
		t.Errorf("codex tmp/arg0-* is noise, not a new top-level path:\n%s", joined(r))
	}
	if strings.Contains(m.records()[3], "claude-code") || m.records()[3] != "ARGS=sync --agent codex" {
		t.Errorf("args=%v", m.records())
	}
}

func TestCodexLeakOfTempHomeInConfigTomlFailsAndRestores(t *testing.T) {
	m := newMulti(t)
	m.set("FAKE_LEAKFILE", "config.toml")
	wr(t, m.cxWork+"/config.toml", "model = \"x\"\n")
	r := m.one("cx-work")
	if r.Status != StatusFailed || !strings.Contains(r.Err.Error(), "leaked") || !strings.Contains(r.Err.Error(), "config.toml") {
		t.Fatalf("status=%v err=%v", r.Status, r.Err)
	}
	if rd(t, m.cxWork+"/config.toml") != "model = \"x\"\n" || rd(t, m.cxWork+"/AGENTS.md") != "old\n" {
		t.Error("the profile must be restored from its backup")
	}
}

func TestCodexDefaultProfileRunsInRealHomeAndIgnoresAmbientCodexHome(t *testing.T) {
	m := newMulti(t)
	m.set("CODEX_HOME", "/elsewhere")
	r := m.one("cx-main")
	if r.Status != StatusOK {
		t.Fatalf("%s", joined(r))
	}
	env := m.recordEnv()
	if m.records()[0] != "HOME="+m.home || env["CODEX_HOME"] != "" || env["ROOT"] != filepath.Join(m.home, ".codex") {
		t.Errorf("record=%v env=%v", m.records(), env)
	}
}

func TestOpenCodeLinkLayoutForRootsNotNamedOpencode(t *testing.T) {
	m := newMulti(t)
	m.set("OPENCODE_CONFIG_DIR", "/leak")
	r := m.one("oc-link")
	if r.Status != StatusOK {
		t.Fatalf("%s", joined(r))
	}
	env := m.recordEnv()
	tmpHome := strings.TrimPrefix(m.records()[0], "HOME=")
	if env["XDG_CONFIG_HOME"] != filepath.Join(tmpHome, ".config") || env["ROOT"] != filepath.Join(tmpHome, ".config", "opencode") {
		t.Errorf("env=%v tmpHome=%s", env, tmpHome)
	}
	if !exists(m.ocLink + "/skills/gentle-skill/SKILL.md") {
		t.Error("stock output must land in the real root through the link")
	}
	if strings.Contains(joined(r), "notice") || strings.Contains(joined(r), "discarded 0") {
		t.Errorf("report:\n%s", joined(r))
	}
}

func TestOpenCodeDirectLayoutForRootsNamedOpencodeReportsStraysNextToRoot(t *testing.T) {
	m := newMulti(t)
	m.set("FAKE_SIBLING", "go-telemetry.txt")
	r := m.one("oc-direct")
	if r.Status != StatusOK {
		t.Fatalf("%s", joined(r))
	}
	env := m.recordEnv()
	parent := canon(t, filepath.Dir(m.ocDirect))
	if env["XDG_CONFIG_HOME"] != parent || env["ROOT"] != filepath.Join(parent, "opencode") {
		t.Errorf("env=%v", env)
	}
	if out := joined(r); !strings.Contains(out, "notice: new entries next to the profile root") || !strings.Contains(out, "go-telemetry.txt") {
		t.Errorf("a new entry next to the root must be reported:\n%s", out)
	}
}

func TestOpenCodeDefaultProfileIgnoresAmbientXDGConfigHome(t *testing.T) {
	m := newMulti(t)
	m.set("XDG_CONFIG_HOME", "/elsewhere")
	if r := m.one("oc-main"); r.Status != StatusOK {
		t.Fatalf("%s", joined(r))
	}
	if env := m.recordEnv(); env["XDG_CONFIG_HOME"] != "" || env["ROOT"] != filepath.Clean(m.ocMain) {
		t.Errorf("env=%v", env)
	}
}

func TestAllowlistIsPerAgent(t *testing.T) {
	m := newMulti(t)
	m.set("FAKE_UNEXPECTED", ".gentle-ai/bin/opencode")
	if r := m.one("oc-link"); r.Status != StatusOK || !strings.Contains(joined(r), "discarded 2 global file(s)") {
		t.Errorf("opencode may leave its launcher: %s", joined(r))
	}
	if r := m.one("cx-work"); r.Status != StatusFailed || !strings.Contains(r.Err.Error(), ".gentle-ai/bin/opencode") {
		t.Errorf("codex may not: %v", r.Err)
	}
}

func TestDefaultsOfEveryAgentRunFirstInConfigOrder(t *testing.T) {
	m := newMulti(t)
	rep, err := m.sync(SyncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range rep.Results {
		names = append(names, r.Name)
		if r.Status != StatusOK {
			t.Errorf("%s: %s", r.Name, joined(r))
		}
	}
	if got := strings.Join(names, ","); got != "cx-main,oc-main,cc-main,cx-work,oc-link,oc-direct" {
		t.Errorf("order=%s", got)
	}
}

func TestDryRunPassesTheAgentAndWritesNothingForCodexAndOpenCode(t *testing.T) {
	m := newMulti(t)
	wr(t, m.cxWork+"/AGENTS.md", "<!-- acme:core -->\nc\n<!-- /acme:core -->\n")
	rep, err := m.sync(SyncOptions{DryRun: true, Profiles: []string{"cx-work", "oc-link"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Results {
		if r.Status != StatusDryRun {
			t.Errorf("%s: %s", r.Name, joined(r))
		}
	}
	rec := strings.Join(m.records(), "\n")
	if !strings.Contains(rec, "ARGS=sync --agent codex --dry-run") || !strings.Contains(rec, "ARGS=sync --agent opencode --dry-run") {
		t.Errorf("record=%s", rec)
	}
}

func TestRewriteConfigRootPathsUsesTheAgentsStockRoot(t *testing.T) {
	m := newMulti(t)
	m.fixAppend("<!-- /gentle-ai:engram-protocol -->", "skills in ~/.codex/skills and ~/.config/opencode/skills\n<!-- /gentle-ai:engram-protocol -->")
	if r := m.one("cx-work"); r.Status != StatusOK {
		t.Fatal(joined(r))
	}
	got := rd(t, m.cxWork+"/AGENTS.md")
	if !strings.Contains(got, "skills in ~/.codex-work/skills and ~/.config/opencode/skills") {
		t.Errorf("codex rewrites only its own root:\n%s", got)
	}
}

func TestEnginePreflightErrorsNameTheAgent(t *testing.T) {
	m := newMulti(t)
	m.cfg.Profiles[0].Root = m.home + "/.codex-other"
	os.MkdirAll(m.cfg.Profiles[0].Root, 0o755)
	r := m.one("cx-main")
	if r.Status != StatusFailed || !strings.Contains(r.Err.Error(), "default codex profile root must be "+filepath.Clean(m.cxMain)) {
		t.Errorf("err=%v", r.Err)
	}
}

// wrongRoot is a driver whose isolation does not work.
type wrongRoot struct{ agents.Driver }

func (wrongRoot) StockRoot(string, func(string) string) string { return "/somewhere/else" }

func TestCheckIsolationRefusesARunThatWouldWriteElsewhere(t *testing.T) {
	root := t.TempDir()
	p := config.Profile{Name: "x", Agent: "wrong", Root: root, Driver: wrongRoot{}}
	err := checkIsolation(p, paths{root: root}, gaexecOptions(root))
	if err == nil || !strings.Contains(err.Error(), "would write to /somewhere/else, not to the profile root "+root) {
		t.Errorf("err=%v", err)
	}
}
