package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/engine"
	"github.com/diegoazh/kunshi/internal/safetext"
)

// The keys review understands.
type key int

const (
	keyUp key = iota
	keyQuit
	keyDown
	keyEnter
)

// decodeKeys reads what one read of a terminal in raw mode returned. An arrow
// arrives whole, as an escape sequence; an escape on its own is the Esc key.
// Anything else is ignored.
func decodeKeys(b []byte) (out []key) {
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '\r', '\n':
			out = append(out, keyEnter)
		case 'q', 'Q', 0x03, 0x04: // Ctrl-C and Ctrl-D arrive as bytes
			out = append(out, keyQuit)
		case 'k':
			out = append(out, keyUp)
		case 'j':
			out = append(out, keyDown)
		case 0x1b:
			if i+1 == len(b) {
				return append(out, keyQuit)
			}
			i++
			if b[i] != '[' && b[i] != 'O' {
				continue
			}
			for i+1 < len(b) {
				i++
				if b[i] >= 0x40 && b[i] <= 0x7e {
					break
				}
			}
			switch b[i] {
			case 'A':
				out = append(out, keyUp)
			case 'B':
				out = append(out, keyDown)
			}
		}
	}
	return out
}

// keyReader hands out the keys of a terminal one at a time. It reads only when
// a key is asked for, so nothing is held back between two questions.
type keyReader struct {
	ctx     context.Context
	in      io.Reader
	flushIn func() // drops what the terminal holds unread; may be nil
	pending []key
	ended   bool
}

func newKeys(ctx context.Context, in io.Reader, flushIn func()) *keyReader {
	return &keyReader{ctx: ctx, in: in, flushIn: flushIn}
}

// flush drops what was typed before now, so it cannot answer a question that
// was not on screen yet.
func (k *keyReader) flush() {
	k.pending = nil
	if k.flushIn != nil {
		k.flushIn()
	}
}

// next waits for a key; ok is false when the input or ctx ends, which pick
// takes as quitting. A read still blocked then ends with the process. What
// arrived together with an Enter or a quit is dropped: one press answers one
// question.
func (k *keyReader) next() (key, bool) {
	for len(k.pending) == 0 {
		if k.ended || k.ctx.Err() != nil {
			return 0, false
		}
		type chunk struct {
			b   []byte
			err error
		}
		read := make(chan chunk, 1)
		go func() {
			buf := make([]byte, 64)
			n, err := k.in.Read(buf)
			read <- chunk{buf[:n], err}
		}()
		select {
		case <-k.ctx.Done():
			return 0, false
		case c := <-read:
			k.pending, k.ended = decodeKeys(c.b), c.err != nil
		}
	}
	got := k.pending[0]
	k.pending = k.pending[1:]
	if got == keyEnter || got == keyQuit {
		k.pending = nil
	}
	return got, true
}

const hint = "Up/Down to move, Enter to choose, q to quit without changing anything"

const defaultWidth = 80

// wrap cuts a line of the menu to the screen width, so kunshi knows how many
// rows it takes. The menu holds only kunshi's own words, one column each.
func wrap(line string, width int) []string {
	// The last column is left free: some terminals wrap as soon as it is filled.
	room := max(width-1, 8)
	runes := []rune(line)
	var out []string
	for len(runes) > room {
		cut := room
		for cut > room/2 && runes[cut] != ' ' {
			cut--
		}
		if runes[cut] != ' ' {
			cut = room
		}
		out = append(out, string(runes[:cut]))
		runes = append([]rune("     "), []rune(strings.TrimLeft(string(runes[cut:]), " "))...)
	}
	return append(out, string(runes))
}

// menu lays out the options and the hint.
func menu(options []string, chosen, width int) (out []string) {
	for i, o := range options {
		mark := " "
		if i == chosen {
			mark = ">"
		}
		out = append(out, wrap(fmt.Sprintf("  %s %s", mark, safetext.Clean(o)), width)...)
	}
	return append(out, wrap("  "+hint, width)...)
}

// pick shows the options and returns the one chosen with Enter; ok is false
// when the user quits. out receives terminal control sequences, so the text
// is cleaned here. width is asked at every redraw: the terminal may be resized.
func pick(out io.Writer, next func() (key, bool), width func() int, options []string, start int) (chosen int, ok bool) {
	chosen = start
	var shown []string
	columns := func() int {
		if w := width(); w > 0 {
			return w
		}
		return defaultWidth
	}
	draw := func() {
		shown = menu(options, chosen, columns())
		for _, l := range shown {
			fmt.Fprintf(out, "%s\n", l)
		}
	}
	draw()
	for {
		k, more := next()
		if !more {
			return chosen, false
		}
		switch k {
		case keyEnter:
			return chosen, true
		case keyQuit:
			return chosen, false
		case keyUp:
			chosen = (chosen + len(options) - 1) % len(options)
		case keyDown:
			chosen = (chosen + 1) % len(options)
		}
		// A terminal that became narrower wraps again what it shows.
		rows, now := 0, columns()
		for _, l := range shown {
			rows += max(1, (len([]rune(l))+now-1)/now)
		}
		fmt.Fprintf(out, "\x1b[%dA\r\x1b[J", rows)
		draw()
	}
}

const later = "Decide later"

func things(n int) string {
	if n == 1 {
		return "1 thing to review"
	}
	return fmt.Sprintf("%d things to review", n)
}

func header(items []engine.Item, i int) string {
	return fmt.Sprintf("%s · %d of %d", strings.Join(items[i].Profiles, ", "), i+1, len(items))
}

func printIndented(w io.Writer, lines []string) {
	for _, l := range lines {
		fmt.Fprintf(w, "    %s\n", l)
	}
}

// rowsOf is how many screen rows the lines take.
func rowsOf(lines []string, width int) (rows int) {
	for _, l := range lines {
		rows += max(1, (len([]rune(l))+4+width-1)/max(width, 1))
	}
	return rows
}

// ask shows one item and returns the choice and the label it was made with.
// When what it shows is longer than the screen, the question is said again next
// to the options.
func ask(screen, raw io.Writer, next func() (key, bool), size func() (int, int), flush func(), items []engine.Item, i int) (agents.Choice, string, bool) {
	width := func() int { cols, _ := size(); return cols }
	// again repeats what is asked when lines pushed it off the screen.
	again := func(what string, lines []string, options int) {
		cols, rows := size()
		if rows > 0 && rowsOf(lines, cols)+options+8 > rows {
			fmt.Fprintf(screen, "%s\n\n%s\n\n", header(items, i), what)
		}
	}
	choose := func(options []string, start int) (int, bool) {
		// What is typed from here on answers what is on screen.
		flush()
		return pick(raw, next, width, options, start)
	}
	q := items[i].Question
	fmt.Fprintf(screen, "\n%s\n\n%s\n\n", header(items, i), q.Text)
	if len(q.Diff) > 0 {
		printIndented(screen, q.Diff)
		fmt.Fprintln(screen)
	}
	var labels []string
	var choices []agents.Choice
	offer := func(label string, c agents.Choice) {
		if label != "" {
			labels, choices = append(labels, label), append(choices, c)
		}
	}
	offer(q.Yes, agents.ChoiceYes)
	offer(q.No, agents.ChoiceNo)
	offer(later, agents.ChoiceLater)
	again(q.Text, q.Diff, len(labels))
	// Enter alone never takes text away: the option after Yes keeps it.
	start := 0
	if q.Removes && q.Yes != "" {
		start = 1
	}
	n, ok := choose(labels, start)
	if !ok {
		return agents.ChoiceLater, "", false
	}
	if choices[n] != agents.ChoiceYes || q.Both == nil {
		return choices[n], labels[n], true
	}
	fmt.Fprintf(screen, "\n%s\n\nYour version:\n", q.Both.Why)
	printIndented(screen, q.Both.Mine)
	fmt.Fprintln(screen, "\ngentle-ai's version:")
	printIndented(screen, q.Both.Theirs)
	fmt.Fprintln(screen)
	labels, choices = []string{"Keep my version", "Use gentle-ai's version", later}, []agents.Choice{agents.ChoiceNo, agents.ChoiceTheirs, agents.ChoiceLater}
	again(q.Both.Why, slices.Concat(q.Both.Mine, q.Both.Theirs), len(labels))
	if n, ok = choose(labels, 0); !ok {
		return agents.ChoiceLater, "", false
	}
	return choices[n], labels[n], true
}

// listPending is what review does without a terminal to ask on.
func listPending(w io.Writer, items []engine.Item) {
	fmt.Fprintf(w, "%s:\n", things(len(items)))
	for i, it := range items {
		fmt.Fprintf(w, "  %s: %s\n", header(items, i), it.Question.Text)
	}
	except := ""
	if slices.ContainsFunc(items, func(it engine.Item) bool { return it.Question.Kind == agents.NoticeRemoved }) {
		except = "\nThat records them all except the ones about removed parts, which only review can answer."
	}
	fmt.Fprintf(w, "\nTo answer them, run `kunshi review` in a terminal.\nTo record everything as seen and keep your own text instead: kunshi accept --profile NAME%s\n", except)
}

// printSkipped names a profile review leaves out, and why.
func printSkipped(w io.Writer, p engine.Problem) {
	var bad *agents.InputError
	if errors.As(p.Err, &bad) {
		fmt.Fprintf(w, "review: Nothing was changed for the profile %q, which was skipped. There is a problem in %s:\n  %s\nFix that file and run kunshi review again.\n", p.Profile, bad.File, bad.Problem)
		return
	}
	fmt.Fprintf(w, "review: Nothing was changed for the profile %q, which was skipped: %v\n", p.Profile, p.Err)
}

// printCannot explains a file that stops review before anything changes.
func printCannot(w io.Writer, err error) {
	var bad *agents.InputError
	if errors.As(err, &bad) {
		fmt.Fprintf(w, "review: Nothing was changed. There is a problem in %s:\n  %s\nFix that file and run kunshi review again.\n", bad.File, bad.Problem)
		return
	}
	fmt.Fprintf(w, "review: Nothing was changed: %v\n", err)
}

// runReview asks about each pending item, then applies all the answers at once.
func runReview(ctx context.Context, rt Runtime, cfg *config.Config, f cmdFlags, raw, stdout, stderr io.Writer) int {
	found, err := engine.Look(rt.Env, cfg, f.profiles)
	if err != nil {
		printCannot(stderr, err)
		return ExitError
	}
	// A profile that cannot be looked at does not stop the others.
	code := ExitOK
	for _, p := range found.Problems {
		printSkipped(stderr, p)
		code = ExitError
	}
	for _, n := range found.Notes {
		fmt.Fprintln(stdout, safetext.Clean(n))
	}
	items := found.Items
	if len(items) == 0 {
		if code != ExitOK {
			fmt.Fprintln(stdout, "Nothing else to review.")
			return code
		}
		fmt.Fprintln(stdout, "Nothing to review.")
		return ExitOK
	}
	if rt.RawMode == nil || rt.Stdin == nil || rt.StdinIsTerminal == nil || !rt.StdinIsTerminal() {
		listPending(stdout, items)
		return code
	}
	restore, err := rt.RawMode()
	if err != nil {
		listPending(stdout, items)
		return code
	}
	answers, labels, ok := askAll(ctx, rt, stdout, raw, items)
	restore()
	if !ok {
		fmt.Fprintln(stdout, "\nQuit. Nothing was changed.")
		return code
	}

	fmt.Fprintln(stdout, "\nYour answers:")
	decided := false
	for i, a := range answers {
		fmt.Fprintf(stdout, "  %s: %s\n    %s\n", header(items, i), a.Item.Question.Text, labels[i])
		decided = decided || a.Choice != agents.ChoiceLater
	}
	if !decided {
		fmt.Fprintln(stdout, "\nNothing was changed. What you left for later stays pending.")
		return code
	}
	res, err := engine.Apply(rt.Env, f.config, f.profiles, answers)
	if err != nil {
		printApplyFailure(stderr, err, res.Notes)
		return ExitError
	}
	fmt.Fprintln(stdout)
	for _, l := range res.Notes {
		fmt.Fprintln(stdout, l)
	}
	for _, b := range res.Backups {
		fmt.Fprintf(stdout, "Backup: %s\n", b)
	}
	printNotApplied(stdout, res.Skipped)
	fmt.Fprintln(stdout, "Done.")
	return code
}

// printNotApplied lists the answers that were left out, and why.
func printNotApplied(w io.Writer, items []engine.Item) {
	var changed []engine.Item
	for _, it := range items {
		if it.Why == "" {
			changed = append(changed, it)
			continue
		}
		fmt.Fprintf(w, "Not applied, %s: %s\n  Because %s.\n", strings.Join(it.Profiles, ", "), it.Question.Text, it.Why)
	}
	if len(changed) > 0 {
		fmt.Fprintln(w, "Not applied, because it changed while you were answering (run kunshi review again):")
		for _, it := range changed {
			fmt.Fprintf(w, "  %s: %s\n", strings.Join(it.Profiles, ", "), it.Question.Text)
		}
	}
}

// askAll asks every item; ok is false when the user quits.
func askAll(ctx context.Context, rt Runtime, screen, raw io.Writer, items []engine.Item) (answers []engine.Answer, labels []string, ok bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	keys := newKeys(ctx, rt.Stdin, rt.FlushInput)
	size := func() (int, int) {
		if rt.ScreenSize == nil {
			return 0, 0
		}
		return rt.ScreenSize()
	}
	for i := range items {
		choice, label, ok := ask(screen, raw, keys.next, size, keys.flush, items, i)
		if !ok {
			return nil, nil, false
		}
		answers, labels = append(answers, engine.Answer{Item: items[i], Choice: choice}), append(labels, label)
	}
	return answers, labels, true
}

// printApplyFailure says what stopped the answers and what state that left.
func printApplyFailure(w io.Writer, err error, notes []string) {
	broken := slices.ContainsFunc(notes, func(l string) bool { return strings.Contains(l, "RESTORE") || strings.Contains(l, "could not put") })
	if broken {
		fmt.Fprintf(w, "review: the answers could not be applied, and not everything could be put back: %v\n", err)
	} else {
		printCannot(w, err)
	}
	for _, l := range notes {
		fmt.Fprintf(w, "  %s\n", l)
	}
}
