package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fsutil"
)

type killed struct{}

// cutAtWrite runs do and cuts it short before its nth write; it reports whether it
// got that far.
func cutAtWrite(n int, do func()) (cut bool) {
	count := 0
	fsutil.BeforeWrite = func(string) {
		if count++; count == n {
			panic(killed{})
		}
	}
	defer func() {
		fsutil.BeforeWrite = nil
		if r := recover(); r != nil {
			if _, ok := r.(killed); !ok {
				panic(r)
			}
			cut = true
		}
	}()
	do()
	return false
}

// everything is a profile with one question of each sort.
func everything(t *testing.T) (*tt, string) {
	t.Helper()
	x := newT(t)
	x.set("FAKE_NEWTOP", "newthing.md")
	x.set("FAKE_LIST", "newthing.md")
	x.run("personal")
	md := rd(t, x.fix+"/claude.md")
	from, to := strings.Index(md, "## Capture and correction"), strings.Index(md, "## Consent and inspection")
	md = md[:from] + "## New part\n\nnew words\n\n" + md[to:]
	wr(t, x.fix+"/claude.md", md+"<!-- gentle-ai:alpha -->\nalpha\n<!-- /gentle-ai:alpha -->\nloose line\n")
	x.orchestratorEdit("## Consent and inspection", "## Consent and inspection\n\nA line gentle-ai added.")
	x.run("personal")
	x.set("FAKE_NEWTOP", "")
	x.set("FAKE_LIST", "")
	return x, x.writeConfig()
}

// outcome is what answers leave on disk.
func (x *tt) outcome(t *testing.T, cfg string) string {
	t.Helper()
	p, err := findProfile(x.reload(cfg), "personal")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	fmt.Fprintln(&b, rd(t, cfg))
	for _, path := range p.Rules.Allowed() {
		fmt.Fprintln(&b, rd(t, path))
	}
	fmt.Fprintln(&b, rememberedNames(x.env, "personal"), readDeclined(x.env, "personal"))
	_, err = os.Lstat(x.personalRoot + "/newthing.md")
	fmt.Fprintln(&b, err == nil)
	return b.String()
}

func (x *tt) asked(t *testing.T, cfg string) (out []string) {
	t.Helper()
	x.cfg = x.reload(cfg)
	for _, it := range x.pending("personal") {
		out = append(out, it.Question.Kind+" "+it.Question.Subject)
	}
	slices.Sort(out)
	return out
}

// A run killed at any write loses no answer: the next run finishes it, or it is
// all asked again. The same holds when the unfinished backup is restored.
func TestAReviewKilledAtAnyWriteNeverLosesAnAnswer(t *testing.T) {
	for _, choice := range []agents.Choice{agents.ChoiceYes, agents.ChoiceNo} {
		x, cfg := everything(t)
		before := x.asked(t, cfg)
		if len(before) < 5 {
			t.Fatalf("setup: %v", before)
		}
		writes := 0
		fsutil.BeforeWrite = func(string) { writes++ }
		_, err := Apply(x.env, cfg, []string{"personal"}, all(x.pending("personal"), choice))
		fsutil.BeforeWrite = nil
		if err != nil {
			t.Fatal(err)
		}
		x.cfg = x.reload(cfg)
		x.run("personal")
		left := x.asked(t, cfg)
		for n := 1; n <= writes; n++ {
			for _, restore := range []bool{false, true} {
				x, cfg := everything(t)
				if !cutAtWrite(n, func() { _, _ = Apply(x.env, cfg, []string{"personal"}, all(x.pending("personal"), choice)) }) {
					continue
				}
				x.cfg = x.reload(cfg)
				restored := false
				if restore {
					sts, err := Status(x.env, x.cfg, []string{"personal"})
					if err != nil || len(sts[0].Unfinished) == 0 {
						continue // status suggests no restore here
					}
					id := sts[0].Unfinished[0]
					FinishReview(x.env, "personal", id)
					x.cfg = x.reload(cfg)
					if _, err := Restore(x.env, x.cfg, "personal", id); err != nil {
						t.Fatalf("write %d: restore: %v", n, err)
					}
					restored = true
				} else {
					FinishReview(x.env, "", "")
				}
				x.cfg = x.reload(cfg)
				x.run("personal")
				got := x.asked(t, cfg)
				done := slices.Equal(got, left)
				again := !slices.ContainsFunc(before, func(q string) bool { return !slices.Contains(got, q) })
				if !done && !again {
					t.Errorf("choice %v, killed at write %d, restored %v: asks %v, wanted all of %v or %v", choice, n, restored, got, before, left)
				}
				if again && strings.Contains(x.outcome(t, cfg), "- heading: New part") {
					t.Errorf("choice %v, write %d: config kept an answer that is asked again", choice, n)
				}
			}
		}
	}
}

// Files the user changed after the kill are theirs: the interrupted answers are
// taken back, not written over them.
func TestAnInterruptedReviewDoesNotOverwriteLaterEdits(t *testing.T) {
	x, cfg := everything(t)
	seen := false
	for n := 1; !seen; n++ {
		x, cfg = everything(t)
		if !cutAtWrite(n, func() { _, _ = Apply(x.env, cfg, []string{"personal"}, all(x.pending("personal"), agents.ChoiceYes)) }) {
			t.Fatal("never got to the config")
		}
		seen = exists(journalPath(x.env)) && strings.Contains(rd(t, cfg), "gentle-ai:alpha")
	}
	edited := rd(t, cfg) + "# mine\n"
	wr(t, cfg, edited)
	p, _ := findProfile(x.reload(cfg), "personal")
	template := ""
	for _, path := range p.Rules.Allowed() {
		if path != x.nrTarget {
			template = path
		}
	}
	wr(t, template, rd(t, template)+"\nmy own line\n")
	notes := FinishReview(x.env, "", "")
	if len(notes) == 0 || !strings.Contains(strings.Join(notes, "\n"), "finished saving") {
		t.Errorf("notes=%v", notes)
	}
	if rd(t, cfg) != edited || !strings.Contains(rd(t, template), "my own line") || exists(journalPath(x.env)) {
		t.Error("overwritten")
	}
	// What the settings record is never taken back, whatever was edited since.
	if got := x.asked(t, cfg); slices.ContainsFunc(got, func(q string) bool { return strings.Contains(q, "gentle-ai:alpha") }) {
		t.Errorf("asked again: %v", got)
	}
}

// interrupted is a review killed just before it wrote the config.
func interrupted(t *testing.T) (*tt, string) {
	t.Helper()
	x, cfg := everything(t)
	answers := all(x.pending("personal"), agents.ChoiceYes)
	fsutil.BeforeWrite = func(path string) {
		if path == cfg {
			panic(killed{})
		}
	}
	defer func() { fsutil.BeforeWrite = nil }()
	func() {
		defer func() { recover() }()
		_, _ = Apply(x.env, cfg, []string{"personal"}, answers)
	}()
	if !ReviewInterrupted(x.env) {
		t.Fatal("no journal")
	}
	return x, cfg
}

func (x *tt) journal(t *testing.T) (j journal) {
	t.Helper()
	if err := json.Unmarshal([]byte(rd(t, journalPath(x.env))), &j); err != nil {
		t.Fatal(err)
	}
	return j
}

func (x *tt) store(t *testing.T, j journal) {
	t.Helper()
	if err := j.save(x.env); err != nil {
		t.Fatal(err)
	}
}

func finished(t *testing.T, x *tt, want string) {
	t.Helper()
	got := strings.Join(FinishReview(x.env, "", ""), "\n")
	if !strings.Contains(got, want) {
		t.Errorf("want %q in %q", want, got)
	}
}

func TestAJournalThatCannotBeUsed(t *testing.T) {
	x, cfg := interrupted(t)
	good := rd(t, cfg)
	wr(t, cfg, "not: [valid")
	finished(t, x, "your settings have a problem")
	if !ReviewInterrupted(x.env) {
		t.Error("dropped while the settings are broken")
	}
	wr(t, cfg, good)
	wr(t, journalPath(x.env), "{broken")
	finished(t, x, "cannot be read")
	if ReviewInterrupted(x.env) || FinishReview(x.env, "", "") != nil {
		t.Error("kept")
	}
}

// The journal is data on disk: it writes only what a review writes.
func TestAJournalWritesNothingElse(t *testing.T) {
	x, _ := interrupted(t)
	j := x.journal(t)
	stranger := x.dir + "/stranger"
	data := []byte("x")
	j.Files = append(j.Files, fileChange{Path: stranger, After: &data, Mode: 0o600},
		fileChange{Path: x.personalRoot + "/not-refused.log", After: &data, Mode: 0o600})
	j.Backups = append(j.Backups, journalBackup{"nobody", "20000101T000000Z"})
	x.store(t, j)
	finished(t, x, "finished saving")
	if exists(stranger) || exists(x.personalRoot+"/not-refused.log") {
		t.Error("wrote outside")
	}
}

func TestAnUndoThatWasCutShortIsFinished(t *testing.T) {
	x, cfg := interrupted(t)
	plain, plainCfg := everything(t)
	before := plain.asked(t, plainCfg)
	j := x.journal(t)
	j.undo()
	x.store(t, j)
	finished(t, x, "finished taking back")
	if got := x.asked(t, cfg); !slices.Equal(got, before) {
		t.Errorf("%v want %v", got, before)
	}
}

func TestAnInterruptedReviewThatStillCannotBeWritten(t *testing.T) {
	x, cfg := interrupted(t)
	// A folder where a file belongs can be neither read nor written.
	j := x.journal(t)
	path := j.Files[len(j.Files)-1].Path
	if path != cfg {
		t.Fatalf("the config is not last: %s", path)
	}
	record := declinedPath(x.env, "personal")
	j.Files = append(j.Files, fileChange{Path: record, Mode: 0o600})
	x.store(t, j)
	if err := os.RemoveAll(record); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(record+"/x", 0o755); err != nil {
		t.Fatal(err)
	}
	finished(t, x, "could not put")
	if !ReviewInterrupted(x.env) {
		t.Error("the journal must stay while a file cannot be put back")
	}
}

func TestFinishingSaysWhatTheRulesCouldNotBring(t *testing.T) {
	x, _ := interrupted(t)
	for _, block := range []func(){
		func() { removeAll(t, x.nrTarget); _ = os.MkdirAll(x.nrTarget+"/x", 0o755) },
	} {
		block()
		finished(t, x, "run kunshi sync")
	}
}

// A write that fails halfway takes everything back and leaves no journal.
func TestAFailedWriteDuringApplyLeavesNoJournal(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that cannot be written")
	}
	for _, locked := range []func(x *tt, cfg string) string{
		func(x *tt, cfg string) string { return filepath.Dir(cfg) },
		func(x *tt, cfg string) string { return filepath.Dir(declinedPath(x.env, "personal")) },
	} {
		x, cfg := everything(t)
		before := x.asked(t, cfg)
		answers := all(x.pending("personal"), agents.ChoiceYes)
		dir := locked(x, cfg)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		fsutil.BeforeWrite = func(path string) {
			if filepath.Dir(path) == dir {
				_ = os.Chmod(dir, 0o500)
			}
		}
		_, err := Apply(x.env, cfg, []string{"personal"}, answers)
		fsutil.BeforeWrite = nil
		_ = os.Chmod(dir, 0o700)
		if err == nil {
			t.Fatalf("%s: applied", dir)
		}
		FinishReview(x.env, "", "")
		if got := x.asked(t, cfg); ReviewInterrupted(x.env) || !slices.Equal(got, before) {
			t.Errorf("%s: %v want %v", dir, got, before)
		}
	}
}

// A record that did not exist is removed again when the answers are taken back,
// and what cannot be put back keeps the journal for the next run.
func TestWhatCannotBePutBackIsSaidAndKept(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that cannot be written")
	}
	x, cfg := everything(t)
	answers := all(x.pending("personal"), agents.ChoiceYes)
	p, err := findProfile(x.reload(cfg), "personal")
	if err != nil {
		t.Fatal(err)
	}
	var folder string
	for _, path := range p.Rules.Allowed() {
		if path != x.nrTarget {
			folder = filepath.Dir(path)
		}
	}
	// The template is written, then neither the config nor it can be again.
	fsutil.BeforeWrite = func(path string) {
		if path == cfg {
			_ = os.Chmod(folder, 0o500)
			_ = os.Chmod(filepath.Dir(cfg), 0o500)
		}
	}
	res, err := Apply(x.env, cfg, []string{"personal"}, answers)
	fsutil.BeforeWrite = nil
	_ = os.Chmod(folder, 0o700)
	_ = os.Chmod(filepath.Dir(cfg), 0o700)
	if err == nil || !strings.Contains(strings.Join(res.Notes, "\n"), "could not put") || !ReviewInterrupted(x.env) {
		t.Fatalf("%v %v", err, res.Notes)
	}
	finished(t, x, "finished taking back")
}

// Failures before the first write leave nothing to take back.
func TestAFailureBeforeTheFirstWriteChangesNothing(t *testing.T) {
	for name, hook := range map[string]func(x *tt, cfg, path string){
		"the config stops parsing": func(x *tt, cfg, path string) {
			if strings.HasSuffix(path, "unfinished") {
				fsutil.BeforeWrite = nil
				wr(t, cfg, "not: [valid")
			}
		},
		"the journal cannot be stored": func(x *tt, cfg, path string) {
			if path == journalPath(x.env) {
				_ = os.MkdirAll(path+"/x", 0o755)
			}
		},
		"the marker cannot be written": func(x *tt, cfg, path string) {
			if strings.HasSuffix(path, "unfinished") {
				_ = os.MkdirAll(path+"/x", 0o755)
			}
		},
	} {
		x, cfg := everything(t)
		answers := all(x.pending("personal"), agents.ChoiceYes)
		template := x.outcome(t, cfg)
		original := rd(t, cfg)
		fsutil.BeforeWrite = func(path string) { hook(x, cfg, path) }
		_, err := Apply(x.env, cfg, []string{"personal"}, answers)
		fsutil.BeforeWrite = nil
		if err == nil {
			t.Fatalf("%s: applied", name)
		}
		wr(t, cfg, original)
		removeAll(t, journalPath(x.env))
		if x.outcome(t, cfg) != template {
			t.Errorf("%s: something changed", name)
		}
	}
}

// An agent without review rules of its own answers only the generic questions.
func TestAProfileWhoseAgentHasNothingToReview(t *testing.T) {
	x := newT(t)
	wr(t, x.dir+"/codex/AGENTS.md", "x\n")
	text := "gentle_ai: " + x.dir + "/gentle-ai\nprofiles:\n  - name: c\n    agent: codex\n    root: " + x.dir + "/codex\n"
	wr(t, x.dir+"/c.yaml", text)
	cfg := x.reload(x.dir + "/c.yaml")
	if items, err := Pending(x.env, cfg, nil); err != nil || len(items) != 0 {
		t.Errorf("%v %v", items, err)
	}
	pl := &plan{decisions: map[string]*config.Decision{}}
	if err := pl.add(x.env, cfg, "c", agents.Question{Kind: agents.NoticeHeading}, agents.ChoiceYes); err == nil {
		t.Error("answered")
	}
}
