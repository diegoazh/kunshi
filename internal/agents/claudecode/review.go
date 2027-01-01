package claudecode

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/textmerge"
	"github.com/diegoazh/kunshi/internal/yamledit"
)

var (
	_ agents.Reviewer = (*rules)(nil)
	_ agents.Sharer   = (*rules)(nil)
)

// SharedFile is the template: several profiles may use one.
func (r *rules) SharedFile() string {
	if r.NativeReview == nil {
		return ""
	}
	return r.NativeReview.Template
}

// Receives reports whether gentle-ai's texts for this profile have the part.
func (r *rules) Receives(rc agents.RuleCtx, part string) (bool, error) {
	v, ok, err := r.load(rc, nil)
	if err != nil || !ok {
		return false, err
	}
	_, err = v.section(part, false)
	return !errors.Is(err, errNoHeading), nil
}

// goneHash is recorded for an adapted section the user keeps after gentle-ai
// removed it: the hash of no text.
var goneHash = hashText("")

// placeholderStartRe is a line that means to be a placeholder.
var placeholderStartRe = regexp.MustCompile(`^\s*<!--\s*upstream`)

// errCannotMerge is an answer that needs a merge that cannot be made.
var errCannotMerge = errors.New("the two versions can no longer be put together")

// review is what one look at the template and gentle-ai's texts found.
type review struct {
	rc      agents.RuleCtx
	nr      *NativeReview
	up      string
	modules []string
	tpl     string
	crlf    bool
	res     NativeReviewResult
}

// load reads the template (the staged content first) and gentle-ai's texts. ok
// is false when there is nothing to compare with.
func (r *rules) load(rc agents.RuleCtx, staged map[string][]byte) (v review, ok bool, err error) {
	v = review{rc: rc, nr: r.NativeReview}
	if v.nr == nil {
		return v, false, nil
	}
	b, found := staged[v.nr.Template]
	if !found {
		if b, err = os.ReadFile(v.nr.Template); err != nil {
			why := "the file cannot be read"
			if errors.Is(err, fs.ErrNotExist) {
				why = "the file does not exist"
			}
			return v, false, &agents.InputError{File: v.nr.Template, Problem: why}
		}
	}
	if !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return v, false, &agents.InputError{File: v.nr.Template, Problem: "it is not a plain text file"}
	}
	v.tpl, v.crlf = lf(string(b)), strings.Contains(string(b), "\r\n")
	for i, line := range strings.Split(v.tpl, "\n") {
		if placeholderStartRe.MatchString(line) && !placeholderRe.MatchString(line) {
			return v, false, &agents.InputError{File: v.nr.Template, Problem: fmt.Sprintf("line %d is not complete: %q", i+1, strings.TrimSpace(line))}
		}
	}
	if v.up, err = nativeSource(rc, v.nr); err != nil {
		return v, false, &agents.InputError{File: filepath.Join(rc.Profile.Root, "CLAUDE.md"), Problem: err.Error()}
	}
	// An empty text means every part is gone, unless nothing was ever synced.
	if v.up == "" {
		if _, err := os.Stat(snapshotPath(rc)); err != nil {
			return v, false, nil
		}
	}
	v.modules = moduleDocs(rc.Profile.Root)
	v.res = RegenerateNativeReview(NativeReviewInput{Template: v.tpl, Upstream: v.up, Modules: v.modules, Adapted: v.nr.AdaptedSections, Forbidden: v.nr.ForbiddenPhrases})
	return v, true, nil
}

// removedCopy is a copied part gentle-ai no longer has; ok says its last text
// was found.
type removedCopy struct {
	copyLine
	text string
	ok   bool
}

// had reports evidence that gentle-ai once sent this profile a copied part:
// what a sync kept, or the part in the rules file made from it.
func (v review) had(c copyLine) bool {
	if received(v.rc, v.nr, c.heading, "") {
		return true
	}
	if data, err := os.ReadFile(v.nr.Target); err == nil {
		if _, ok := copiedText(v.tpl, string(data), c.heading); ok {
			return true
		}
	}
	found := false
	backupFiles(v.rc, func(path, doc string) bool {
		if path == v.nr.Target {
			_, found = copiedText(v.tpl, doc, c.heading)
		}
		return found
	})
	return found
}

// removedCopies lists the copied parts gentle-ai removed, and the copy lines
// that name a part it never sent this profile.
func (v review) removedCopies() (removed []removedCopy, unknown []string) {
	var seen []string
	for _, c := range copyLines(v.tpl) {
		if _, err := v.section(c.heading, false); !errors.Is(err, errNoHeading) || slices.Contains(seen, c.heading) {
			continue
		}
		seen = append(seen, c.heading)
		if !v.had(c) {
			unknown = append(unknown, c.heading)
			continue
		}
		text, ok := recoverCopied(v.rc, v.nr, v.tpl, c)
		removed = append(removed, removedCopy{c, text, ok})
	}
	return removed, unknown
}

// section is the named section of the first of gentle-ai's texts that has it.
func (v review) section(heading string, own bool) (string, error) {
	return findSection(append([]string{v.up}, v.modules...), heading, own)
}

func findSection(docs []string, heading string, own bool) (string, error) {
	for _, d := range docs {
		lines := splitLines(d)
		text, err := sectionText(lines, parseSections(lines), heading, own)
		if errors.Is(err, errNoHeading) {
			continue
		}
		return text, err
	}
	return "", errNoHeading
}

// userSection locates the user's own version of a section in the template: the
// lines [start, end). A copy line ends it. ok is false when the template does
// not have that heading exactly once.
func userSection(lines []string, heading string) (start, end int, ok bool) {
	var found []section
	for _, s := range parseSections(lines) {
		if s.heading == heading {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return 0, 0, false
	}
	start, end = found[0].start, found[0].endFull
	if i := slices.IndexFunc(lines[start:end], placeholderRe.MatchString); i >= 0 {
		end = start + i
	}
	for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return start, end, true
}

// change is what happened to one adapted section.
type change struct {
	a            AdaptedSection
	now          []string // gentle-ai's text; nil when it removed the section
	old, mine    []string
	haveOld      bool
	start, end   int
	haveMine     bool
	merged       []string
	mergesAlone  bool
	currentValue string
	gone         bool   // gentle-ai no longer has the section
	repeats      string // a heading of the user's that taking now would repeat
}

// changes lists the adapted sections whose text is not the one recorded.
func (v review) changes() []change {
	lines := strings.Split(v.tpl, "\n")
	var out []change
	for _, a := range v.nr.AdaptedSections {
		text, err := v.section(a.Heading, false)
		c := change{a: a}
		switch {
		case errors.Is(err, errNoHeading):
			c.currentValue, c.gone = goneHash, true
		case err != nil:
			continue // named twice: the sync says so
		default:
			c.currentValue, c.now = hashText(text), splitLines(text)
		}
		if c.currentValue == a.UpstreamSHA256 {
			continue
		}
		full := 0
		if c.start, c.end, c.haveMine = userSection(lines, a.Heading); c.haveMine {
			c.mine = lines[c.start:c.end]
			for _, s := range parseSections(lines) {
				if s.start == c.start {
					full = s.endFull
				}
			}
			c.now = withoutCopied(c.now, v.tpl)
			c.repeats = repeated(c.now, lines[c.end:full])
		}
		var old string
		if a.UpstreamSHA256 != goneHash {
			if old, c.haveOld = recoverSection(v.rc, a.Heading, a.UpstreamSHA256); c.haveOld {
				c.old = withoutCopied(splitLines(old), v.tpl)
			}
		}
		if c.haveOld && c.haveMine && !c.gone {
			c.merged, c.mergesAlone = textmerge.Merge(c.old, c.mine, c.now)
		}
		out = append(out, c)
	}
	return out
}

// withoutCopied is a section without the subsections the template copies on
// their own: its copy lines bring them, so they are never written twice.
func withoutCopied(lines []string, template string) []string {
	if len(lines) == 0 {
		return lines
	}
	drop := make([]bool, len(lines))
	for _, s := range parseSections(lines) {
		for _, c := range copyLines(template) {
			if s.start == 0 || s.heading != c.heading {
				continue
			}
			end := s.endFull
			if c.own {
				end = s.endOwn
			}
			for i := s.start; i < end; i++ {
				drop[i] = true
			}
		}
	}
	var out []string
	for i, l := range lines {
		if !drop[i] {
			out = append(out, l)
		}
	}
	for len(out) > 1 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	return out
}

// repeated is a subsection heading of now that rest, the user's lines that stay
// after it, already has.
func repeated(now, rest []string) string {
	for _, s := range parseSections(now) {
		if s.start > 0 && slices.ContainsFunc(parseSections(rest), func(r section) bool { return r.heading == s.heading }) {
			return s.heading
		}
	}
	return ""
}

// newParts lists gentle-ai's sections nobody decided about, with their text.
func (v review) newParts() (names []string, texts map[string]string, errs map[string]error) {
	texts, errs = map[string]string{}, map[string]error{}
	names = unreviewed(v.nr, v.tpl, v.up, v.modules, v.res)
	for _, h := range names {
		texts[h], errs[h] = v.section(h, true)
	}
	return names, texts, errs
}

func marked(mark string, lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = mark + l
	}
	return out
}

func (v review) question(kind, subject, text string, state ...string) agents.Question {
	return agents.Question{
		Kind: kind, Subject: subject, Text: text,
		State: hashText(strings.Join(append([]string{kind, subject}, state...), "\x00")),
		Group: strings.Join(append([]string{v.nr.Template, kind, subject}, state[:1]...), "\x00"),
	}
}

// Questions lists the sections to decide about: the adapted ones gentle-ai
// changed, then the new ones.
func (r *rules) Questions(rc agents.RuleCtx) ([]agents.Question, error) {
	v, ok, err := r.load(rc, nil)
	if err != nil || !ok {
		return nil, err
	}
	removed, unknown := v.removedCopies()
	// With no text at all from gentle-ai, a copy line says nothing about itself.
	if len(unknown) > 0 && v.up != "" {
		return nil, &agents.InputError{File: v.nr.Template, Problem: fmt.Sprintf("it asks for a part called %q, and gentle-ai has no part with that name", unknown[0])}
	}
	var out []agents.Question
	note := func(subject, text string) {
		out = append(out, agents.Question{Kind: agents.NoticeNote, Subject: subject, Text: text})
	}
	never := unknown
	for _, c := range v.changes() {
		// Removing what was never there is nothing to ask about.
		if c.gone && !received(v.rc, v.nr, c.a.Heading, c.a.UpstreamSHA256) {
			never = append(never, c.a.Heading)
			continue
		}
		if c.gone && !c.haveMine {
			q := v.question(agents.NoticeSection, c.a.Heading, fmt.Sprintf("gentle-ai removed the part %q of its review rules. Your file no longer has your version of it either.", c.a.Heading), c.currentValue, c.a.UpstreamSHA256, "")
			q.Yes = "Yes, stop keeping track of it"
			out = append(out, q)
			continue
		}
		if c.gone {
			q := v.question(agents.NoticeSection, c.a.Heading, fmt.Sprintf("gentle-ai removed the part %q of its review rules, which you had rewritten in your own words.", c.a.Heading), c.currentValue, c.a.UpstreamSHA256, strings.Join(c.mine, "\n"))
			q.Diff, q.Yes, q.No, q.Removes = marked("- ", c.mine), "Yes, remove it from my rules too", "No, keep mine", true
			out = append(out, q)
			continue
		}
		q := v.question(agents.NoticeSection, c.a.Heading, fmt.Sprintf("gentle-ai changed the part %q of its review rules, which you had rewritten in your own words.", c.a.Heading), c.currentValue, c.a.UpstreamSHA256, strings.Join(c.mine, "\n"))
		q.Yes, q.No = "Yes, take gentle-ai's change", "No, keep mine"
		switch {
		case !c.haveMine:
			q.Text += fmt.Sprintf(" kunshi cannot find your version of it in %s, so it can only leave yours as it is.", v.nr.Template)
			q.Yes = ""
			q.Diff = marked("+ ", c.now)
			if c.haveOld {
				q.Diff = textmerge.Diff(c.old, c.now)
			}
		case c.a.UpstreamSHA256 == goneHash:
			q.Text = fmt.Sprintf("gentle-ai brought back the part %q of its review rules, which you had kept as your own text.", c.a.Heading)
			q.Diff = textmerge.Diff(c.mine, c.now)
			q.Both = &agents.Versions{Why: "gentle-ai brought this part back after removing it, so kunshi does not combine the two.", Mine: c.mine, Theirs: c.now}
		case !c.haveOld:
			q.Diff = textmerge.Diff(c.mine, c.now)
			q.Both = &agents.Versions{Why: "kunshi no longer has the text your version started from, so it cannot combine the two.", Mine: c.mine, Theirs: c.now}
		default:
			q.Diff = textmerge.Diff(c.old, c.now)
			if !c.mergesAlone {
				q.Both = &agents.Versions{Why: "gentle-ai changed lines that you had also changed, so kunshi cannot combine the two.", Mine: c.mine, Theirs: c.now}
			}
		}
		if c.repeats != "" {
			q.Yes, q.Both = "", nil
			q.Text += fmt.Sprintf(" kunshi cannot take the new text, because your file has its own part %q after it, which would then be there twice.", c.repeats)
		}
		out = append(out, q)
	}
	for _, c := range removed {
		q := v.question(agents.NoticeRemoved, c.heading, fmt.Sprintf("gentle-ai removed the part %q of its review rules. Remove it from your rules too?", c.heading), hashText(c.text))
		q.Yes, q.No, q.Removes = "Yes, remove it", "No, keep it as my own text", true
		if c.ok {
			q.Diff = marked("- ", splitLines(c.text))
		} else {
			q.No = ""
			q.Text += " kunshi cannot keep it, because the last text of that part can no longer be found."
		}
		out = append(out, q)
	}
	if len(never) > 0 && v.up == "" {
		note("", fmt.Sprintf("gentle-ai has not sent it any of the review rules your file is built from, so there is nothing to compare with. kunshi looks for them in CLAUDE.md, in the section called %q.", v.nr.SourceBlock))
	} else {
		for _, h := range never {
			note(h, fmt.Sprintf("your settings keep track of a part called %q, and gentle-ai has never sent it one by that name.", h))
		}
	}
	names, texts, errs := v.newParts()
	for _, h := range names {
		q := v.question(agents.NoticeHeading, h, fmt.Sprintf("gentle-ai added a new part to its review rules: %q.", h), hashText(texts[h]))
		q.Yes, q.No = "Yes, add it to my rules", "No, I don't want it"
		if slices.ContainsFunc(parseSections(strings.Split(v.tpl, "\n")), func(s section) bool { return s.heading == h }) {
			q.Yes = ""
			q.Text += " Your file already has a part with that name, so kunshi will not add it a second time."
		} else if errs[h] != nil {
			q.Yes = ""
			q.Text += " gentle-ai uses that name more than once, so kunshi cannot add it."
		} else {
			q.Diff = marked("+ ", splitLines(texts[h]))
			for _, phrase := range v.nr.ForbiddenPhrases {
				if strings.Contains(texts[h], phrase) {
					q.Yes = ""
					q.Text += fmt.Sprintf(" It contains %q, which your settings do not allow, so it cannot be added.", phrase)
					break
				}
			}
		}
		out = append(out, q)
	}
	return out, nil
}

// Answer stages the template change and returns the config change.
func (r *rules) Answer(rc agents.RuleCtx, q agents.Question, choice agents.Choice, staged map[string][]byte) (func(*yaml.Node) error, error) {
	if choice == agents.ChoiceLater {
		return nil, nil
	}
	v, ok, err := r.load(rc, staged)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errCannotMerge
	}
	lines := strings.Split(v.tpl, "\n")
	stage := func(lines []string) {
		text := strings.Join(lines, "\n")
		if v.crlf {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		staged[v.nr.Template] = []byte(text)
	}

	if q.Kind == agents.NoticeHeading {
		if choice == agents.ChoiceNo {
			return (&acceptPlan{ignored: []string{q.Subject}}).Apply, nil
		}
		if !slices.ContainsFunc(copyLines(v.tpl), func(c copyLine) bool { return c.heading == q.Subject }) {
			stage(append(strings.Split(strings.TrimRight(v.tpl, "\n"), "\n"), "", "<!-- upstream-own:"+q.Subject+" -->", ""))
		}
		return nil, nil
	}

	if q.Kind == agents.NoticeRemoved {
		return v.answerRemoved(q.Subject, choice, lines, stage)
	}

	changes := v.changes()
	i := slices.IndexFunc(changes, func(c change) bool { return c.a.Heading == q.Subject })
	if i < 0 {
		return nil, errCannotMerge
	}
	c := changes[i]
	record := (&acceptPlan{hashes: map[string]string{q.Subject: c.currentValue}, order: []string{q.Subject}}).Apply
	replace := func(with []string) {
		stage(slices.Concat(lines[:c.start], with, lines[c.end:]))
	}
	switch {
	case choice == agents.ChoiceNo:
		return record, nil
	case c.gone && !c.haveMine: // nothing of it is left in the file
		return removeAdapted(q.Subject), nil
	case !c.haveMine || c.repeats != "":
		return nil, errCannotMerge
	case c.gone:
		end := c.end
		for end < len(lines) && strings.TrimSpace(lines[end]) == "" {
			end++
		}
		stage(slices.Concat(lines[:c.start], lines[end:]))
		return removeAdapted(q.Subject), nil
	case choice == agents.ChoiceTheirs:
		replace(c.now)
	case c.mergesAlone:
		replace(c.merged)
	case slices.Equal(c.mine, c.now): // already taken through a shared file
	default:
		return nil, errCannotMerge
	}
	return record, nil
}

// removeAdapted drops the adapted_sections entry of heading.
func removeAdapted(heading string) func(*yaml.Node) error {
	return func(postRules *yaml.Node) error {
		adapted := yamledit.Child(yamledit.Child(postRules, "native_review", false), "adapted_sections", false)
		if adapted == nil {
			return fmt.Errorf("adapted section %q not found in config", heading)
		}
		adapted.Content = slices.DeleteFunc(adapted.Content, func(e *yaml.Node) bool {
			h := yamledit.Child(e, "heading", false)
			return h != nil && h.Value == heading
		})
		return nil
	}
}

// answerRemoved removes the copy lines of a part gentle-ai removed, or puts its
// last text in their place as the user's own.
func (v review) answerRemoved(heading string, choice agents.Choice, lines []string, stage func([]string)) (func(*yaml.Node) error, error) {
	var at []int
	var first copyLine
	for i, line := range lines {
		if found := copyLines(line); len(found) == 1 && found[0].heading == heading {
			if len(at) == 0 {
				first = found[0]
			}
			at = append(at, i)
		}
	}
	var text []string
	if choice == agents.ChoiceNo && len(at) > 0 {
		last, ok := recoverCopied(v.rc, v.nr, v.tpl, first)
		if !ok {
			return nil, errCannotMerge
		}
		text = splitLines(last)
	}
	if len(at) > 0 { // else: already answered through a shared file
		for n, i := range slices.Backward(at) {
			switch {
			case n == 0 && text != nil:
				lines = slices.Concat(lines[:i], text, lines[i+1:])
			case i+1 < len(lines) && strings.TrimSpace(lines[i+1]) == "":
				lines = slices.Delete(lines, i, i+2)
			default:
				lines = slices.Delete(lines, i, i+1)
			}
		}
		stage(lines)
	}
	if choice == agents.ChoiceNo {
		// Recorded as adapted from no text, so it is asked again when the part
		// comes back.
		return addAdapted(heading, goneHash), nil
	}
	return nil, nil
}

// addAdapted records heading in adapted_sections with hash.
func addAdapted(heading, hash string) func(*yaml.Node) error {
	return func(postRules *yaml.Node) error {
		nr := yamledit.Child(postRules, "native_review", false)
		if nr == nil {
			return errors.New("profile has no native_review rule")
		}
		adapted := yamledit.Child(nr, "adapted_sections", true)
		adapted.Style = 0
		for _, e := range adapted.Content {
			if h := yamledit.Child(e, "heading", false); h != nil && h.Value == heading {
				return (&acceptPlan{hashes: map[string]string{heading: hash}, order: []string{heading}}).Apply(postRules)
			}
		}
		scalar := func(value string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value} }
		adapted.Content = append(adapted.Content, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{scalar("heading"), scalar(heading), scalar("upstream_sha256"), scalar(hash)}})
		return nil
	}
}
