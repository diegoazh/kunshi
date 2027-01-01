package claudecode

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
)

// rfx is a Claude profile on disk with the golden native_review rules.
type rfx struct {
	t                          *testing.T
	home, root, state, target  string
	profile                    agents.Profile
	rules                      *rules
	settings, claudeJSON, tmpl string
}

func newRfx(t *testing.T, post string) *rfx {
	t.Helper()
	home := t.TempDir()
	x := &rfx{t: t, home: home, root: filepath.Join(home, ".claude"), state: filepath.Join(home, "state")}
	x.profile = agents.Profile{Name: "personal", Root: x.root, Home: home, Default: true}
	x.settings, x.claudeJSON = filepath.Join(x.root, "settings.json"), filepath.Join(home, ".claude.json")
	x.target = filepath.Join(home, ".claude", "rules", "native-review.md")
	x.tmpl = filepath.Join(home, ".config", "kunshi", "templates", "native-review.md")
	x.write(x.tmpl, mustRead(t, "testdata/native-review.template.md"))
	if post == "" {
		post = mustRead(t, "testdata/rules.test.yaml")
	}
	x.rules = parseRules(t, home, post)
	return x
}

func (x *rfx) write(p, c string) {
	x.t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		x.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
		x.t.Fatal(err)
	}
}

func (x *rfx) read(p string) string { return mustRead(x.t, p) }

func (x *rfx) ctx(instruction string) agents.RuleCtx {
	return agents.RuleCtx{Profile: x.profile, StateDir: x.state, Write: true, Instruction: instruction}
}

const (
	settingsWithPlugin = `{"enabledPlugins":{"engram@engram":true},"hooks":{"a":1},"permissions":{"allow":["x"]}}`
	stateWithEngram    = `{"mcpServers":{"engram":{"command":"e"},"context7":{"command":"c"}}}`
)

func TestAfterAppliesOutputStyleInWriteAndPlanModes(t *testing.T) {
	x := newRfx(t, "output_style: Concise")
	x.write(x.settings, `{"a":1}`)
	plan := x.ctx("")
	plan.Write = false
	if out, err := x.rules.After(plan); err != nil || !strings.Contains(strings.Join(out.Lines, "\n"), "output_style: would set to Concise") || strings.Contains(x.read(x.settings), "Concise") {
		t.Fatalf("plan: %v %v", out, err)
	}
	if out, err := x.rules.After(x.ctx("")); err != nil || !strings.Contains(strings.Join(out.Lines, "\n"), "output_style: set to Concise") || !strings.Contains(x.read(x.settings), `"outputStyle": "Concise"`) {
		t.Fatalf("write: %v %v", out, err)
	}
	if out, _ := x.rules.After(x.ctx("")); !strings.Contains(strings.Join(out.Lines, "\n"), "output_style: Concise already set") {
		t.Errorf("idempotent: %v", out)
	}
	x.write(x.settings, "not json")
	if _, err := x.rules.After(x.ctx("")); err == nil || !strings.Contains(err.Error(), "output_style") {
		t.Errorf("invalid settings: %v", err)
	}
}

func TestAfterMCPGuardRemovesPluginDuplicates(t *testing.T) {
	x := newRfx(t, "drop_mcp_duplicated_by_plugins: true")
	x.write(x.settings, settingsWithPlugin)
	x.write(x.claudeJSON, stateWithEngram)
	plan := x.ctx("")
	plan.Write = false
	if out, _ := x.rules.After(plan); !strings.Contains(strings.Join(out.Lines, "\n"), "mcp_guard: would remove engram") || !strings.Contains(x.read(x.claudeJSON), "engram") {
		t.Errorf("plan: %v", out)
	}
	if d := x.rules.Drift(x.ctx("")); len(d) != 1 || !strings.Contains(d[0], "engram is set up twice: on its own and by the plugin engram@engram") {
		t.Errorf("drift=%v", d)
	}
	if out, err := x.rules.After(x.ctx("")); err != nil || !strings.Contains(strings.Join(out.Lines, "\n"), "mcp_guard: removed engram") || strings.Contains(x.read(x.claudeJSON), `"engram"`) {
		t.Fatalf("write: %v %v", out, err)
	}
	if out, _ := x.rules.After(x.ctx("")); !strings.Contains(strings.Join(out.Lines, "\n"), "mcp_guard: no duplicates") {
		t.Errorf("clean: %v", out)
	}
	x.write(x.settings, `{"enabledPlugins":"x"}`)
	if _, err := x.rules.After(x.ctx("")); err == nil || !strings.Contains(err.Error(), "mcp_guard") {
		t.Errorf("bad enabledPlugins: %v", err)
	}
	if d := x.rules.Drift(x.ctx("")); len(d) != 0 {
		t.Errorf("an unreadable settings file is not drift here: %v", d)
	}
}

func TestMCPGuardUsesAConfiguredPluginMap(t *testing.T) {
	x := newRfx(t, "drop_mcp_duplicated_by_plugins: true")
	x.rules.plugins = map[string]string{"context7": "ctx@x"}
	x.write(x.settings, `{"enabledPlugins":{"ctx@x":true,"engram@engram":true}}`)
	x.write(x.claudeJSON, stateWithEngram)
	out, _ := x.rules.After(x.ctx(""))
	if !strings.Contains(strings.Join(out.Lines, "\n"), "removed context7") || !strings.Contains(x.read(x.claudeJSON), `"engram"`) {
		t.Errorf("out=%v\n%s", out, x.read(x.claudeJSON))
	}
}

func TestDriftReportsOutputStyleAndNativeReviewTarget(t *testing.T) {
	x := newRfx(t, "")
	x.write(x.settings, `{"outputStyle":"Other"}`)
	d := strings.Join(x.rules.Drift(x.ctx("")), "\n")
	if !strings.Contains(d, "the output style is not Concise") || !strings.Contains(d, "your review rules file does not exist yet") {
		t.Errorf("drift=%s", d)
	}
}

func TestVerifyChecksJSONAndReportsGuardedKeysThatChanged(t *testing.T) {
	x := newRfx(t, "output_style: X")
	x.write(x.settings, settingsWithPlugin)
	x.write(x.claudeJSON, stateWithEngram)
	m, err := backup.Create(x.state, "personal", time.Unix(0, 0), []backup.Target{{Path: x.settings}}, "v")
	if err != nil {
		t.Fatal(err)
	}
	rc := x.ctx("")
	rc.Manifest = m
	if out, err := x.rules.Verify(rc); err != nil || len(out.Lines)+len(out.Notices) != 0 {
		t.Fatalf("unchanged: %v %v", out, err)
	}
	x.write(x.settings, `{"enabledPlugins":{},"hooks":{"a":1},"permissions":{"allow":["x"]},"outputStyle":"X"}`)
	out, err := x.rules.Verify(rc)
	if err != nil || len(out.Notices) != 1 || !strings.Contains(out.Notices[0].Text, "settings.json enabledPlugins was changed by gentle-ai") {
		t.Errorf("notices=%v err=%v", out.Notices, err)
	}
	rc.Manifest = nil
	if out, err := x.rules.Verify(rc); err != nil || len(out.Lines)+len(out.Notices) != 0 {
		t.Errorf("no manifest: %v %v", out, err)
	}
	x.write(x.claudeJSON, "[]")
	if _, err := x.rules.Verify(rc); err == nil || !strings.Contains(err.Error(), ".claude.json") {
		t.Errorf("state not an object: %v", err)
	}
	x.write(x.settings, "nope")
	if _, err := x.rules.Verify(rc); err == nil || !strings.Contains(err.Error(), "settings.json") {
		t.Errorf("settings invalid: %v", err)
	}
}

func TestBeforeRegeneratesNativeReviewFromTheUnfilteredInstructionFile(t *testing.T) {
	x := newRfx(t, "")
	unf := mustRead(t, "testdata/CLAUDE.unfiltered.md")
	plan := x.ctx(unf)
	plan.Write = false
	if out, err := x.rules.Before(plan); err != nil || !strings.Contains(strings.Join(out.Lines, "\n"), "native_review: would write "+x.target) {
		t.Fatalf("plan: %v %v", out, err)
	}
	if _, err := os.Stat(x.target); err == nil {
		t.Fatal("a plan must not write")
	}
	out, err := x.rules.Before(x.ctx(unf))
	if err != nil || !strings.Contains(strings.Join(out.Lines, "\n"), "native_review: wrote "+x.target) {
		t.Fatalf("write: %v %v", out, err)
	}
	if x.read(x.target) != mustRead(t, "testdata/native-review.installed.md") {
		t.Error("not regenerated byte-for-byte")
	}
	if _, err := os.Stat(snapshotPath(x.ctx(""))); err != nil {
		t.Errorf("the upstream snapshot must be stored: %v", err)
	}
	if out, _ := x.rules.Before(x.ctx(unf)); !strings.Contains(strings.Join(out.Lines, "\n"), "native_review: unchanged") {
		t.Errorf("second run: %v", out)
	}
}

func TestBeforeNewUpstreamHeadingIsANoticeAndStillRegenerates(t *testing.T) {
	x := newRfx(t, "")
	x.write(x.target, "previous\n")
	changed := strings.Replace(mustRead(t, "testdata/CLAUDE.unfiltered.md"), "### Safety\n", "### Brand New Section\n\ntext\n\n### Safety\n", 1)
	out, err := x.rules.Before(x.ctx(changed))
	if err != nil || len(out.Notices) != 1 || out.Notices[0].Subject != "Brand New Section" || x.read(x.target) == "previous\n" {
		t.Fatalf("out=%v err=%v", out, err)
	}
}

// The directory of the regenerated file cannot be created (its parent accepts
// no new entries): the run fails with that error and writes nothing.
func TestBeforeFailsWhenTheDirectoryOfTheNativeReviewCannotBeCreated(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a permission the account would ignore")
	}
	x := newRfx(t, "")
	if err := os.MkdirAll(x.root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(x.root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(x.root, 0o755) })
	_, err := x.rules.Before(x.ctx(mustRead(t, "testdata/CLAUDE.unfiltered.md")))
	if err == nil || !strings.Contains(err.Error(), "rules") {
		t.Fatalf("the failure to create the directory must be reported: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(x.target)); err == nil {
		t.Error("no directory may have been created")
	}
}

func TestBeforeKeepsTheTargetWhenItCannotRegenerate(t *testing.T) {
	x := newRfx(t, "")
	unf := mustRead(t, "testdata/CLAUDE.unfiltered.md")
	if _, err := x.rules.Before(x.ctx("<!-- unbalanced -->\n")); err == nil || !strings.Contains(err.Error(), "native_review") {
		t.Errorf("bad markers: %v", err)
	}
	x.write(x.target, "mine\n")
	kept := func(name string, rc agents.RuleCtx, want string) {
		t.Helper()
		out, err := x.rules.Before(rc)
		var text []string
		for _, n := range out.Notices {
			text = append(text, n.Text)
		}
		if err != nil || !strings.Contains(strings.Join(text, "\n"), want) || x.read(x.target) != "mine\n" {
			t.Errorf("%s: %v %v", name, out, err)
		}
	}
	kept("no source block", x.ctx("nothing here\n"), "was left as it is")
	x.write(x.tmpl, "# T\n\n<!-- upstream:Nope -->\n")
	kept("heading gone", x.ctx(unf), "Nope")
	x.write(x.tmpl, mustRead(t, "testdata/native-review.template.md"))
	x.rules.NativeReview.ForbiddenPhrases = []string{"Pick lenses"}
	x.write(x.tmpl, "<!-- upstream:Lens selection -->\n")
	kept("forbidden phrase", x.ctx(unf), "forbidden phrase")
	x.rules.NativeReview.ForbiddenPhrases = nil
	x.write(x.tmpl, mustRead(t, "testdata/native-review.template.md"))
	// accept and dry-run fall back to the stored block; a sync stores an empty one.
	if _, err := x.rules.Before(x.ctx(unf)); err != nil {
		t.Fatal(err)
	}
	snap := x.ctx("nothing here\n")
	snap.UseSnapshot = true
	if out, err := x.rules.Before(snap); err != nil || !strings.Contains(strings.Join(out.Lines, "\n"), "native_review: unchanged") {
		t.Errorf("the snapshot is a fallback when asked to use it: %v %v", out, err)
	}
	if err := os.Remove(x.tmpl); err != nil {
		t.Fatal(err)
	}
	if _, err := x.rules.Before(x.ctx(unf)); err == nil || !strings.Contains(err.Error(), "template") {
		t.Errorf("no template: %v", err)
	}
	dry := x.ctx("<!-- unbalanced -->\n")
	dry.Write, dry.Dry = false, true
	if out, err := x.rules.Before(dry); err != nil || !strings.Contains(strings.Join(out.Lines, "\n"), "cannot check") {
		t.Errorf("dry-run without a source: %v %v", out, err)
	}
}

func TestNativeDriftComparesWithTheLastSnapshot(t *testing.T) {
	x := newRfx(t, "")
	unf := mustRead(t, "testdata/CLAUDE.unfiltered.md")
	if _, err := x.rules.Before(x.ctx(unf)); err != nil {
		t.Fatal(err)
	}
	if d := x.rules.Drift(x.ctx("")); strings.Contains(strings.Join(d, "\n"), "review rules") {
		t.Errorf("no drift expected: %v", d)
	}
	x.write(x.target, "hand edited\n")
	if d := strings.Join(x.rules.Drift(x.ctx("")), "\n"); !strings.Contains(d, "your review rules file is not what kunshi would write now") {
		t.Errorf("drift=%s", d)
	}
	if err := os.Remove(x.tmpl); err != nil {
		t.Fatal(err)
	}
	if d := strings.Join(x.rules.Drift(x.ctx("")), "\n"); !strings.Contains(d, "your wording of the review rules cannot be read") {
		t.Errorf("drift=%s", d)
	}
	if err := os.RemoveAll(x.state); err != nil {
		t.Fatal(err)
	}
	if d := strings.Join(x.rules.Drift(x.ctx("")), "\n"); strings.Contains(d, "template") || strings.Contains(d, "differs") {
		t.Errorf("never synced: nothing to compare with, got %s", d)
	}
}

func TestPlanAcceptRecordsNewHeadingsAndChangedHashesAndAppliesThem(t *testing.T) {
	x := newRfx(t, "")
	changed := strings.Replace(mustRead(t, "testdata/CLAUDE.unfiltered.md"), "### Safety\n", "### Brand New Section\n\ntext\n\n### Safety\n", 1)
	changed = strings.Replace(changed, "Pick lenses by consequence, never by file count.", "Pick lenses by consequence, never by file count. NEW.", 1)
	rc := x.ctx(changed)
	rc.UseSnapshot = true
	plan, err := x.rules.PlanAccept(rc)
	if err != nil {
		t.Fatal(err)
	}
	d := strings.Join(plan.Describe(), "\n")
	if !strings.Contains(d, `accepted: native_review ignored_upstream_sections += "Brand New Section"`) || !strings.Contains(d, `accepted: native_review adapted "Lens selection" now records upstream hash`) {
		t.Errorf("describe=%s", d)
	}
	var doc yamlDoc
	doc.parse(t, mustRead(t, "testdata/rules.test.yaml"))
	if err := plan.Apply(doc.root); err != nil {
		t.Fatal(err)
	}
	out := doc.String(t)
	if !strings.Contains(out, "Brand New Section") || strings.Count(out, "upstream_sha256") != 4 || strings.Contains(out, "2b4426ba9986ff6ac98bd7b0bea2e5ef23caf61d162b972ae44d0c6f24fe2e54") {
		t.Errorf("applied:\n%s", out)
	}
}

func TestPlanAcceptErrorsAndApplyErrors(t *testing.T) {
	x := newRfx(t, "")
	unf := mustRead(t, "testdata/CLAUDE.unfiltered.md")
	if _, err := x.rules.PlanAccept(x.ctx("<!-- unbalanced -->\n")); err == nil || !strings.Contains(err.Error(), "native_review") {
		t.Errorf("bad source: %v", err)
	}
	if err := os.Remove(x.tmpl); err != nil {
		t.Fatal(err)
	}
	if _, err := x.rules.PlanAccept(x.ctx(unf)); err == nil || !strings.Contains(err.Error(), "template") {
		t.Errorf("no template: %v", err)
	}
	x.write(x.tmpl, "# T\n\n<!-- upstream:Nope -->\n")
	if plan, err := x.rules.PlanAccept(x.ctx(unf)); err != nil || plan == nil {
		t.Errorf("a template that does not fit still records what it can: %v", err)
	}
	// Apply against configs that lack what the plan edits.
	p := &acceptPlan{ignored: []string{"x"}}
	var doc yamlDoc
	doc.parse(t, "output_style: X\n")
	if err := p.Apply(doc.root); err == nil || !strings.Contains(err.Error(), "no native_review rule") {
		t.Errorf("no native_review: %v", err)
	}
	p = &acceptPlan{hashes: map[string]string{"Missing": "h"}, order: []string{"Missing"}}
	doc.parse(t, "native_review: {target: /t}\n")
	if err := p.Apply(doc.root); err == nil || !strings.Contains(err.Error(), `adapted section "Missing" not found`) {
		t.Errorf("missing adapted: %v", err)
	}
	doc.parse(t, "native_review:\n  adapted_sections:\n    - heading: Missing\n")
	if err := p.Apply(doc.root); err == nil || !strings.Contains(err.Error(), "has no upstream_sha256") {
		t.Errorf("no hash key: %v", err)
	}
}

// The directory that holds a regenerated review-rules file is created private
// when it is missing and left alone when it exists.
func TestNativeReviewCreatesAMissingParentDirectoryPrivately(t *testing.T) {
	x := newRfx(t, "")
	unf := mustRead(t, "testdata/CLAUDE.unfiltered.md")
	if err := os.MkdirAll(x.root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(x.root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := x.rules.Before(x.ctx(unf)); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if st, err := os.Stat(filepath.Dir(x.target)); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("%s: %v %v, want 0700", filepath.Dir(x.target), st, err)
	}
	if st, _ := os.Stat(x.root); st.Mode().Perm() != 0o755 {
		t.Errorf("an existing directory must not change: %v", st.Mode().Perm())
	}
}

// Object key order says nothing about a settings value; array order does.
func TestVerifyIgnoresKeyOrderButNotARealSettingsChange(t *testing.T) {
	x := newRfx(t, "output_style: X")
	x.write(x.claudeJSON, stateWithEngram)
	x.write(x.settings, `{"hooks":{"a":1,"b":{"c":1,"d":2}},"permissions":{"allow":["x","y"]},"enabledPlugins":{"p":true}}`)
	m, err := backup.Create(x.state, "personal", time.Unix(0, 0), []backup.Target{{Path: x.settings}}, "v")
	if err != nil {
		t.Fatal(err)
	}
	rc := x.ctx("")
	rc.Manifest = m
	x.write(x.settings, `{ "enabledPlugins": {"p": true}, "permissions": {"allow": ["x", "y"]}, "hooks": {"b": {"d": 2, "c": 1}, "a": 1} }`)
	if out, err := x.rules.Verify(rc); err != nil || len(out.Notices) != 0 {
		t.Errorf("reordered keys: notices=%v err=%v", out.Notices, err)
	}
	x.write(x.settings, `{"hooks":{"a":1,"b":{"c":1,"d":3}},"permissions":{"allow":["y","x"]},"enabledPlugins":{"p":true}}`)
	out, err := x.rules.Verify(rc)
	if err != nil || len(out.Notices) != 2 || out.Notices[0].Subject != "hooks" || out.Notices[1].Subject != "permissions" {
		t.Errorf("real change: notices=%v err=%v", out.Notices, err)
	}
}
