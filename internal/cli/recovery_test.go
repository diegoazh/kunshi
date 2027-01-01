package cli

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/engine"
	"github.com/diegoazh/kunshi/internal/fsutil"
)

// With an answer that would delete the user's text, Enter alone keeps it.
func TestEnterNeverDeletesText(t *testing.T) {
	const both = "## Rule\n\ntheirs\n\n## Gone\n\ngone words\n"
	for _, c := range []struct{ template, adapted, keep string }{
		{"## Rule\n\nmy words\n\n<!-- upstream:Gone -->\n", "Rule", "gone words"},
		{"<!-- upstream:Rule -->\n\n## Gone\n\nmy own words\n", "Gone", "my own words"},
	} {
		x := newFx(t)
		tpl := x.dir + "/tpl.md"
		os.WriteFile(tpl, []byte(c.template), 0o644)
		block := func(body string) {
			os.WriteFile(x.dir+"/claude.md", []byte(claudeMD+"<!-- gentle-ai:orchestrator -->\n"+body+"<!-- /gentle-ai:orchestrator -->\n"), 0o644)
		}
		block(both)
		// Rule is recorded as it is now; Gone as something else.
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte("## Rule\n\ntheirs\n")))
		if c.adapted == "Gone" {
			hash = strings.Repeat("0", 64)
		}
		os.WriteFile(x.cfg, []byte(strings.Replace(x.config(), "drop_blocks: [gentle-ai:persona]", "drop_blocks: [gentle-ai:persona, gentle-ai:orchestrator]", 1)+
			"      native_review:\n        target: '"+x.dir+"/out.md'\n        template: '"+tpl+"'\n        source_block: gentle-ai:orchestrator\n"+
			"        adapted_sections:\n          - {heading: "+c.adapted+", upstream_sha256: "+hash+"}\n"), 0o644)
		x.run("sync", "--config", x.cfg)
		block("## Rule\n\ntheirs\n")
		x.run("sync", "--config", x.cfg)
		// The part gentle-ai removed is the only question.
		code, out, errw := x.review(enter)
		b, _ := os.ReadFile(tpl)
		if code != 0 || !strings.Contains(string(b), c.keep) {
			t.Errorf("%d\n%s%s\ntemplate:\n%s", code, out, errw, b)
		}
	}
}

// A profile command finishes a review that was cut short before it edits the
// settings.
func TestProfileCommandsFinishAnInterruptedReviewFirst(t *testing.T) {
	x := pendingFx(t)
	fsutil.BeforeWrite = func(path string) {
		if path == x.cfg {
			panic("killed")
		}
	}
	func() {
		defer func() { recover(); fsutil.BeforeWrite = nil }()
		x.review(enter, enter)
	}()
	journal := x.dir + "/state/review-pending.json"
	if _, err := os.Stat(journal); err != nil {
		t.Fatal("no journal", err)
	}
	code, out, errw := x.run("profile", "rename", "--config", x.cfg, "personal", "home")
	if _, err := os.Stat(journal); err == nil || code != 0 || !strings.Contains(out, "finished saving") {
		t.Errorf("%d %s %s", code, out, errw)
	}
	if !strings.Contains(x.config(), "gentle-ai:alpha") || !strings.Contains(x.config(), "name: home") {
		t.Errorf("answers lost:\n%s", x.config())
	}
}

// While an interrupted review cannot be finished, a profile command changes
// nothing.
func TestProfileCommandsWaitForAReviewThatCannotBeFinished(t *testing.T) {
	x := pendingFx(t)
	broken, journal := x.dir+"/broken.yaml", x.dir+"/state/review-pending.json"
	os.WriteFile(broken, []byte("not: [valid"), 0o600)
	data, _ := json.Marshal(map[string]string{"config": broken})
	os.WriteFile(journal, data, 0o600)
	before := x.config()
	code, out, errw := x.run("profile", "rename", "--config", x.cfg, "personal", "home")
	if code != 1 || x.config() != before || !strings.Contains(out, "your settings have a problem") || !strings.Contains(errw, "has to be finished first") {
		t.Errorf("%d %s %s", code, out, errw)
	}
}

// Sync does not ask for a look at what review has nothing to ask about.
func TestSyncDoesNotAskForALookAtNothing(t *testing.T) {
	x := newFx(t)
	tpl := x.dir + "/tpl.md"
	os.WriteFile(tpl, []byte("## Rule\n\nmy words\n"), 0o644)
	os.WriteFile(x.dir+"/claude.md", []byte(claudeMD+"<!-- gentle-ai:orchestrator -->\n## Rule\n\ntheirs\n<!-- /gentle-ai:orchestrator -->\n"), 0o644)
	os.WriteFile(x.cfg, []byte(strings.Replace(x.config(), "drop_blocks: [gentle-ai:persona]", "drop_blocks: [gentle-ai:persona, gentle-ai:orchestrator]", 1)+"      native_review:\n        target: '"+x.dir+"/out.md'\n        template: '"+tpl+"'\n        source_block: gentle-ai:mistyped\n"+
		"        adapted_sections:\n          - {heading: Rule, upstream_sha256: "+strings.Repeat("0", 64)+"}\n"), 0o644)
	for range 2 {
		_, out, errw := x.run("sync", "--config", x.cfg)
		if strings.Contains(out, "need") || strings.Contains(out, "to review") {
			t.Errorf("%s%s", out, errw)
		}
	}
	if _, out, _ := x.run("status", "--config", x.cfg); strings.Contains(out, "a look") {
		t.Error(out)
	}
}

// An answer left out for another is said with its reason, apart from those that
// changed meanwhile.
func TestNotAppliedAnswersSayWhy(t *testing.T) {
	var out strings.Builder
	printNotApplied(&out, []engine.Item{
		{Profiles: []string{"work"}, Question: agents.Question{Text: "first"}, Why: "another answer was applied"},
		{Profiles: []string{"personal"}, Question: agents.Question{Text: "second"}},
	})
	for _, w := range []string{"Not applied, work: first\n  Because another answer was applied.", "changed while you were answering", "personal: second"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("lacks %q:\n%s", w, out.String())
		}
	}
	out.Reset()
	if printNotApplied(&out, nil); out.Len() != 0 {
		t.Error(out.String())
	}
}
