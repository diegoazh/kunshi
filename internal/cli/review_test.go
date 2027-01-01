package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/engine"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/runlock"
)

const (
	up, down, enter = "\x1b[A", "\x1b[B", "\r"
	twoBlocks       = "<!-- gentle-ai:alpha -->\nalpha rules\n<!-- /gentle-ai:alpha -->\n<!-- gentle-ai:beta -->\nbeta rules\n<!-- /gentle-ai:beta -->\n"
)

// keys hands out one scripted chunk per read, as a terminal does per key.
type keys []string

func (k *keys) Read(p []byte) (int, error) {
	if len(*k) == 0 {
		return 0, io.EOF
	}
	n := copy(p, (*k)[0])
	*k = (*k)[1:]
	return n, nil
}

// pendingFx is a synced profile with two new blocks to decide about.
func pendingFx(t *testing.T) *fx {
	t.Helper()
	x := newFx(t)
	os.WriteFile(x.dir+"/claude.md", []byte(claudeMD+twoBlocks), 0o644)
	if code, out, errw := x.run("sync", "--config", x.cfg); code != 0 {
		t.Fatalf("setup: %d %s %s", code, out, errw)
	}
	return x
}

// review runs `kunshi review` on a terminal where the user types script.
func (x *fx) review(script ...string) (int, string, string) {
	x.t.Helper()
	k := keys(script)
	x.stdinReader, x.tty, x.raw = &k, true, new(rawState)
	defer func() { x.stdinReader, x.tty, x.raw = nil, false, nil }()
	code, out, errw := x.run("review", "--config", x.cfg)
	return code, out, errw
}

func (x *fx) config() string {
	b, _ := os.ReadFile(x.cfg)
	return string(b)
}

func TestSyncEndsWithOneLineWhenSomethingIsPending(t *testing.T) {
	x := newFx(t)
	os.WriteFile(x.dir+"/claude.md", []byte(claudeMD+twoBlocks), 0o644)
	code, out, _ := x.run("sync", "--config", x.cfg)
	if code != 0 || !strings.HasSuffix(out, "\n2 things to review: kunshi review\n") || strings.Contains(out, "alpha") {
		t.Errorf("code=%d\n%q", code, out)
	}
	code, out, _ = x.run("sync", "--verbose", "--config", x.cfg)
	if !strings.Contains(out, `"gentle-ai:alpha"`) || !strings.HasSuffix(out, "\n2 things to review: kunshi review\n") {
		t.Errorf("verbose:\n%s", out)
	}
	os.WriteFile(x.dir+"/claude.md", []byte(claudeMD+"<!-- gentle-ai:alpha -->\na\n<!-- /gentle-ai:alpha -->\n"), 0o644)
	if _, out, _ = x.run("sync", "--config", x.cfg); !strings.HasSuffix(out, "\n1 thing to review: kunshi review\n") {
		t.Errorf("one:\n%s", out)
	}
}

func TestReviewAsksOneAtATimeAndAppliesAtTheEnd(t *testing.T) {
	x := pendingFx(t)
	code, out, errw := x.review(enter, down, enter)
	if code != 0 {
		t.Fatalf("%d\n%s\n%s", code, out, errw)
	}
	for _, w := range []string{"personal · 1 of 2", "personal · 2 of 2", `under the name "alpha"`, "+ alpha rules", "> Yes, keep them", "No, remove them", "Decide later", "q to quit",
		"Your answers:", "Backup: personal 20261203T190000Z", "Done."} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
	if !strings.Contains(x.md(), "alpha rules") || strings.Contains(x.md(), "beta rules") {
		t.Errorf("md=%s", x.md())
	}
	code, out, _ = x.review()
	if code != 0 || out != "Nothing to review.\n" {
		t.Errorf("again: %d %q", code, out)
	}
	if _, out, _ = x.run("sync", "--config", x.cfg); strings.Contains(out, "review") {
		t.Errorf("sync:\n%s", out)
	}
}

func TestReviewArrowsWrapAndLaterStaysPending(t *testing.T) {
	x := pendingFx(t)
	before := x.config()
	code, out, _ := x.review(up, enter, down+down+up+down, enter)
	if code != 0 || x.config() != before || !strings.Contains(out, "Nothing was changed") {
		t.Errorf("%d\n%s", code, out)
	}
	if _, out, _ = x.run("sync", "--config", x.cfg); !strings.Contains(out, "2 things to review") {
		t.Errorf("%s", out)
	}
}

func TestQuittingMidwayChangesNothing(t *testing.T) {
	for name, key := range map[string]string{"q": "q", "esc": "\x1b", "ctrl-c": "\x03", "end of input": ""} {
		x := pendingFx(t)
		before, md := x.config(), x.md()
		script := []string{enter}
		if key != "" {
			script = append(script, "\x1b[C", key)
		}
		code, out, _ := x.review(script...)
		if code != 0 || x.config() != before || x.md() != md || !strings.Contains(out, "Quit. Nothing was changed.") {
			t.Errorf("%s: %d\n%s", name, code, out)
		}
	}
}

func TestReviewRestoresTheTerminal(t *testing.T) {
	x := pendingFx(t)
	k := keys{"q"}
	state := new(rawState)
	x.stdinReader, x.tty, x.raw = &k, true, state
	x.run("review", "--config", x.cfg)
	if state.entered != 1 || state.restored != 1 {
		t.Errorf("%+v", state)
	}
}

func TestReviewWithoutATerminalListsAndDoesNotAsk(t *testing.T) {
	x := pendingFx(t)
	before := x.config()
	code, out, _ := x.run("review", "--config", x.cfg)
	for _, w := range []string{"2 things to review", "personal · 1 of 2", `"alpha"`, `"beta"`, "run `kunshi review` in a terminal", "kunshi accept --profile"} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
	if code != 0 || x.config() != before {
		t.Errorf("code=%d", code)
	}
}

func TestReviewNamesTheFileThatIsMalformed(t *testing.T) {
	x := pendingFx(t)
	good := x.config()
	os.WriteFile(x.cfg, []byte(good+"    bogus: 1\n"), 0o644)
	code, _, errw := x.review(enter)
	if code != 1 || !strings.Contains(errw, "Nothing was changed") || !strings.Contains(errw, x.cfg) || !strings.Contains(errw, "bogus") {
		t.Errorf("config: %d %q", code, errw)
	}
	os.WriteFile(x.cfg, []byte(good), 0o644)
	os.WriteFile(x.home+"/.claude/CLAUDE.md", []byte("<!-- gentle-ai:alpha -->\n"), 0o644)
	code, _, errw = x.review(enter)
	if code != 1 || !strings.Contains(errw, "Nothing was changed") || !strings.Contains(errw, "CLAUDE.md") || !strings.Contains(errw, "never closed") {
		t.Errorf("instruction file: %d %q", code, errw)
	}
}

func TestReviewCleansWhatItShows(t *testing.T) {
	x := newFx(t)
	os.WriteFile(x.dir+"/claude.md", []byte(claudeMD+"<!-- gentle-ai:alpha -->\nbad\x1b]0;title\x07\n<!-- /gentle-ai:alpha -->\n"), 0o644)
	x.run("sync", "--config", x.cfg)
	_, out, _ := x.review("q")
	if strings.Contains(out, "\x1b]") || !strings.Contains(out, `bad\x1b]0;title\x07`) {
		t.Errorf("%q", out)
	}
}

func TestPickShowsBothVersionsAndReturnsTheChoice(t *testing.T) {
	var out bytes.Buffer
	for _, c := range []struct {
		script keys
		want   int
		quit   bool
	}{
		{keys{enter}, 0, false},
		{keys{"j", "\n"}, 1, false},
		{keys{"\x1bOB", "\x1bOB", "k", enter}, 1, false},
		{keys{"\x1bx", "zz\x1b[1;5C", "Q"}, 0, true},
		{keys{"\x04"}, 0, true},
	} {
		script := c.script
		got, ok := pick(&out, newKeys(context.Background(), &script, nil).next, wide, []string{"a", "b", "c"}, 0)
		if ok == c.quit || (ok && got != c.want) {
			t.Errorf("%q: got %d ok=%v", c.script, got, ok)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, _ := io.Pipe()
	if _, ok := pick(&out, newKeys(ctx, r, nil).next, wide, []string{"a"}, 0); ok {
		t.Error("a cancelled run must quit")
	}
	if !slices.Equal(decodeKeys([]byte("q\x1b")), []key{keyQuit, keyQuit}) {
		t.Error("escape alone quits")
	}
}

// addRules returns the config with more post_rules.
func (x *fx) addRules(rules string) string {
	return strings.Replace(x.config(), "first_block: core\n", "first_block: core\n"+rules, 1)
}

// A failure while applying puts everything back and says so.
func TestReviewSaysWhatHappenedWhenApplyingFails(t *testing.T) {
	x := pendingFx(t)
	os.WriteFile(x.home+"/.claude/settings.json", []byte("not json"), 0o644)
	os.WriteFile(x.cfg, []byte(x.addRules("      output_style: Concise\n")), 0o644)
	before, md := x.config(), x.md()
	code, out, errw := x.review(down, enter, down, enter)
	if code != 1 || x.config() != before || x.md() != md || !strings.Contains(errw, "Nothing was changed") || !strings.Contains(errw, "restored profile") {
		t.Errorf("%d\n%s\n%s", code, out, errw)
	}
}

func TestSyncSaysWhenItCannotCheckWhatIsPending(t *testing.T) {
	x := pendingFx(t)
	tpl := x.dir + "/tpl.md"
	os.WriteFile(tpl, []byte("<!-- upstream:\n"), 0o644)
	os.WriteFile(x.cfg, []byte(x.addRules("      native_review:\n        target: '"+x.dir+"/out.md'\n        template: '"+tpl+"'\n        source_block: gentle-ai:orchestrator\n")), 0o644)
	code, out, _ := x.run("sync", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "could not check what there is to review") || !strings.Contains(out, tpl) || !strings.Contains(out, "line 1 is not complete") {
		t.Errorf("%d\n%s", code, out)
	}
	code, _, errw := x.run("review", "--config", x.cfg)
	if code != 1 || !strings.Contains(errw, "Fix that file") || !strings.Contains(errw, tpl) {
		t.Errorf("%d %s", code, errw)
	}
}

// A terminal that cannot be switched is treated as none.
func TestReviewListsWhenTheTerminalCannotBeSwitched(t *testing.T) {
	x := pendingFx(t)
	x.tty = true
	var out, errw bytes.Buffer
	rt := Runtime{Env: engine.Env{Home: x.home, StateDir: x.dir + "/state"}, Stdin: &keys{}, StdinIsTerminal: func() bool { return true },
		RawMode: func() (func(), error) { return nil, errors.New("no") }}
	if code := Run(context.Background(), []string{"review", "--config", x.cfg}, rt, &out, &errw); code != 0 || !strings.Contains(out.String(), "2 things to review:") {
		t.Errorf("%d %s %s", code, &out, &errw)
	}
	if code, _, e := x.run("review", "--config", x.cfg, "--profile", "nobody"); code != 1 || !strings.Contains(e, "nobody") {
		t.Errorf("%d %s", code, e)
	}
}

func TestRawModeNeedsATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if rawMode(f, f) != nil {
		t.Error("the null device is not a terminal")
	}
}

// rewrittenFx is a profile with a part the user rewrote that gentle-ai then
// changed, with no older text to merge from.
func rewrittenFx(t *testing.T) (*fx, string) {
	t.Helper()
	x := newFx(t)
	tpl := x.dir + "/tpl.md"
	os.WriteFile(tpl, []byte("## Rule\n\nmy words\n"), 0o644)
	os.WriteFile(x.dir+"/claude.md", []byte(claudeMD+"<!-- gentle-ai:orchestrator -->\n## Rule\n\ntheir words\n<!-- /gentle-ai:orchestrator -->\n"), 0o644)
	os.WriteFile(x.cfg, []byte(strings.Replace(x.config(), "drop_blocks: [gentle-ai:persona]", "drop_blocks: [gentle-ai:persona, gentle-ai:orchestrator]", 1)+
		"      native_review:\n        target: '"+x.dir+"/out.md'\n        template: '"+tpl+"'\n        source_block: gentle-ai:orchestrator\n"+
		"        adapted_sections:\n          - {heading: Rule, upstream_sha256: "+strings.Repeat("0", 64)+"}\n"), 0o644)
	if code, out, errw := x.run("sync", "--config", x.cfg); code != 0 || !strings.Contains(out, "1 thing to review") {
		t.Fatalf("setup: %d %s %s", code, out, errw)
	}
	return x, tpl
}

func TestReviewLetsTheUserPickAVersion(t *testing.T) {
	x, tpl := rewrittenFx(t)
	code, out, _ := x.review(enter, "q")
	if code != 0 || !strings.Contains(out, "Quit. Nothing was changed.") {
		t.Errorf("%d %s", code, out)
	}
	code, out, errw := x.review(enter, down, enter)
	for _, w := range []string{"Your version:\n    ## Rule", "my words", "gentle-ai's version:", "their words", "> Keep my version", "Use gentle-ai's version"} {
		if !strings.Contains(out, w) {
			t.Errorf("lacks %q:\n%s", w, out)
		}
	}
	b, _ := os.ReadFile(tpl)
	if code != 0 || !strings.Contains(string(b), "their words") {
		t.Errorf("%d %q %s", code, b, errw)
	}
}

// keysThen runs do before handing out the last chunk.
type keysThen struct {
	keys
	do func()
}

func (k *keysThen) Read(p []byte) (int, error) {
	if len(k.keys) == 1 {
		k.do()
	}
	return k.keys.Read(p)
}

func TestReviewDoesNotApplyWhatChangedWhileAsking(t *testing.T) {
	x, tpl := rewrittenFx(t)
	x.tty, x.raw = true, new(rawState)
	x.stdinReader = &keysThen{keys{down, enter}, func() { os.WriteFile(tpl, []byte("## Rule\n\nedited meanwhile\n"), 0o644) }}
	code, out, errw := x.run("review", "--config", x.cfg)
	b, _ := os.ReadFile(tpl)
	if code != 0 || !strings.Contains(out, "changed while you were answering") || !strings.Contains(string(b), "edited meanwhile") {
		t.Errorf("%d %s %s", code, out, errw)
	}
}

// An incomplete rollback is never reported as "nothing was changed".
func TestAnIncompleteRollbackIsNotCalledNoChange(t *testing.T) {
	for _, note := range []string{"p: RESTORE INCOMPLETE: x", "could not put /c back: denied"} {
		var out bytes.Buffer
		printApplyFailure(&out, errors.New("boom"), []string{note})
		if strings.Contains(out.String(), "Nothing was changed") || !strings.Contains(out.String(), note) || !strings.Contains(out.String(), "not everything could be put back") {
			t.Errorf("%s", &out)
		}
	}
}

// internalNames must not reach the user without --verbose.
var internalNames = []string{"native_review", "template", "upstream", "hash", "instruction_file", "keep_blocks", "drop_blocks", "post_rules", "post-rules", "output_style", "mcp_guard", "mcpServers"}

func noInternalNames(t *testing.T, out string) {
	t.Helper()
	for _, name := range internalNames {
		if strings.Contains(strings.ToLower(out), strings.ToLower(name)) {
			t.Errorf("internal name %q in:\n%s", name, out)
		}
	}
}

func TestEveryNoticeHasAPlainWording(t *testing.T) {
	kinds := []string{agents.NoticeBlock, agents.NoticeText, agents.NoticeMissingBlock, agents.NoticeNativeReview, agents.NoticeSection, agents.NoticeHeading, agents.NoticeRemoved, agents.NoticeLinked, agents.NoticeOutsideState}
	for _, n := range []int{1, 2} {
		var out bytes.Buffer
		var notices []agents.Notice
		for _, k := range kinds {
			for i := range n {
				notices = append(notices, agents.Notice{Kind: k, Subject: []string{"one", "two"}[i], Text: "native_review: upstream template hash mcpServers post-rules"})
			}
		}
		printNotices(&out, []engine.ProfileResult{{Name: "p", Notices: notices}}, false)
		noInternalNames(t, out.String())
		if !strings.Contains(out.String(), "\nNotes:\n") {
			t.Errorf("%s", &out)
		}
	}
}

func TestSyncAndStatusSpeakPlainlyAboutWhatIsPending(t *testing.T) {
	x, _ := rewrittenFx(t)
	code, out, _ := x.run("status", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "\n  1 thing to review: kunshi review\n") || strings.Contains(out, "optional") {
		t.Errorf("status: %d\n%s", code, out)
	}
	noInternalNames(t, strings.ReplaceAll(out, x.dir, ""))
	_, out, _ = x.run("sync", "--config", x.cfg)
	noInternalNames(t, strings.ReplaceAll(out, x.dir, ""))
	os.WriteFile(x.home+"/.claude/CLAUDE.md", []byte("<!-- core -->\nmine\n<!-- /core -->\n<!-- gentle-ai:persona -->\np\n<!-- /gentle-ai:persona -->\n"), 0o644)
	os.Remove(x.dir + "/out.md")
	code, out, _ = x.run("status", "--config", x.cfg)
	if code != 2 || !strings.Contains(out, "drift: ") {
		t.Errorf("drift: %d\n%s", code, out)
	}
	noInternalNames(t, strings.ReplaceAll(out, x.dir, ""))
}

func TestAConcurrentRunIsToldPlainlyThatKunshiIsRunning(t *testing.T) {
	x := pendingFx(t)
	lock, err := runlock.Acquire(x.dir + "/state")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	code, _, errw := x.run("sync", "--config", x.cfg)
	if code != 1 || !strings.Contains(errw, "kunshi is already running") || !strings.Contains(errw, "a review waiting for your answers") {
		t.Errorf("%d %q", code, errw)
	}
}

func wide() int { return 200 }

func from(keys <-chan key) func() (key, bool) {
	return func() (key, bool) {
		k, ok := <-keys
		return k, ok
	}
}

// screen is what a terminal cols wide shows after raw.
func screen(raw string, cols int) []string {
	lines := [][]rune{{}}
	r, c := 0, 0
	runes := []rune(raw)
	for i := 0; i < len(runes); i++ {
		switch ch := runes[i]; ch {
		case 0x1b:
			j, n := i+2, 0
			for ; runes[j] >= '0' && runes[j] <= '9'; j++ {
				n = n*10 + int(runes[j]-'0')
			}
			switch runes[j] {
			case 'A':
				r = max(0, r-max(n, 1))
			case 'K':
				lines[r] = nil
			case 'J':
				lines[r] = lines[r][:min(c, len(lines[r]))]
				lines = lines[:r+1]
			}
			i = j
		case '\n':
			r, c = r+1, 0
		case '\r':
			c = 0
		default:
			if c >= cols {
				r, c = r+1, 0
			}
			for len(lines) <= r {
				lines = append(lines, nil)
			}
			for len(lines[r]) <= c {
				lines[r] = append(lines[r], ' ')
			}
			lines[r][c], c = ch, c+1
		}
		for len(lines) <= r {
			lines = append(lines, nil)
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = string(l)
	}
	return out
}

func TestRedrawCountsScreenRows(t *testing.T) {
	options := []string{"Yes, take gentle-ai's change", "No, leave it where it is but stop backing it up", "Decide later"}
	for _, cols := range []int{20, 40, 71, 200} {
		keys := make(chan key, 3)
		keys <- keyDown
		keys <- keyDown
		keys <- keyUp
		close(keys)
		var out bytes.Buffer
		out.WriteString("the question\n")
		pick(&out, from(keys), func() int { return cols }, options, 0)
		got := screen(out.String(), cols)
		all := strings.Join(got, "")
		if got[0] != "the question" || strings.Count(all, ">") != 1 || strings.Count(all, "Decide") != 1 || !strings.Contains(all, "> No, leave") {
			t.Errorf("%d columns:\n%s", cols, strings.Join(got, "\n"))
		}
	}
	// The terminal gets narrower between two keys and wraps again what it shows.
	var cols atomic.Int32
	cols.Store(80)
	keys := make(chan key)
	var out bytes.Buffer
	done := make(chan struct{})
	go func() { pick(&out, from(keys), func() int { return int(cols.Load()) }, options, 0); close(done) }()
	keys <- keyDown
	keys <- keyUp
	cols.Store(30)
	keys <- keyDown
	close(keys)
	<-done
	last := out.String()[strings.LastIndex(out.String(), "\x1b[J"):]
	if !strings.Contains(out.String(), "\x1b[") || strings.Count(last, ">") != 1 {
		t.Errorf("%q", last)
	}
}

func TestALongDifferenceKeepsTheQuestionInView(t *testing.T) {
	diff := make([]string, 60)
	for i := range diff {
		diff[i] = "+ line"
	}
	items := []engine.Item{{Profiles: []string{"p"}, Question: agents.Question{Text: "Take it?", Diff: diff, Yes: "Yes", No: "No",
		Both: &agents.Versions{Why: "They differ.", Mine: diff, Theirs: diff}}}}
	keys := make(chan key, 2)
	keys <- keyEnter
	keys <- keyEnter
	var out bytes.Buffer
	ask(&out, &out, from(keys), func() (int, int) { return 80, 24 }, func() {}, items, 0)
	menus := strings.Split(out.String(), "Up/Down")
	for i, want := range []string{"Take it?", "They differ."} {
		lines := strings.Split(menus[i], "\n")
		if view := strings.Join(lines[max(0, len(lines)-20):], "\n"); !strings.Contains(view, want) {
			t.Errorf("menu %d without %q:\n%s", i, want, view)
		}
	}
}

// One key press answers at most the question on screen.
func TestKeysSentTogetherAnswerOneQuestion(t *testing.T) {
	x := pendingFx(t)
	code, out, _ := x.review(strings.Repeat(enter, 20))
	if code != 0 || !strings.Contains(out, "Quit. Nothing was changed.") || strings.Contains(out, "Done.") {
		t.Errorf("%d\n%s", code, out)
	}
}

// typedAhead holds what is waiting in the terminal until it is flushed.
type typedAhead struct{ waiting, later []string }

func (k *typedAhead) Read(p []byte) (int, error) {
	if len(k.waiting) > 0 {
		n := copy(p, k.waiting[0])
		k.waiting = k.waiting[1:]
		return n, nil
	}
	if len(k.later) == 0 {
		return 0, io.EOF
	}
	k.waiting, k.later = []string{k.later[0]}, k.later[1:]
	return k.Read(p)
}

func TestWhatWasTypedBeforeAQuestionIsDropped(t *testing.T) {
	x := pendingFx(t)
	k := &typedAhead{waiting: []string{enter, enter, enter}, later: []string{"q"}}
	x.stdinReader, x.tty, x.raw, x.flush = k, true, new(rawState), func() { k.waiting = nil }
	code, out, _ := x.run("review", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "Quit. Nothing was changed.") || strings.Contains(out, "2 of 2") {
		t.Errorf("%d\n%s", code, out)
	}
}

func TestTheHintDoesNotPromiseThatAcceptAnswersRemovedParts(t *testing.T) {
	var out bytes.Buffer
	listPending(&out, []engine.Item{{Profiles: []string{"p"}, Question: agents.Question{Kind: agents.NoticeBlock, Text: "a"}}})
	if strings.Contains(out.String(), "removed") {
		t.Error(out.String())
	}
	out.Reset()
	listPending(&out, []engine.Item{{Profiles: []string{"p"}, Question: agents.Question{Kind: agents.NoticeRemoved, Text: "a"}}})
	if !strings.Contains(out.String(), "except the ones about removed parts") {
		t.Error(out.String())
	}
}

// A review cut short is named by status and finished by the next run.
func TestAnInterruptedReviewIsFinishedByTheNextRun(t *testing.T) {
	for _, cmd := range []string{"sync", "review"} {
		x := pendingFx(t)
		writes := 0
		fsutil.BeforeWrite = func(path string) {
			if path == x.cfg {
				writes++
				panic("killed")
			}
		}
		func() {
			defer func() { fsutil.BeforeWrite = nil; recover() }()
			x.review(enter, enter)
		}()
		if writes != 1 {
			t.Fatal("never wrote the config")
		}
		_, out, _ := x.run("status", "--config", x.cfg)
		if !strings.Contains(out, "a review was interrupted") {
			t.Errorf("status:\n%s", out)
		}
		code, out, errw := x.run(cmd, "--config", x.cfg)
		if code != 0 || !strings.Contains(out, "finished saving the answers") || !strings.Contains(x.config(), "gentle-ai:alpha") {
			t.Errorf("%s: %d\n%s\n%s", cmd, code, out, errw)
		}
		if _, out, _ = x.run("status", "--config", x.cfg); strings.Contains(out, "interrupted") || strings.Contains(out, "did not finish") {
			t.Errorf("status after:\n%s", out)
		}
	}
}
