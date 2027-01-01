package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
)

const newBlock = "\n<!-- gentle-ai:newthing -->\nnew rules\n<!-- /gentle-ai:newthing -->\n"

// orchestratorEdit changes the block the fake gentle-ai writes.
func (x *tt) orchestratorEdit(old, new string) {
	x.t.Helper()
	md := rd(x.t, x.fix+"/claude.md")
	if !strings.Contains(md, old) {
		x.t.Fatalf("fixture lacks %q", old)
	}
	wr(x.t, x.fix+"/claude.md", strings.Replace(md, old, new, 1))
}

func (x *tt) pending(names ...string) []Item {
	x.t.Helper()
	items, err := Pending(x.env, x.cfg, names)
	if err != nil {
		x.t.Fatal(err)
	}
	return items
}

func item(t *testing.T, items []Item, kind, subject string) Item {
	t.Helper()
	for _, it := range items {
		if it.Question.Kind == kind && strings.Contains(it.Question.Subject, subject) {
			return it
		}
	}
	t.Fatalf("no item %s %q in %+v", kind, subject, items)
	return Item{}
}

func all(items []Item, c agents.Choice) (out []Answer) {
	for _, it := range items {
		choice := c
		if c == agents.ChoiceYes && it.Question.Both != nil {
			choice = agents.ChoiceTheirs
		}
		out = append(out, Answer{Item: it, Choice: choice})
	}
	return out
}

// pendingSetup syncs once, then lets gentle-ai add a block, a section, a
// change to an adapted section, a line of text and a file.
func pendingSetup(t *testing.T) (*tt, string) {
	x := newT(t)
	x.run("personal")
	x.run("work")
	x.orchestratorEdit("Start a review only when the risk tier is high", "Start a review only when the risk tier is very high")
	x.orchestratorEdit("## Capture and correction", "## Brand New\n\nbrand text\n\n## Capture and correction")
	wr(t, x.fix+"/claude.md", rd(t, x.fix+"/claude.md")+newBlock+"\nloose new line\n")
	x.set("FAKE_NEWTOP", "notes.md")
	x.set("FAKE_LIST", "notes.md")
	x.run("personal")
	return x, x.writeConfig()
}

func TestPendingListsWhatSyncLeft(t *testing.T) {
	x, _ := pendingSetup(t)
	items := x.pending("personal")
	for _, want := range [][2]string{
		{agents.NoticeSection, "Entry rule"}, {agents.NoticeHeading, "Brand New"},
		{agents.NoticeBlock, "gentle-ai:newthing"}, {agents.NoticeText, "loose new line"}, {agents.NoticeNewEntry, "notes.md"},
	} {
		it := item(t, items, want[0], want[1])
		if it.Question.Text == "" || len(it.Question.Diff) == 0 || it.Question.Yes == "" || !slices.Equal(it.Profiles, []string{"personal"}) {
			t.Errorf("%v: %+v", want, it)
		}
	}
	if len(items) != 5 {
		t.Errorf("items=%+v", items)
	}
	if item(t, items, agents.NoticeText, "").Question.No != "" {
		t.Error("lines cannot be removed, so no is not offered")
	}
	if !strings.Contains(item(t, items, agents.NoticeNewEntry, "").Question.No, "leave") {
		t.Error("no must say the file stays")
	}
}

// What a sync does not detect again must survive the next sync.
func TestUnansweredItemsSurviveTheNextSync(t *testing.T) {
	x, _ := pendingSetup(t)
	x.set("FAKE_NEWTOP", "")
	x.set("FAKE_LIST", "")
	x.run("personal")
	x.run("personal")
	items := x.pending("personal")
	item(t, items, agents.NoticeText, "loose new line")
	item(t, items, agents.NoticeNewEntry, "notes.md")
	if len(items) != 5 {
		t.Errorf("items=%+v", items)
	}
}

func TestYesToEverythingIsAppliedAndASecondSyncIsQuiet(t *testing.T) {
	x, cfg := pendingSetup(t)
	res, err := Apply(x.env, cfg, []string{"personal"}, all(x.pending("personal"), agents.ChoiceYes))
	if err != nil || len(res.Skipped) != 0 || len(res.Backups) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	conf := rd(t, cfg)
	for _, want := range []string{"gentle-ai:newthing", "loose new line"} {
		if !strings.Contains(conf, want) {
			t.Errorf("config lacks %q", want)
		}
	}
	tpl := rd(t, x.dir+"/templates/native-review.md")
	if !strings.Contains(tpl, "<!-- upstream-own:Brand New -->") || !strings.Contains(tpl, "very high") {
		t.Errorf("template=%s", tpl)
	}
	if target := rd(t, x.nrTarget); !strings.Contains(target, "brand text") || !strings.Contains(target, "very high") {
		t.Errorf("target=%s", target)
	}
	x.cfg = x.reload(cfg)
	if items := x.pending("personal"); len(items) != 0 {
		t.Errorf("still pending: %+v", items)
	}
	x.set("FAKE_NEWTOP", "")
	x.set("FAKE_LIST", "")
	r := x.run("personal")
	for _, n := range r.Notices {
		t.Errorf("second sync notice: %+v", n)
	}
}

func TestNoKeepsMineAndIsNotAskedAgain(t *testing.T) {
	x, cfg := pendingSetup(t)
	items := x.pending("personal")
	items = slices.DeleteFunc(items, func(it Item) bool { return it.Question.No == "" })
	if _, err := Apply(x.env, cfg, []string{"personal"}, all(items, agents.ChoiceNo)); err != nil {
		t.Fatal(err)
	}
	md := rd(t, x.personalRoot+"/CLAUDE.md")
	if strings.Contains(md, "new rules") {
		t.Error("the refused block must be removed")
	}
	if tpl := rd(t, x.dir+"/templates/native-review.md"); strings.Contains(tpl, "very high") || strings.Contains(tpl, "Brand New") {
		t.Errorf("template=%s", tpl)
	}
	if !exists(x.personalRoot + "/notes.md") {
		t.Error("a refused file must not be deleted")
	}
	x.cfg = x.reload(cfg)
	x.run("personal")
	left := x.pending("personal")
	if len(left) != 1 || left[0].Question.Kind != agents.NoticeText {
		t.Errorf("left=%+v", left)
	}
	if slices.Contains(rememberedNames(x.env, "personal"), "notes.md") {
		t.Error("a refused file is not backed up")
	}
}

func TestNoToALogFileDeletesIt(t *testing.T) {
	x := newT(t)
	x.set("FAKE_NEWTOP", "run.log")
	x.set("FAKE_LIST", "run.log")
	x.run("personal")
	cfg := x.writeConfig()
	items := x.pending("personal")
	it := item(t, items, agents.NoticeNewEntry, "run.log")
	if !strings.Contains(it.Question.No, "delete") {
		t.Fatalf("%+v", it.Question)
	}
	res, err := Apply(x.env, cfg, nil, []Answer{{it, agents.ChoiceNo}})
	if err != nil || exists(x.personalRoot+"/run.log") {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestLaterChangesNothing(t *testing.T) {
	x, cfg := pendingSetup(t)
	before := rd(t, cfg)
	res, err := Apply(x.env, cfg, nil, all(x.pending(), agents.ChoiceLater))
	if err != nil || len(res.Backups) != 0 || rd(t, cfg) != before {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestAFailureDuringApplyRollsEverythingBack(t *testing.T) {
	x, cfg := pendingSetup(t)
	items := x.pending("personal")
	wr(t, x.personalRoot+"/settings.json", "not json")
	files := []string{cfg, x.dir + "/templates/native-review.md", x.nrTarget, x.personalRoot + "/CLAUDE.md", rememberedPath(x.env, "personal"), lastSyncPath(x.env, "personal")}
	var before []string
	for _, f := range files {
		before = append(before, rd(t, f))
	}
	wr(t, x.personalRoot+"/run.txt", "x")
	res, err := Apply(x.env, cfg, []string{"personal"}, all(items, agents.ChoiceYes))
	if err == nil {
		t.Fatalf("applied: %+v", res)
	}
	for i, f := range files {
		if got := rd(t, f); got != before[i] {
			t.Errorf("%s changed:\n%s", filepath.Base(f), got)
		}
	}
}

// A backup of review holds the template, so restore puts it back.
func TestRestoreOfAReviewBackupPutsTheTemplateBack(t *testing.T) {
	x, cfg := pendingSetup(t)
	tplPath := x.dir + "/templates/native-review.md"
	before := rd(t, tplPath)
	res, err := Apply(x.env, cfg, []string{"personal"}, all(x.pending("personal"), agents.ChoiceYes))
	if err != nil {
		t.Fatal(err)
	}
	x.cfg = x.reload(cfg)
	ids, _ := backup.List(x.state, "personal")
	if _, err := Restore(x.env, x.cfg, "personal", ids[len(ids)-1]); err != nil {
		t.Fatal(err, res)
	}
	if rd(t, tplPath) != before {
		t.Error("template not restored")
	}
}

// An answer given about something that has changed since is not applied.
func TestAStaleAnswerIsNotApplied(t *testing.T) {
	x, cfg := pendingSetup(t)
	items := x.pending("personal")
	tplPath := x.dir + "/templates/native-review.md"
	wr(t, tplPath, strings.Replace(rd(t, tplPath), "risk tier says so", "risk tier says so today", 1))
	res, err := Apply(x.env, cfg, []string{"personal"}, []Answer{{item(t, items, agents.NoticeSection, "Entry rule"), agents.ChoiceTheirs}})
	if err != nil || len(res.Skipped) != 1 || len(res.Backups) != 0 || !strings.Contains(rd(t, tplPath), "says so today") {
		t.Fatalf("%+v %v", res, err)
	}
}

// Profiles that share a template are asked once, and the answer counts for both.
func TestASharedTemplateIsAskedOnce(t *testing.T) {
	x := newT(t)
	start := strings.Index(x.yamlText, "      native_review:")
	end := strings.Index(x.yamlText, "  - name: work")
	nr := x.yamlText[start:end]
	workNR := strings.Replace(nr, x.nrTarget, x.workRoot+"/rules/native-review.md", 1)
	x.useConfig(x.yamlText + "\n" + workNR)
	x.run("personal")
	x.run("work")
	x.orchestratorEdit("Start a review only when the risk tier is high", "Start a review only when the risk tier is very high")
	x.orchestratorEdit("## Capture and correction", "## Brand New\n\nbrand text\n\n## Capture and correction")
	x.run("personal")
	x.run("work")
	cfg := x.writeConfig()
	items := x.pending()
	if len(items) != 2 || !slices.Equal(items[0].Profiles, []string{"personal", "work"}) {
		t.Fatalf("%+v", items)
	}
	res, err := Apply(x.env, cfg, nil, all(items, agents.ChoiceYes))
	if err != nil || len(res.Skipped) != 0 || len(res.Backups) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	tpl := rd(t, x.dir+"/templates/native-review.md")
	if strings.Count(tpl, "upstream-own:Brand New") != 1 || !strings.Contains(tpl, "very high") {
		t.Errorf("template=%s", tpl)
	}
	x.cfg = x.reload(cfg)
	if items := x.pending(); len(items) != 0 {
		t.Errorf("still: %+v", items)
	}
}

func TestPendingReportsAMalformedTemplate(t *testing.T) {
	x, cfg := pendingSetup(t)
	items := x.pending("personal")
	wr(t, x.dir+"/templates/native-review.md", "<!-- upstream:\n")
	var bad *agents.InputError
	if found, err := Look(x.env, x.cfg, nil); err != nil || len(found.Problems) != 1 || !errors.As(found.Problems[0].Err, &bad) {
		t.Fatalf("pending: %+v %v", found, err)
	}
	before := rd(t, cfg)
	if _, err := Apply(x.env, cfg, nil, all(items, agents.ChoiceYes)); !errors.As(err, &bad) || rd(t, cfg) != before {
		t.Errorf("apply: %v", err)
	}
	if err := os.Remove(x.dir + "/templates/native-review.md"); err != nil {
		t.Fatal(err)
	}
}

// kunshi never rewrites a linked instruction file, so it cannot remove a block.
func TestABlockOfALinkedInstructionFileCannotBeRemoved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	x := newT(t)
	wr(t, x.dir+"/dotfiles/CLAUDE.md", newBlock)
	removeAll(t, x.personalRoot+"/CLAUDE.md")
	if err := os.Symlink(x.dir+"/dotfiles/CLAUDE.md", x.personalRoot+"/CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
	q := item(t, x.pending("personal"), agents.NoticeBlock, "gentle-ai:newthing").Question
	if q.No != "" || q.Yes == "" || !strings.Contains(q.Text, "link") {
		t.Errorf("%+v", q)
	}
}

// plainSetup is a profile with only an instruction file rule, a new block and a
// new entry made by gentle-ai.
func plainSetup(t *testing.T, entry string, make func(path string)) (*tt, string) {
	t.Helper()
	x := newT(t)
	x.set("FAKE_NEWTOP", entry)
	x.set("FAKE_LIST", entry)
	x.run("personal")
	if make != nil {
		path := filepath.Join(x.personalRoot, entry)
		removeAll(t, path)
		make(path)
	}
	return x, x.writeConfig()
}

func TestANewEntryShowsWhatItHolds(t *testing.T) {
	long := strings.Repeat("line\n", maxShown+5)
	for name, c := range map[string]struct {
		make func(string)
		want []string
	}{
		"folder": {func(p string) { wr(t, p+"/a.md", "a"); wr(t, p+"/b/c.md", "c") }, []string{"+ extra/a.md", "+ extra/b/c.md"}},
		"long":   {func(p string) { wr(t, p, long) }, []string{"  (and 5 more lines)"}},
		"binary": {func(p string) { wr(t, p, "a\x00b") }, []string{"+ (3 bytes, not text)"}},
	} {
		x, _ := plainSetup(t, "extra", c.make)
		q := item(t, x.pending("personal"), agents.NoticeNewEntry, "extra").Question
		for _, want := range c.want {
			if !slices.Contains(q.Diff, want) {
				t.Errorf("%s: %q lacks %q", name, q.Diff, want)
			}
		}
	}
	x, _ := plainSetup(t, "extra", func(p string) {
		for i := range maxShown + 5 {
			wr(t, fmt.Sprintf("%s/%03d", p, i), "x")
		}
	})
	if q := item(t, x.pending("personal"), agents.NoticeNewEntry, "extra").Question; len(q.Diff) != maxShown {
		t.Errorf("%d", len(q.Diff))
	}
}

// An agent without review rules of its own still asks about new entries.
func TestPendingForAProfileWithNoRules(t *testing.T) {
	x := newT(t)
	x.useConfig(fmt.Sprintf("gentle_ai: %s\nprofiles:\n  - {name: plain, root: %s, default: true}\n  - {name: nowhere, root: %s}\n", x.bin, x.personalRoot, x.dir+"/none"))
	x.set("FAKE_NEWTOP", "extra")
	x.set("FAKE_LIST", "extra")
	x.run("plain")
	items := x.pending()
	if len(items) != 1 || items[0].Question.Kind != agents.NoticeNewEntry {
		t.Fatalf("%+v", items)
	}
	res, err := Apply(x.env, x.writeConfig(), nil, all(items, agents.ChoiceYes))
	if err != nil || len(res.Backups) != 1 || len(x.pending()) != 0 {
		t.Errorf("%+v %v", res, err)
	}
	if _, err := Pending(x.env, x.cfg, []string{"nobody"}); err == nil {
		t.Error("unknown profile")
	}
	if _, err := Apply(x.env, x.dir+"/none.yaml", nil, nil); err == nil {
		t.Error("no config")
	}
}

func TestAnOptionThatWasNotOfferedIsNotApplied(t *testing.T) {
	x, cfg := pendingSetup(t)
	text := item(t, x.pending("personal"), agents.NoticeText, "")
	res, err := Apply(x.env, cfg, nil, []Answer{{text, agents.ChoiceNo}})
	if err != nil || len(res.Skipped) != 1 || len(res.Backups) != 0 {
		t.Errorf("%+v %v", res, err)
	}
}

// Answering works when the profile has no record of a sync any more.
func TestApplyWithoutALastSyncRecord(t *testing.T) {
	x, cfg := pendingSetup(t)
	block := item(t, x.pending("personal"), agents.NoticeBlock, "newthing")
	if err := os.Remove(lastSyncPath(x.env, "personal")); err != nil {
		t.Fatal(err)
	}
	res, err := Apply(x.env, cfg, nil, []Answer{{block, agents.ChoiceYes}})
	if err != nil || len(res.Backups) != 1 || exists(lastSyncPath(x.env, "personal")) {
		t.Errorf("%+v %v", res, err)
	}
}

// Whatever fails, nothing stays half applied.
func TestApplyFailuresLeaveNothingChanged(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions that deny writing")
	}
	readOnly := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	}
	for name, breakIt := range map[string]func(x *tt){
		"backup":    func(x *tt) { readOnly(x.t, x.state+"/backups/personal") },
		"template":  func(x *tt) { readOnly(x.t, x.dir+"/templates") },
		"trash":     func(x *tt) { readOnly(x.t, x.personalRoot) },
		"records":   func(x *tt) { readOnly(x.t, x.state+"/remembered/personal") },
		"last sync": func(x *tt) { readOnly(x.t, x.state+"/last-sync") },
	} {
		t.Run(name, func(t *testing.T) {
			x, cfg := pendingSetup(t)
			x.set("FAKE_NEWTOP", "run.log")
			x.set("FAKE_LIST", "run.log")
			x.run("personal")
			items := x.pending("personal")
			var answers []Answer
			for _, it := range items {
				c := agents.ChoiceTheirs
				switch {
				case it.Question.Kind == agents.NoticeHeading:
					c = agents.ChoiceYes
				case it.Question.Kind == agents.NoticeText || it.Question.Kind == agents.NoticeBlock:
					c = agents.ChoiceYes
				case it.Question.Kind == agents.NoticeNewEntry:
					c = agents.ChoiceNo
				}
				answers = append(answers, Answer{it, c})
			}
			tpl := x.dir + "/templates/native-review.md"
			before := []string{rd(t, cfg), rd(t, tpl), rd(t, x.personalRoot+"/CLAUDE.md")}
			breakIt(x)
			res, err := Apply(x.env, cfg, []string{"personal"}, answers)
			if err == nil {
				t.Fatalf("applied: %+v", res)
			}
			after := []string{rd(t, cfg), rd(t, tpl), rd(t, x.personalRoot+"/CLAUDE.md")}
			if !slices.Equal(before, after) || !exists(x.personalRoot+"/run.log") {
				t.Errorf("changed: %v %v", err, res.Notes)
			}
		})
	}
}

// refuse syncs, refuses the new entry gentle-ai made and returns the config.
func refuse(t *testing.T, entry string, make func(path string)) (*tt, string) {
	t.Helper()
	x, cfg := plainSetup(t, entry, make)
	x.set("FAKE_NEWTOP", "")
	x.set("FAKE_LIST", "")
	if make == nil {
		// What is refused differs from what the fake gentle-ai writes.
		wr(t, x.personalRoot+"/"+entry, "old\n")
	}
	it := item(t, x.pending("personal"), agents.NoticeNewEntry, entry)
	if _, err := Apply(x.env, cfg, []string{"personal"}, []Answer{{it, agents.ChoiceNo}}); err != nil {
		t.Fatal(err)
	}
	x.cfg = x.reload(cfg)
	return x, cfg
}

func TestARefusedEntryIsAskedAgainWhenGentleAIChangesIt(t *testing.T) {
	x, cfg := refuse(t, "notes.md", nil)
	x.run("personal")
	if items := x.pending("personal"); len(items) != 0 {
		t.Fatalf("unchanged: %+v", items)
	}
	wr(t, x.personalRoot+"/notes.md", "edited by me\n")
	x.run("personal")
	if items := x.pending("personal"); len(items) != 0 {
		t.Fatalf("a change of mine: %+v", items)
	}
	x.set("FAKE_NEWTOP", "notes.md")
	r := x.run("personal")
	if !noticed(r, agents.NoticeNewEntry, "notes.md") {
		t.Errorf("notices=%+v", r.Notices)
	}
	x.set("FAKE_NEWTOP", "")
	x.run("personal")
	items := x.pending("personal")
	q := item(t, items, agents.NoticeNewEntry, "notes.md").Question
	if !strings.Contains(q.Text, "changed") || q.Yes == "" || q.No == "" || !slices.Contains(q.Diff, "+ x") {
		t.Fatalf("%+v", q)
	}
	if _, err := Apply(x.env, cfg, nil, all(items, agents.ChoiceNo)); err != nil {
		t.Fatal(err)
	}
	wr(t, x.personalRoot+"/notes.md", "mine\n")
	x.set("FAKE_NEWTOP", "notes.md")
	x.run("personal") // writes the same content as the refused one
	if items := x.pending("personal"); len(items) != 0 {
		t.Fatalf("same as refused: %+v", items)
	}
}

func TestTakingARefusedEntryBacksItUpAgain(t *testing.T) {
	x, cfg := refuse(t, "notes.md", nil)
	x.set("FAKE_NEWTOP", "notes.md")
	x.run("personal")
	if _, err := Apply(x.env, cfg, nil, all(x.pending("personal"), agents.ChoiceYes)); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(rememberedNames(x.env, "personal"), "notes.md") || len(x.pending("personal")) != 0 {
		t.Error("not taken back")
	}
}

func TestAcceptRecordsARefusedEntryThatChangedAsSeen(t *testing.T) {
	x, cfg := refuse(t, "notes.md", nil)
	x.set("FAKE_NEWTOP", "notes.md")
	x.run("personal")
	if _, err := Accept(x.env, cfg, "personal"); err != nil {
		t.Fatal(err)
	}
	x.run("personal")
	if items := x.pending("personal"); len(items) != 0 {
		t.Errorf("%+v", items)
	}
}

// What changes by itself, and what must not be read into records, never counts.
func TestVolatileFilesInARefusedFolderAreNotCounted(t *testing.T) {
	x, _ := refuse(t, "extra", func(p string) {
		wr(t, p+"/a.md", "a")
		wr(t, p+"/run.log", "1")
	})
	path := x.personalRoot + "/extra"
	before := fingerprint(path)
	for _, rel := range []string{"run.log", "cache/x.md", "logs/y.md", "state.db", "token.json", "a.lock"} {
		wr(t, path+"/"+rel, "changed")
	}
	if after := fingerprint(path); after != before || before == "" {
		t.Errorf("%q then %q", before, after)
	}
	wr(t, path+"/b.md", "new")
	if fingerprint(path) == before {
		t.Error("a new file counts")
	}
	for _, name := range []string{"run.log", "state.sqlite", "cache", "auth.json"} {
		wr(t, x.dir+"/v/"+name, "x")
		if got := fingerprint(x.dir + "/v/" + name); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A temporary HOME spelled into a file is not a change.
func TestTemporaryHomesDoNotChangeAFingerprint(t *testing.T) {
	d := t.TempDir()
	wr(t, d+"/a.md", "at /tmp/kunshi-123456/home/x\n")
	one := fingerprint(d + "/a.md")
	wr(t, d+"/a.md", "at /var/t/kunshi-9/home/x\n")
	if fingerprint(d+"/a.md") != one {
		t.Error("counted")
	}
}

func TestAMissingCopiedPartIsAnsweredByReview(t *testing.T) {
	for choice, want := range map[agents.Choice]bool{agents.ChoiceYes: false, agents.ChoiceNo: true} {
		x := newT(t)
		x.run("personal")
		md := rd(t, x.fix+"/claude.md")
		from, to := strings.Index(md, "## Capture and correction"), strings.Index(md, "## Consent and inspection")
		wr(t, x.fix+"/claude.md", md[:from]+md[to:])
		before := rd(t, x.nrTarget)
		r := x.run("personal")
		if rd(t, x.nrTarget) != before || !noticed(r, agents.NoticeRemoved, "Capture and correction") || noticed(r, agents.NoticeNativeReview, "") {
			t.Fatalf("sync: %+v", r.Notices)
		}
		cfg := x.writeConfig()
		items := x.pending("personal")
		if len(items) != 1 {
			t.Fatalf("%+v", items)
		}
		if _, err := Apply(x.env, cfg, nil, all(items, choice)); err != nil {
			t.Fatal(err)
		}
		if got := rd(t, x.nrTarget); strings.Contains(got, "Run each capture operation once") != want {
			t.Errorf("%v: %s", choice, got)
		}
		x.cfg = x.reload(cfg)
		r = x.run("personal")
		if len(x.pending("personal")) != 0 || len(r.Notices) != 0 {
			t.Errorf("%v: again: %+v", choice, r.Notices)
		}
	}
}

// Answering the new part while the removed one is left for later does not fail,
// and the rules file catches up once both are answered.
func TestAnsweringOtherQuestionsWhileARemovedPartIsPending(t *testing.T) {
	x := newT(t)
	x.run("personal")
	md := rd(t, x.fix+"/claude.md")
	from, to := strings.Index(md, "## Capture and correction"), strings.Index(md, "## Consent and inspection")
	wr(t, x.fix+"/claude.md", md[:from]+"## Extra part\n\nextra words\n\n"+md[to:])
	before := rd(t, x.nrTarget)
	x.run("personal")
	cfg := x.writeConfig()
	items := x.pending("personal")
	added := item(t, items, agents.NoticeHeading, "Extra part")
	if _, err := Apply(x.env, cfg, nil, []Answer{{added, agents.ChoiceYes}}); err != nil {
		t.Fatal(err)
	}
	if rd(t, x.nrTarget) != before {
		t.Error("the rules file waits for the other answer")
	}
	x.cfg = x.reload(cfg)
	if _, err := Apply(x.env, cfg, nil, all(x.pending("personal"), agents.ChoiceYes)); err != nil {
		t.Fatal(err)
	}
	if got := rd(t, x.nrTarget); !strings.Contains(got, "extra words") || strings.Contains(got, "Run each capture operation once") {
		t.Error(got)
	}
}
