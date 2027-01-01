package claudecode

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
)

const oldRule = "## Entry rule\n\nstart here\n\nkeep going\n\nstop there\n"

// rv is a profile whose template adapted the "Entry rule" of oldRule.
type rv struct {
	t        *testing.T
	x        *rfx
	template string
	r        *rules
}

func newRv(t *testing.T, mine string) *rv {
	t.Helper()
	x := newRfx(t, "")
	v := &rv{t: t, x: x, template: filepath.Join(x.state, "..", "tpl", "rules.md")}
	v.x.write(v.template, "# Mine\n\n"+mine+"\n<!-- upstream:Lifecycle -->\n")
	v.r = parseRules(t, x.home, "native_review:\n  target: "+yq(filepath.Join(x.root, "rules.md"))+"\n  template: "+yq(v.template)+
		"\n  source_block: gentle-ai:orchestrator\n  adapted_sections:\n    - {heading: Entry rule, upstream_sha256: "+hashText(oldRule)+"}\n")
	return v
}

func yq(s string) string { return "'" + s + "'" }

func block(sections ...string) string {
	return "<!-- gentle-ai:orchestrator -->\n" + strings.Join(sections, "\n") + "<!-- /gentle-ai:orchestrator -->\n"
}

const lifecycle = "## Lifecycle\n\nliving\n"

func (v *rv) ctx(instr string, write bool) agents.RuleCtx {
	rc := v.x.ctx(instr)
	rc.Write, rc.UseSnapshot = write, !write
	return rc
}

// sync runs what a sync does with the block, so its texts are remembered.
func (v *rv) sync(instr string) {
	v.t.Helper()
	if _, err := v.r.Before(v.ctx(instr, true)); err != nil {
		v.t.Fatal(err)
	}
}

func (v *rv) questions(instr string) []agents.Question {
	v.t.Helper()
	q, err := v.r.Questions(v.ctx(instr, false))
	if err != nil {
		v.t.Fatal(err)
	}
	return q
}

// answer stages one answer and returns the template and post_rules after it.
func (v *rv) answer(instr string, q agents.Question, c agents.Choice) (string, string) {
	v.t.Helper()
	staged := map[string][]byte{}
	edit, err := v.r.Answer(v.ctx(instr, false), q, c, staged)
	if err != nil {
		v.t.Fatal(err)
	}
	var d yamlDoc
	d.parse(v.t, "native_review:\n  adapted_sections:\n    - {heading: Entry rule, upstream_sha256: old}\n")
	if edit != nil {
		if err := edit(d.root); err != nil {
			v.t.Fatal(err)
		}
	}
	tpl, ok := staged[v.template]
	if !ok {
		tpl, _ = os.ReadFile(v.template)
	}
	return string(tpl), d.String(v.t)
}

func TestUnchangedUpstreamAsksNothing(t *testing.T) {
	v := newRv(t, oldRule)
	v.sync(block(oldRule, lifecycle))
	if q := v.questions(block(oldRule, lifecycle)); len(q) != 0 {
		t.Errorf("questions=%+v", q)
	}
}

func TestAChangeAwayFromMyLinesIsMergedOnYes(t *testing.T) {
	mine := "## Entry rule\n\nstart with me\n\nkeep going\n\nstop there\n"
	v := newRv(t, mine)
	v.sync(block(oldRule, lifecycle))
	now := block(strings.Replace(oldRule, "stop there", "stop here", 1), lifecycle)
	v.sync(now)
	q := v.questions(now)
	if len(q) != 1 || q[0].Kind != agents.NoticeSection || q[0].Subject != "Entry rule" || q[0].Both != nil || q[0].Yes == "" || q[0].No == "" {
		t.Fatalf("questions=%+v", q)
	}
	if !slices.Contains(q[0].Diff, "- stop there") || !slices.Contains(q[0].Diff, "+ stop here") {
		t.Errorf("diff=%q", q[0].Diff)
	}
	for _, bad := range []string{"native_review", "upstream", "template", "sha"} {
		if strings.Contains(strings.ToLower(q[0].Text+q[0].Yes+q[0].No), bad) {
			t.Errorf("internal name %q in %q", bad, q[0].Text)
		}
	}
	tpl, cfg := v.answer(now, q[0], agents.ChoiceYes)
	if tpl != "# Mine\n\n## Entry rule\n\nstart with me\n\nkeep going\n\nstop here\n\n<!-- upstream:Lifecycle -->\n" {
		t.Errorf("template=%q", tpl)
	}
	want := hashText(strings.Replace(oldRule, "stop there", "stop here", 1))
	if !strings.Contains(cfg, want) {
		t.Errorf("cfg=%s", cfg)
	}
	tpl, cfg = v.answer(now, q[0], agents.ChoiceNo)
	if !strings.Contains(tpl, "stop there") || !strings.Contains(cfg, want) {
		t.Errorf("no: %q %s", tpl, cfg)
	}
}

func TestAConflictShowsBothVersions(t *testing.T) {
	v := newRv(t, "## Entry rule\n\nstart here\n\nkeep going\n\nstop whenever\n")
	v.sync(block(oldRule, lifecycle))
	now := block(strings.Replace(oldRule, "stop there", "stop here", 1), lifecycle)
	q := v.questions(now)
	if len(q) != 1 || q[0].Both == nil || !slices.Contains(q[0].Both.Mine, "stop whenever") || !slices.Contains(q[0].Both.Theirs, "stop here") {
		t.Fatalf("questions=%+v", q)
	}
	tpl, _ := v.answer(now, q[0], agents.ChoiceTheirs)
	if !strings.Contains(tpl, "stop here") || strings.Contains(tpl, "stop whenever") || !strings.Contains(tpl, "<!-- upstream:Lifecycle -->") {
		t.Errorf("template=%q", tpl)
	}
	if _, err := v.r.Answer(v.ctx(now, false), q[0], agents.ChoiceYes, map[string][]byte{}); err == nil {
		t.Error("a conflicting text must not be merged")
	}
}

// Without the text the user started from, nothing is merged.
func TestAnUnrecoverableOldTextShowsBothVersions(t *testing.T) {
	v := newRv(t, "## Entry rule\n\nstart with me\n\nkeep going\n\nstop there\n")
	now := block(strings.Replace(oldRule, "stop there", "stop here", 1), lifecycle)
	q := v.questions(now)
	if len(q) != 1 || q[0].Both == nil || !slices.Contains(q[0].Diff, "- start with me") {
		t.Fatalf("questions=%+v", q)
	}
}

func TestTheOldTextIsRecoveredFromABackup(t *testing.T) {
	v := newRv(t, "## Entry rule\n\nstart with me\n\nkeep going\n\nstop there\n")
	mod := filepath.Join(v.x.root, "gentle-ai", "rules.md")
	v.x.write(mod, oldRule)
	if _, err := backup.Create(v.x.state, "personal", time.Unix(0, 0), []backup.Target{{Path: mod}}, "v"); err != nil {
		t.Fatal(err)
	}
	v.x.write(mod, strings.Replace(oldRule, "stop there", "stop here", 1))
	q := v.questions(block(lifecycle))
	if len(q) != 1 || q[0].Both != nil || !slices.Contains(q[0].Diff, "- stop there") {
		t.Fatalf("questions=%+v", q)
	}
}

func TestCRLFTemplateStaysCRLF(t *testing.T) {
	v := newRv(t, "## Entry rule\n\nstart with me\n\nkeep going\n\nstop there\n")
	v.sync(block(oldRule, lifecycle))
	b, _ := os.ReadFile(v.template)
	v.x.write(v.template, strings.ReplaceAll(string(b), "\n", "\r\n"))
	now := strings.ReplaceAll(block(strings.Replace(oldRule, "stop there", "stop here", 1), lifecycle), "\n", "\r\n")
	q := v.questions(now)
	if len(q) != 1 || q[0].Both != nil {
		t.Fatalf("questions=%+v", q)
	}
	tpl, _ := v.answer(now, q[0], agents.ChoiceYes)
	if !strings.Contains(tpl, "stop here\r\n") || strings.Count(tpl, "\n") != strings.Count(tpl, "\r\n") {
		t.Errorf("template=%q", tpl)
	}
}

func TestANewPartIsAddedOrIgnored(t *testing.T) {
	v := newRv(t, oldRule)
	now := block(oldRule, lifecycle, "## Extra\n\nnew text\n")
	v.sync(now)
	q := v.questions(now)
	if len(q) != 1 || q[0].Kind != agents.NoticeHeading || q[0].Subject != "Extra" || !slices.Contains(q[0].Diff, "+ new text") {
		t.Fatalf("questions=%+v", q)
	}
	tpl, _ := v.answer(now, q[0], agents.ChoiceYes)
	if !strings.HasSuffix(tpl, "\n<!-- upstream-own:Extra -->\n") {
		t.Errorf("template=%q", tpl)
	}
	if _, cfg := v.answer(now, q[0], agents.ChoiceNo); !strings.Contains(cfg, "ignored_upstream_sections") || !strings.Contains(cfg, "Extra") {
		t.Errorf("cfg=%s", cfg)
	}
	v.r.NativeReview.ForbiddenPhrases = []string{"new text"}
	if q := v.questions(now); len(q) != 1 || q[0].Yes != "" || q[0].No == "" {
		t.Errorf("forbidden: %+v", q)
	}
}

// A file title that appears only because text moved to its own file is not new.
func TestMovedTextTitlesAreNotAsked(t *testing.T) {
	v := newRv(t, oldRule)
	v.x.write(filepath.Join(v.x.root, "gentle-ai", "rules.md"), "# Rules file\n\nSee below.\n\n## Lifecycle\n\nliving\n")
	now := block(oldRule)
	v.sync(now)
	if q := v.questions(now); len(q) != 0 {
		t.Errorf("questions=%+v", q)
	}
}

func TestARemovedPartIsDroppedOrKept(t *testing.T) {
	v := newRv(t, oldRule)
	v.sync(block(oldRule, lifecycle))
	now := block(lifecycle)
	q := v.questions(now)
	if len(q) != 1 || q[0].Kind != agents.NoticeSection || !slices.Contains(q[0].Diff, "- start here") {
		t.Fatalf("questions=%+v", q)
	}
	tpl, cfg := v.answer(now, q[0], agents.ChoiceYes)
	if tpl != "# Mine\n\n<!-- upstream:Lifecycle -->\n" || strings.Contains(cfg, "Entry rule") {
		t.Errorf("yes: %q %s", tpl, cfg)
	}
	_, cfg = v.answer(now, q[0], agents.ChoiceNo)
	if !strings.Contains(cfg, hashText("")) {
		t.Errorf("no: %s", cfg)
	}
	v.r.NativeReview.AdaptedSections[0].UpstreamSHA256 = hashText("")
	if q := v.questions(now); len(q) != 0 {
		t.Errorf("asked again: %+v", q)
	}
	out, err := v.r.Before(v.ctx(now, false))
	if err != nil || len(out.Notices) != 0 {
		t.Errorf("sync: %v %v", out.Notices, err)
	}
}

func TestMyVersionThatCannotBeFoundIsNotOverwritten(t *testing.T) {
	v := newRv(t, "## Renamed by me\n\ntext\n")
	now := block(strings.Replace(oldRule, "stop there", "stop here", 1), lifecycle)
	q := v.questions(now)
	if len(q) != 1 || q[0].Yes != "" || q[0].No == "" {
		t.Fatalf("questions=%+v", q)
	}
}

func TestAMalformedTemplateStopsTheReview(t *testing.T) {
	for name, content := range map[string]string{
		"garbled line":    oldRule + "<!-- upstream:Lifecycle\n",
		"unknown heading": oldRule + "<!-- upstream:Lifecycel -->\n",
		"not text":        "\xff\xfe\x00",
		"missing":         "",
	} {
		v := newRv(t, oldRule)
		v.sync(block(oldRule, lifecycle))
		v.x.write(v.template, content)
		if content == "" {
			if err := os.Remove(v.template); err != nil {
				t.Fatal(err)
			}
		}
		_, err := v.r.Questions(v.ctx(block(oldRule, lifecycle), false))
		var bad *agents.InputError
		if !errors.As(err, &bad) || bad.File != v.template || bad.Problem == "" {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

// A copied part that gentle-ai itself removed is not the user's mistake.
func TestAPartGentleAIRemovedDoesNotStopTheReview(t *testing.T) {
	v := newRv(t, oldRule)
	v.sync(block(oldRule, lifecycle))
	v.sync(block(oldRule))
	if _, err := v.r.Questions(v.ctx(block(oldRule), false)); err != nil {
		t.Error(err)
	}
}

// Two profiles sharing a template answer into the same staged content.
func TestASecondAnswerOnASharedTemplateIsANoOp(t *testing.T) {
	mine := "## Entry rule\n\nstart with me\n\nkeep going\n\nstop there\n"
	v := newRv(t, mine)
	v.sync(block(oldRule, lifecycle))
	now := block(strings.Replace(oldRule, "stop there", "stop here", 1), lifecycle, "## Extra\n\nnew text\n")
	q := v.questions(now)
	for _, choice := range []agents.Choice{agents.ChoiceYes, agents.ChoiceTheirs} {
		staged := map[string][]byte{}
		var once string
		for i := range 2 {
			for _, one := range q {
				c := choice
				if one.Kind == agents.NoticeHeading {
					c = agents.ChoiceYes
				}
				if _, err := v.r.Answer(v.ctx(now, false), one, c, staged); err != nil {
					t.Fatal(choice, i, err)
				}
			}
			if i == 0 {
				once = string(staged[v.template])
			}
		}
		if string(staged[v.template]) != once {
			t.Errorf("%v: %q then %q", choice, once, staged[v.template])
		}
	}
	if edit, err := v.r.Answer(v.ctx(now, false), q[0], agents.ChoiceLater, nil); edit != nil || err != nil {
		t.Error("later does nothing")
	}
}

func TestASecondRemovalOnASharedTemplateStillRecords(t *testing.T) {
	v := newRv(t, oldRule)
	now := block(lifecycle)
	q := v.questions(now)
	staged := map[string][]byte{}
	for range 2 {
		edit, err := v.r.Answer(v.ctx(now, false), q[0], agents.ChoiceYes, staged)
		if err != nil || edit == nil {
			t.Fatal(err)
		}
		var d yamlDoc
		d.parse(t, "native_review:\n  template: x\n")
		if err := edit(d.root); err == nil {
			t.Error("a config without the entry cannot record it")
		}
	}
}

func TestAnAnswerThatNoLongerFitsIsRefused(t *testing.T) {
	v := newRv(t, oldRule)
	now := block(strings.Replace(oldRule, "stop there", "stop here", 1), lifecycle)
	gone := agents.Question{Kind: agents.NoticeSection, Subject: "Other"}
	if _, err := v.r.Answer(v.ctx(now, false), gone, agents.ChoiceNo, map[string][]byte{}); err == nil {
		t.Error("unknown section")
	}
	q := v.questions(now)
	if _, err := v.r.Answer(v.ctx("", false), q[0], agents.ChoiceNo, map[string][]byte{}); err == nil {
		t.Error("nothing to compare with")
	}
	if _, err := v.r.Answer(v.ctx("<!-- a -->\n", false), q[0], agents.ChoiceNo, map[string][]byte{}); err == nil {
		t.Error("broken instruction file")
	}
	v.x.write(v.template, "# Mine\n\nno section here\n")
	if _, err := v.r.Answer(v.ctx(now, false), q[0], agents.ChoiceTheirs, map[string][]byte{}); err == nil {
		t.Error("my version is gone")
	}
	if q := v.questions(now); len(q) == 0 || q[0].Yes != "" || !slices.Contains(q[0].Diff, "+ stop here") {
		t.Errorf("%+v", q)
	}
}

func TestProfilesWithoutReviewRulesAskNothing(t *testing.T) {
	x := newRfx(t, "output_style: X")
	if q, err := x.rules.Questions(x.ctx("")); q != nil || err != nil {
		t.Error(q, err)
	}
	v := newRv(t, oldRule)
	if q := v.questions(""); len(q) != 0 {
		t.Errorf("no block, nothing to ask: %+v", q)
	}
	if err := os.Remove(v.template); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(v.template, 0o755); err != nil {
		t.Fatal(err)
	}
	var bad *agents.InputError
	if _, err := v.r.Questions(v.ctx("", false)); !errors.As(err, &bad) || bad.Problem != "the file cannot be read" {
		t.Error(err)
	}
}

func TestAPartNamedTwiceCannotBeAdded(t *testing.T) {
	v := newRv(t, oldRule)
	q := v.questions(block(oldRule, lifecycle, "## Extra\n\na\n", "## Extra\n\nb\n"))
	if len(q) != 1 || q[0].Yes != "" || q[0].No == "" {
		t.Errorf("%+v", q)
	}
}

func TestTheOldTextIsFoundInTheStoredBlockOrABackedUpInstructionFile(t *testing.T) {
	now := block(strings.Replace(oldRule, "stop there", "stop here", 1), lifecycle)
	mine := "## Entry rule\n\nstart with me\n\nkeep going\n\nstop there\n"

	v := newRv(t, mine)
	v.x.write(snapshotPath(v.ctx("", false)), block(oldRule, lifecycle))
	if q := v.questions(now); len(q) != 1 || q[0].Both != nil {
		t.Errorf("stored block: %+v", q)
	}

	v = newRv(t, mine)
	instr := filepath.Join(v.x.root, "CLAUDE.md")
	other := filepath.Join(v.x.root, "a.md")
	v.x.write(instr, block(oldRule, lifecycle))
	v.x.write(other, "nothing here\n")
	targets := []backup.Target{{Path: v.x.settings}, {Path: filepath.Join(v.x.root, "gone.md")}, {Path: instr}, {Path: other}}
	v.x.write(v.x.settings, "{}")
	if _, err := backup.Create(v.x.state, "personal", time.Unix(0, 0), targets, "v"); err != nil {
		t.Fatal(err)
	}
	// A newer backup that cannot be read is passed over.
	v.x.write(filepath.Join(v.x.state, "backups", "personal", "20270101T000000Z", "manifest.json"), "{")
	if q := v.questions(now); len(q) != 1 || q[0].Both != nil {
		t.Errorf("backup: %+v", q)
	}
}

// A sync that cannot keep the texts it will need says so instead of going on.
func TestSyncFailsWhenTheTextsCannotBeKept(t *testing.T) {
	for _, blocked := range []string{"sections", "imported.json"} {
		v := newRv(t, oldRule)
		dir := historyDir(v.ctx("", true))
		if blocked == "sections" {
			v.x.write(filepath.Join(dir, blocked), "a file in the way")
		} else if err := os.MkdirAll(filepath.Join(dir, blocked), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := v.r.Before(v.ctx(block(oldRule, lifecycle), true)); err == nil {
			t.Error(blocked)
		}
		v.x.write(snapshotPath(v.ctx("", true)), block(oldRule, lifecycle))
		if _, err := v.r.Before(v.ctx(block(oldRule, lifecycle), true)); err == nil {
			t.Error(blocked, "with a stored block")
		}
	}
}

// copiedGone is a synced profile whose copied part gentle-ai then removed.
func copiedGone(t *testing.T) (*rv, string) {
	t.Helper()
	v := newRv(t, oldRule)
	v.sync(block(oldRule, lifecycle))
	now := block(oldRule)
	v.sync(now)
	return v, now
}

func TestARemovedCopiedPartIsAQuestion(t *testing.T) {
	v, now := copiedGone(t)
	target, _ := os.ReadFile(v.r.NativeReview.Target)
	if !strings.Contains(string(target), "living") {
		t.Fatalf("the rules file must stay as it was: %q", target)
	}
	out, err := v.r.Before(v.ctx(now, true))
	if err != nil || len(out.Notices) != 1 || out.Notices[0].Kind != agents.NoticeRemoved || out.Notices[0].Subject != "Lifecycle" {
		t.Errorf("%+v %v", out.Notices, err)
	}
	q := v.questions(now)
	if len(q) != 1 || q[0].Kind != agents.NoticeRemoved || q[0].Yes != "Yes, remove it" || q[0].No != "No, keep it as my own text" ||
		q[0].Text != `gentle-ai removed the part "Lifecycle" of its review rules. Remove it from your rules too?` || !slices.Contains(q[0].Diff, "- living") {
		t.Fatalf("%+v", q)
	}
	tpl, cfg := v.answer(now, q[0], agents.ChoiceYes)
	if strings.Contains(tpl, "Lifecycle") || strings.Contains(cfg, "Lifecycle") {
		t.Errorf("yes: %q %s", tpl, cfg)
	}
	tpl, cfg = v.answer(now, q[0], agents.ChoiceNo)
	if tpl != "# Mine\n\n"+oldRule+"\n## Lifecycle\n\nliving\n" || !strings.Contains(cfg, "Lifecycle") || !strings.Contains(cfg, hashText("")) {
		t.Errorf("no: %q %s", tpl, cfg)
	}
}

func TestAKeptPartIsAskedAgainOnlyWhenItComesBack(t *testing.T) {
	v, now := copiedGone(t)
	v.x.write(v.template, "# Mine\n\n"+oldRule+"\n"+lifecycle)
	v.r.NativeReview.AdaptedSections = append(v.r.NativeReview.AdaptedSections, AdaptedSection{Heading: "Lifecycle", UpstreamSHA256: hashText("")})
	if q := v.questions(now); len(q) != 0 {
		t.Errorf("asked again: %+v", q)
	}
	back := block(oldRule, lifecycle)
	q := v.questions(back)
	if len(q) != 1 || !strings.Contains(q[0].Text, "brought back") || q[0].Both == nil || !strings.Contains(q[0].Both.Why, "brought") {
		t.Fatalf("%+v", q)
	}
}

// The last text is taken from the rules file or a backup when nothing else has
// it, and keeping it is not offered when nothing does.
func TestTheLastTextOfARemovedPart(t *testing.T) {
	v, now := copiedGone(t)
	history := historyDir(v.ctx("", false))
	forget := func() {
		if err := os.RemoveAll(filepath.Join(history, "sections")); err != nil {
			t.Fatal(err)
		}
	}
	forget()
	if q := v.questions(now); len(q) != 1 || q[0].No == "" || !slices.Contains(q[0].Diff, "- living") {
		t.Errorf("from the rules file: %+v", q)
	}
	target := v.r.NativeReview.Target
	if _, err := backup.Create(v.x.state, "personal", time.Unix(0, 0), []backup.Target{{Path: target}}, "v"); err != nil {
		t.Fatal(err)
	}
	v.x.write(target, "nothing\n")
	if q := v.questions(now); len(q) != 1 || q[0].No == "" {
		t.Errorf("from a backup: %+v", q)
	}
	if err := os.RemoveAll(filepath.Join(v.x.state, "backups")); err != nil {
		t.Fatal(err)
	}
	q := v.questions(now)
	if len(q) != 1 || q[0].No != "" || q[0].Yes == "" || !strings.Contains(q[0].Text, "can no longer be found") {
		t.Fatalf("nowhere: %+v", q)
	}
	if _, err := v.r.Answer(v.ctx(now, false), q[0], agents.ChoiceNo, map[string][]byte{}); err == nil {
		t.Error("nothing to keep")
	}
}

// The line after the copy marks where the copied text ends in the rules file.
func TestACopiedTextEndsWhereTheRestOfTheFileBegins(t *testing.T) {
	doc := "# T\n\n## A\n\ncopied\n\nmy tail\n"
	for _, c := range []struct {
		tpl, want string
		ok        bool
	}{
		{"# T\n\n<!-- upstream:A -->\n\nmy tail\n", "## A\n\ncopied\n", true},
		{"# T\n\n<!-- upstream:A -->\n\nrewritten tail\n", "", false},
		{"# T\n\n<!-- upstream:A -->\n", "## A\n\ncopied\n\nmy tail\n", true},
		{"# T\n\n<!-- upstream:A -->\n<!-- upstream:B -->\n", "", false},
		{"# T\n", "", false},
	} {
		got, ok := copiedText(c.tpl, doc, "A")
		if got != c.want || ok != c.ok {
			t.Errorf("%q: %q %v", c.tpl, got, ok)
		}
	}
}

const subbed = "## Entry rule\n\nfirst\n\nmiddle\n\nlast\n\n### Sub\n\nsub one\n"

// A part copied on its own inside a rewritten one is never written twice.
func TestAVersionNeverRepeatsAPartThatIsCopied(t *testing.T) {
	for _, c := range []struct {
		name, mine, now string
		choice          agents.Choice
	}{
		{"theirs", "## Entry rule\n\nmine\n", strings.Replace(subbed, "first", "other", 1), agents.ChoiceTheirs},
		{"clean merge", "## Entry rule\n\nmy first\n\nmiddle\n\nlast\n", strings.Replace(subbed, "last", "last, changed", 1), agents.ChoiceYes},
		{"the copied part changed too", "## Entry rule\n\nmine\n", strings.Replace(strings.Replace(subbed, "first", "other", 1), "sub one", "sub two", 1), agents.ChoiceTheirs},
	} {
		v := newRv(t, c.mine+"\n<!-- upstream:Sub -->\n")
		v.x.write(v.template, "# Mine\n\n"+c.mine+"\n<!-- upstream:Sub -->\n")
		v.r.NativeReview.AdaptedSections[0].UpstreamSHA256 = hashText(subbed)
		v.sync(block(subbed))
		q := v.questions(block(c.now))
		if len(q) != 1 {
			t.Fatalf("%s: %+v", c.name, q)
		}
		tpl, _ := v.answer(block(c.now), q[0], c.choice)
		v.x.write(v.template, tpl)
		out, err := v.r.Before(v.ctx(block(c.now), true))
		if err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(v.r.NativeReview.Target)
		if strings.Count(string(got), "### Sub") != 1 || strings.Contains(tpl, "sub one") {
			t.Errorf("%s: template %q target %q %+v", c.name, tpl, got, out.Notices)
		}
	}
}

// When replacing the text would repeat a heading of the user's own, it is not
// offered.
func TestNoVersionIsOfferedThatWouldRepeatAUsersHeading(t *testing.T) {
	v := newRv(t, "")
	v.x.write(v.template, "# Mine\n\n## Entry rule\n\nmine\n\n<!-- upstream:Other -->\n\n### Sub\n\nmy sub\n")
	v.r.NativeReview.AdaptedSections[0].UpstreamSHA256 = hashText(subbed)
	now := block(strings.Replace(subbed, "first", "other", 1), "## Other\n\no\n")
	q := v.questions(now)
	if len(q) == 0 || q[0].Yes != "" || !strings.Contains(q[0].Text, `"Sub"`) {
		t.Errorf("%+v", q)
	}
}

// Taking a change the template already holds changes nothing.
func TestRepeatingAMergeThatIsAlreadyThereIsANoOp(t *testing.T) {
	v := newRv(t, "## Entry rule\n\nmine\n\nmiddle\n\nlast\n")
	old := "## Entry rule\n\nfirst\n\nmiddle\n\nlast\n"
	v.x.write(v.template, "# Mine\n\n## Entry rule\n\nmine\n\nmiddle\n\nlast\n")
	v.r.NativeReview.AdaptedSections[0].UpstreamSHA256 = hashText(old)
	v.sync(block(old))
	now := block(strings.Replace(old, "last", "last\n\nadded", 1))
	q := v.questions(now)
	once, _ := v.answer(now, q[0], agents.ChoiceYes)
	v.x.write(v.template, once)
	q = v.questions(now)
	if len(q) != 1 || q[0].Both != nil {
		t.Fatalf("%+v", q)
	}
	if twice, _ := v.answer(now, q[0], agents.ChoiceYes); twice != once {
		t.Errorf("%q then %q", once, twice)
	}
}

// Whatever sync notes as removed, review asks about, also when gentle-ai's block
// lost every part.
func TestEveryRemovalNotedIsAsked(t *testing.T) {
	v := newRv(t, "## Entry rule\n\nmine\n")
	v.x.write(v.template, "# Mine\n\n## Entry rule\n\nmine\n\n<!-- upstream:Lifecycle -->\n")
	v.sync(block(oldRule, lifecycle))
	for _, empty := range []string{block(), "<!-- core -->\nx\n<!-- /core -->\n"} {
		out, err := v.r.Before(v.ctx(empty, true))
		if err != nil {
			t.Fatal(err)
		}
		asked := map[string]bool{}
		for _, q := range v.questions("") {
			asked[q.Subject] = true
		}
		noted := 0
		for _, n := range out.Notices {
			if n.Kind == agents.NoticeRemoved || n.Kind == agents.NoticeSection {
				noted++
				if !asked[n.Subject] {
					t.Errorf("noted and not asked: %q (%v)", n.Subject, asked)
				}
			}
		}
		if noted != 2 {
			t.Errorf("notices=%+v", out.Notices)
		}
	}
}

// A rewritten part gone from both sides is asked too, to stop tracking it.
func TestARemovedPartThatIsNoLongerInTheFileIsStillAsked(t *testing.T) {
	v := newRv(t, "## Other\n\no\n")
	v.x.write(v.template, "# Mine\n\n## Other\n\no\n")
	v.sync(block(oldRule))
	q := v.questions(block("## New\n\nn\n"))
	i := slices.IndexFunc(q, func(q agents.Question) bool { return q.Subject == "Entry rule" })
	if i < 0 || q[i].Yes == "" || q[i].No != "" {
		t.Fatalf("%+v", q)
	}
	if _, cfg := v.answer(block("## New\n\nn\n"), q[i], agents.ChoiceYes); strings.Contains(cfg, "Entry rule") {
		t.Error(cfg)
	}
}

// What the docs say about being asked again about a part rewritten by the user:
// deleting the entry only stops tracking it, the previous hash asks again.
func TestOnlyThePreviousHashAsksAboutARewrittenPartAgain(t *testing.T) {
	v := newRv(t, "## Entry rule\n\nmine\n")
	v.x.write(v.template, "# Mine\n\n## Entry rule\n\nmine\n")
	v.sync(block(oldRule))
	now := block(strings.TrimRight(oldRule, "\n") + "\n\nadded\n")
	if len(v.questions(now)) != 1 {
		t.Fatal("setup")
	}
	entry := v.r.NativeReview.AdaptedSections
	v.r.NativeReview.AdaptedSections = nil
	// Asked as a new part, which is not added next to the user's own.
	if q := v.questions(now); len(q) != 1 || q[0].Kind != agents.NoticeHeading || q[0].Yes != "" || q[0].No == "" ||
		!strings.Contains(q[0].Text, "already has a part with that name") {
		t.Errorf("entry deleted: %+v", q)
	}
	v.r.NativeReview.AdaptedSections = entry
	if len(v.questions(now)) != 1 {
		t.Error("previous hash")
	}
}
