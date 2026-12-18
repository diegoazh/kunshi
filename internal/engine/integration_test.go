package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// realGentleAI returns the stock binary: $KUNSHI_GENTLE_AI, else the
// first gentle-ai on PATH; empty when neither exists.
func realGentleAI() string {
	if p := os.Getenv("KUNSHI_GENTLE_AI"); p != "" {
		return p
	}
	p, _ := exec.LookPath("gentle-ai")
	return p
}

// TestIntegrationRealGentleAI runs the real stock binary against an isolated
// temp HOME with a synthetic default and extra profile. Enable with
// KUNSHI_INTEGRATION=1. HOME, GENTLE_AI_HOME, XDG_* and TMPDIR all
// point into the temp dir; the real home is only stat'ed to prove it stayed
// untouched.
func TestIntegrationRealGentleAI(t *testing.T) {
	if os.Getenv("KUNSHI_INTEGRATION") != "1" {
		t.Skip("set KUNSHI_INTEGRATION=1 to run against the real gentle-ai")
	}
	realBinary := realGentleAI()
	if _, err := os.Stat(realBinary); err != nil {
		t.Skipf("gentle-ai binary %q not found (set KUNSHI_GENTLE_AI)", realBinary)
	}
	realHome, _ := os.UserHomeDir()
	watch := []string{realHome + "/.claude.json", realHome + "/.gentle-ai/state.json", realHome + "/.claude/CLAUDE.md", realHome + "/.config/gga/config"}
	mtimes := func() []time.Time {
		var out []time.Time
		for _, p := range watch {
			if st, err := os.Stat(p); err == nil {
				out = append(out, st.ModTime())
			} else {
				out = append(out, time.Time{})
			}
		}
		return out
	}
	before := mtimes()

	x := newT(t)
	// The synthetic native-review template does not match the real upstream
	// headings, so this test covers only the stock run and the CLAUDE.md filter.
	x.useConfig(strings.Replace(x.yamlFor(false), x.bin, realBinary, 1))
	for k := range x.environ {
		delete(x.environ, k)
	}
	integrationBase(x, filepath.Dir(realBinary))
	for k, v := range map[string]string{"XDG_CONFIG_HOME": x.home + "/.config", "XDG_DATA_HOME": x.home + "/.local/share", "XDG_STATE_HOME": x.home + "/.local/state", "XDG_CACHE_HOME": x.home + "/.cache", "TMPDIR": x.tmp} {
		x.set(k, v)
	}
	core := "<!-- acme:core -->\ncore text\n<!-- /acme:core -->\n"
	for _, r := range []string{x.personalRoot, x.workRoot} {
		wr(t, r+"/CLAUDE.md", core)
		wr(t, r+"/settings.json", oldSettings)
	}
	wr(t, x.workRoot+"/.claude.json", `{"userID":"SECRET-ID","mcpServers":{}}`)
	os.Remove(x.home + "/.gentle-ai/state.json")

	for round := 1; round <= 2; round++ {
		rep, err := x.sync(SyncOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("round %d gentle-ai version: %s", round, rep.GentleAIVersion)
		for _, r := range rep.Results {
			t.Logf("round %d %s: %s\n  %s\n  needs_review: %v", round, r.Name, r.Status, strings.Join(r.Lines, "\n  "), r.NeedsReview)
			if r.Status == StatusFailed {
				t.Fatalf("%s failed: %v", r.Name, r.Err)
			}
		}
	}
	for _, root := range []string{x.personalRoot, x.workRoot} {
		md := rd(t, root+"/CLAUDE.md")
		if strings.Contains(md, "gentle-ai:persona") || !strings.Contains(md, "acme:core") || !strings.Contains(md, "gentle-ai:engram-protocol") {
			t.Errorf("%s: CLAUDE.md not filtered as configured", root)
		}
		if !exists(root + "/skills/skill-registry/SKILL.md") {
			t.Errorf("%s: stock skills missing", root)
		}
	}
	// A dry-run with the real binary must write nothing anywhere in the temp tree.
	tree := func() string {
		var sb strings.Builder
		filepath.WalkDir(x.dir, func(p string, d os.DirEntry, err error) error {
			// telemetry*.json: gentle-ai updates its usage counters (observed to
			// land after the previous run returned); not profile content.
			if err == nil && !d.IsDir() && !strings.HasPrefix(filepath.Base(p), "telemetry.json") && !strings.HasPrefix(p, x.tmp+"/") && !strings.HasPrefix(p, x.state+"/last-sync") {
				info, _ := d.Info()
				sb.WriteString(p + " " + info.ModTime().String() + "\n")
			}
			return nil
		})
		return sb.String()
	}
	pre := tree()
	rep, err := x.sync(SyncOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Results {
		t.Logf("dry-run %s: %s\n  %s", r.Name, r.Status, strings.Join(r.Lines, "\n  "))
		if r.Status == StatusFailed {
			t.Errorf("dry-run %s failed: %v", r.Name, r.Err)
		}
	}
	if post := tree(); post != pre {
		t.Errorf("dry-run changed files:\n--- before\n%s--- after\n%s", pre, post)
	}
	cj := rd(t, x.workRoot+"/.claude.json")
	if !strings.Contains(cj, `"SECRET-ID"`) || !strings.Contains(cj, "context7") || strings.Contains(cj, `"engram"`) {
		t.Errorf("work .claude.json (engram plugin enabled, so no engram MCP): %s", cj)
	}
	if exists(x.home+"/.claude.json") != true {
		t.Error("default profile .claude.json is written by gentle-ai into HOME")
	}
	if !exists(x.state + "/gentle-ai-home/work/state.json") {
		t.Error("per-profile GENTLE_AI_HOME was not used")
	}
	if got := mtimes(); !equalTimes(got, before) {
		t.Errorf("real home was touched: before=%v after=%v", before, got)
	}
	// The real binary reports its version for the record.
	if out, err := exec.Command(realBinary, "version").Output(); err != nil || !strings.Contains(string(out), "gentle-ai") {
		t.Errorf("version: %q %v", out, err)
	}
}

// integrationBase sets the process environment the real programs need, on top
// of an otherwise empty one: PATH, and on Windows the variables its programs
// use in place of HOME and the XDG directories (USERPROFILE, APPDATA,
// LOCALAPPDATA, TEMP, TMP) and the system root, all pointing into the temp tree.
func integrationBase(x *tt, binDirs ...string) {
	if runtime.GOOS == "windows" {
		x.set("PATH", strings.Join(append(binDirs, filepath.Join(os.Getenv("SystemRoot"), "System32")), ";"))
		x.set("SystemRoot", os.Getenv("SystemRoot"))
		x.set("USERPROFILE", x.home)
		x.set("APPDATA", filepath.Join(x.home, "AppData", "Roaming"))
		x.set("LOCALAPPDATA", filepath.Join(x.home, "AppData", "Local"))
		x.set("TEMP", x.tmp)
		x.set("TMP", x.tmp)
		return
	}
	x.set("PATH", strings.Join(append([]string{"/usr/bin", "/bin"}, binDirs...), ":"))
}

// containsPath reports whether text holds one of the paths as it is written, or
// with the backslashes doubled the way a TOML basic string escapes them.
func containsPath(text string, paths ...string) bool {
	for _, p := range paths {
		if strings.Contains(text, p) || strings.Contains(text, strings.ReplaceAll(p, `\`, `\\`)) {
			return true
		}
	}
	return false
}

// realOpenCode returns the real `opencode` on the test process's PATH, or "".
// gentle-ai probes it (`opencode --version`) while syncing an OpenCode profile,
// so the OpenCode half of the integration test needs the real program.
func realOpenCode() string {
	p, _ := exec.LookPath("opencode")
	return p
}

func equalTimes(a, b []time.Time) bool {
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return len(a) == len(b)
}

const agentsIntegrationYAML = `
gentle_ai: %[1]s
profiles:
  - name: cx-main
    agent: codex
    root: %[2]s
    default: true
    post_rules: &rules
      instruction_file:
        keep_blocks: [acme:core, gentle-ai:engram-protocol]
        drop_blocks: [gentle-ai:persona, gentle-ai:orchestrator, gentle-ai:agent-routing, gentle-ai:remote-authorization]
        first_block: acme:core
  - name: cx-work
    agent: codex
    root: %[3]s
    post_rules: *rules
  - name: oc-main
    agent: opencode
    root: %[4]s
    default: true
    post_rules: *rules
  - name: oc-link
    agent: opencode
    root: %[5]s
    post_rules: *rules
  - name: oc-direct
    agent: opencode
    root: %[6]s
    post_rules: *rules
`

// TestIntegrationRealGentleAICodexAndOpenCode runs the real stock binary for
// Codex and OpenCode, default and extra profiles (OpenCode both with a linked
// and with a direct XDG layout), in an isolated temp HOME. Enable with
// KUNSHI_INTEGRATION=1.
func TestIntegrationRealGentleAICodexAndOpenCode(t *testing.T) {
	if os.Getenv("KUNSHI_INTEGRATION") != "1" {
		t.Skip("set KUNSHI_INTEGRATION=1 to run against the real gentle-ai")
	}
	realBinary := realGentleAI()
	if _, err := os.Stat(realBinary); err != nil {
		t.Skipf("gentle-ai binary %q not found (set KUNSHI_GENTLE_AI)", realBinary)
	}
	ocBin := realOpenCode()
	if ocBin == "" {
		t.Skip("the real `opencode` is not on PATH: gentle-ai runs `opencode --version` for OpenCode profiles, so this test needs the real OpenCode CLI installed (see README, Development)")
	}
	x := newT(t)
	cxMain, cxWork := x.home+"/.codex", x.home+"/.codex-work"
	ocMain, ocLink, ocDirect := x.home+"/.config/opencode", x.home+"/.oc-work", x.home+"/profiles/work/opencode"
	x.useConfig(fmt.Sprintf(agentsIntegrationYAML, realBinary, cxMain, cxWork, ocMain, ocLink, ocDirect))
	for k := range x.environ {
		delete(x.environ, k)
	}
	integrationBase(x, filepath.Dir(realBinary), filepath.Dir(ocBin))
	for k, v := range map[string]string{"XDG_CONFIG_HOME": x.home + "/.config", "XDG_DATA_HOME": x.home + "/.local/share", "XDG_STATE_HOME": x.home + "/.local/state", "XDG_CACHE_HOME": x.home + "/.cache", "TMPDIR": x.tmp} {
		x.set(k, v)
	}
	core := "<!-- acme:core -->\ncore text\n<!-- /acme:core -->\n"
	roots := []string{cxMain, cxWork, ocMain, ocLink, ocDirect}
	for _, r := range roots {
		wr(t, r+"/AGENTS.md", core)
	}
	os.Remove(x.home + "/.gentle-ai/state.json")

	for round := 1; round <= 2; round++ {
		rep, err := x.sync(SyncOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rep.Results {
			t.Logf("round %d %s: %s\n  %s\n  needs_review: %v", round, r.Name, r.Status, strings.Join(r.Lines, "\n  "), r.NeedsReview)
			if r.Status == StatusFailed {
				t.Fatalf("%s failed: %v", r.Name, r.Err)
			}
			if round == 2 && !strings.Contains(joined(r), "no changes; backup removed") {
				t.Errorf("%s: a second sync must change nothing", r.Name)
			}
		}
	}
	for _, root := range roots {
		md := rd(t, root+"/AGENTS.md")
		if strings.Contains(md, "gentle-ai:persona") || !strings.Contains(md, "acme:core") || !strings.Contains(md, "gentle-ai:engram-protocol") {
			t.Errorf("%s: AGENTS.md not filtered as configured", root)
		}
		if !exists(root + "/skills/skill-registry/SKILL.md") {
			t.Errorf("%s: stock skills missing", root)
		}
	}
	for _, root := range []string{cxMain, cxWork} {
		toml := rd(t, root+"/config.toml")
		if !containsPath(toml, canon(t, root), root) || containsPath(toml, filepath.Join(x.tmp, tempPrefix), filepath.Join(canon(t, x.tmp), tempPrefix)) {
			t.Errorf("%s: config.toml must point at the real root, never a temporary HOME:\n%s", root, toml)
		}
	}
	for _, root := range []string{ocLink, ocDirect, ocMain} {
		if !exists(root + "/opencode.json") {
			t.Errorf("%s: opencode.json missing", root)
		}
	}
	if ents, _ := os.ReadDir(filepath.Dir(ocDirect)); len(ents) != 1 {
		t.Errorf("the direct XDG layout must leave nothing next to the root: %v", ents)
	}
	if leftovers, _ := filepath.Glob(x.tmp + "/kunshi-*"); len(leftovers) != 0 {
		t.Errorf("temporary HOMEs left behind: %v", leftovers)
	}
}
