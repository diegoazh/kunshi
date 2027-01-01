package engine

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
)

func (x *tt) personal(t *testing.T) paths {
	t.Helper()
	p, err := findProfile(x.cfg, "personal")
	if err != nil {
		t.Fatal(err)
	}
	return x.env.pathsOf(p)
}

// What cannot be read as plain content never counts, and is never opened as such.
func TestWhatAFingerprintLeavesOut(t *testing.T) {
	d := t.TempDir()
	files, size := maxRememberedFiles, maxRememberedBytes
	maxRememberedFiles, maxRememberedBytes = 3, 40
	t.Cleanup(func() { maxRememberedFiles, maxRememberedBytes = files, size })
	wr(t, d+"/kept/a.md", "a")
	wr(t, d+"/kept/notes.md", "SQLite format 3\x00rest")
	one := fingerprint(d + "/kept")
	if err := os.Remove(d + "/kept/notes.md"); err != nil {
		t.Fatal(err)
	}
	if fingerprint(d+"/kept") != one || fileHash(d+"/missing") != "" {
		t.Error("a database or a missing file counted")
	}
	wr(t, d+"/big.md", strings.Repeat("x", 41))
	if got := fingerprint(d + "/big.md"); got != "size 41" {
		t.Errorf("large: %q", got)
	}
	for i := range maxRememberedFiles {
		wr(t, fmt.Sprintf("%s/many/a%04d.md", d, i), "x")
	}
	full := fingerprint(d + "/many")
	wr(t, d+"/many/z.md", "past the cap")
	if fingerprint(d+"/many") != full {
		t.Error("more files than the cap counted")
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		wr(t, d+"/closed.md", "x")
		if err := os.Chmod(d+"/closed.md", 0); err != nil {
			t.Fatal(err)
		}
		if fileHash(d+"/closed.md") != "" {
			t.Error("unreadable")
		}
	}
}

func TestTheRefusedRecordIsUntrustedAndMayNotBeWritable(t *testing.T) {
	x, _ := refuse(t, "notes.md", nil)
	pa := x.personal(t)
	path := declinedPath(x.env, "personal")
	record := rd(t, path)
	wr(t, path, `{"../escape":{"hash":"x","changed":true}}`)
	if got := readDeclined(x.env, "personal"); len(got) != 0 {
		t.Errorf("%v", got)
	}
	wr(t, path, record)

	// A change that is undone is no longer asked about.
	before := refusedNow(x.env, pa)
	wr(t, pa.root+"/notes.md", "new\n")
	if n := refusedChanged(x.env, pa, before); len(n) != 1 {
		t.Fatalf("%+v", n)
	}
	before = refusedNow(x.env, pa)
	wr(t, pa.root+"/notes.md", "old\n")
	if n := refusedChanged(x.env, pa, before); len(n) != 0 || len(changedEntries(x.env, pa)) != 0 {
		t.Errorf("%+v", n)
	}
	if err := seenRefused(x.env, pa); err != nil {
		t.Errorf("nothing to record: %v", err)
	}

	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return
	}
	before = refusedNow(x.env, pa)
	wr(t, pa.root+"/notes.md", "newer\n")
	dir := strings.TrimSuffix(path, "/declined.json")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if n := refusedChanged(x.env, pa, before); len(n) != 2 || n[1].Kind != agents.NoticeWarning {
		t.Errorf("%+v", n)
	}
}

func TestAChangedRefusedEntryThatCannotBeBackedUpIsOnlyRefused(t *testing.T) {
	x, cfg := refuse(t, "extra", func(p string) { wr(t, p+"/a.md", "a") })
	wr(t, x.personalRoot+"/extra/a.md", "b")
	x.set("FAKE_NEWTOP", "extra")
	// gentle-ai writes a file over the folder's place only when it is one.
	removeAll(t, x.personalRoot+"/extra")
	x.run("personal")
	removeAll(t, x.personalRoot+"/extra")
	wr(t, x.personalRoot+"/extra/a.md", "c")
	wr(t, x.personalRoot+"/extra/state.db", "d")
	q := item(t, x.pending("personal"), agents.NoticeNewEntry, "extra").Question
	if q.Yes != "" || q.No == "" || !strings.Contains(q.Text, "It cannot be backed up") {
		t.Errorf("%+v", q)
	}
	if _, err := Apply(x.env, cfg, nil, []Answer{{Item{Profiles: []string{"personal"}, Question: q}, agents.ChoiceNo}}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewReadFailures(t *testing.T) {
	x, cfg := pendingSetup(t)
	items := x.pending("personal")
	instr := x.personal(t).instr
	if err := os.Remove(instr); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(instr, 0o755); err != nil {
		t.Fatal(err)
	}
	var bad *agents.InputError
	if found, err := Look(x.env, x.cfg, []string{"personal"}); err != nil || len(found.Problems) != 1 || !errors.As(found.Problems[0].Err, &bad) {
		t.Errorf("an instruction file that cannot be read: %+v %v", found, err)
	}
	if _, err := Apply(x.env, cfg, []string{"personal"}, all(items, agents.ChoiceYes)); err == nil {
		t.Error("applied")
	}
	if _, err := Pending(x.env, x.cfg, []string{"nobody"}); err == nil {
		t.Error("unknown profile")
	}
}

// A block that is not gentle-ai's can only be kept.
func TestAnUnknownBlockThatMayBeTheUsersCanOnlyBeKept(t *testing.T) {
	x, _ := pendingSetup(t)
	p := x.personal(t)
	wr(t, p.instr, rd(t, p.instr)+"<!-- mine -->\nwords\n<!-- /mine -->\n")
	q := item(t, x.pending("personal"), agents.NoticeBlock, "mine").Question
	if q.Yes == "" || q.No != "" {
		t.Errorf("%+v", q)
	}
}

// What a sync raises again is not carried twice, and what is gone is not asked.
func TestPendingThingsAreCarriedOnceAndOnlyWhileTheyExist(t *testing.T) {
	x, _ := plainSetup(t, "notes.md", nil)
	pa := x.personal(t)
	entry := agents.Notice{Kind: agents.NoticeNewEntry, Subject: "notes.md"}
	text := agents.Notice{Kind: agents.NoticeText, Subject: "loose line"}
	wr(t, pa.instr, rd(t, pa.instr)+"loose line\n")
	cm := pa.p.PostRules.InstructionFile
	previous := &LastSync{Notices: []agents.Notice{entry, text}}
	if got := carried(x.env, pa, previous, nil); cm == nil || len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if got := carried(x.env, pa, previous, []agents.Notice{entry, text}); len(got) != 0 {
		t.Errorf("twice: %+v", got)
	}
	if err := os.Remove(pa.root + "/notes.md"); err != nil {
		t.Fatal(err)
	}
	if got := pendingEntries(x.env, pa, previous.Notices); len(got) != 0 {
		t.Errorf("gone: %v", got)
	}
}

func TestAnswersThatCannotBeStaged(t *testing.T) {
	x, cfg := plainSetup(t, "notes.md", nil)
	pl := &plan{decisions: map[string]*config.Decision{}}
	q := agents.Question{Kind: agents.NoticeHeading, Subject: "H"}
	loaded := x.reload(cfg)
	if err := pl.add(x.env, loaded, "nobody", q, agents.ChoiceYes); err == nil {
		t.Error("unknown profile")
	}
	p := x.personal(t)
	if err := os.Remove(p.instr); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.instr, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := pl.add(x.env, loaded, "personal", q, agents.ChoiceYes); err == nil {
		t.Error("unreadable instruction file")
	}
}

// A broken file of the user's stops the whole review, naming the file.
func TestABrokenTemplateStopsApply(t *testing.T) {
	x := newT(t)
	x.run("personal")
	x.orchestratorEdit("## Capture and correction", "## New part\n\nwords\n\n## Capture and correction")
	x.run("personal")
	cfg := x.writeConfig()
	items := x.pending("personal")
	added := item(t, items, agents.NoticeHeading, "New part")
	p, err := findProfile(x.reload(cfg), "personal")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range p.Rules.Allowed() {
		if path != x.nrTarget {
			wr(t, path, rd(t, path)+"<!-- upstream:broken\n")
		}
	}
	var bad *agents.InputError
	if _, err := Apply(x.env, cfg, []string{"personal"}, []Answer{{added, agents.ChoiceYes}}); !errors.As(err, &bad) {
		t.Errorf("%v", err)
	}
}

func TestAcceptSaysWhenTheRefusedEntriesCannotBeRecorded(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that cannot be written")
	}
	x, cfg := refuse(t, "notes.md", nil)
	x.set("FAKE_NEWTOP", "notes.md")
	x.run("personal")
	dir := strings.TrimSuffix(declinedPath(x.env, "personal"), "/declined.json")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	res, err := Accept(x.env, cfg, "personal")
	if err == nil && !strings.Contains(joined(res), "could not be recorded as seen") {
		t.Errorf("%+v", res)
	}
}
