package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/markers"
	"github.com/diegoazh/kunshi/internal/postrules"
)

// Review asks about what gentle-ai changed. Pending computes the questions from
// the files as they are now; only what a sync cannot detect again (new lines of
// text, new entries of the profile root) comes from the last-sync record. Apply
// computes them again, so an answer is never applied to something else than it
// was given about.

// Item is one question and the profiles it is asked for.
type Item struct {
	Profiles []string
	Question agents.Question
	// Why says why the answer about it was not applied, when it was not
	// because the question changed.
	Why string
}

// Answer is the user's choice about an item.
type Answer struct {
	Item   Item
	Choice agents.Choice
}

// ReviewResult is what Apply did.
type ReviewResult struct {
	Backups []string // "profile id", one per profile that was backed up
	Skipped []Item   // answers about something that changed meanwhile
	// Notes are lines for the report of a failure: what was put back.
	Notes []string
}

// maxShown bounds the lines of a new file that are shown.
const maxShown = 40

// Found is what there is to decide, and what stands in the way.
type Found struct {
	Items []Item
	// Notes are things to know that ask nothing.
	Notes []string
	// Problems are profiles that were skipped, and why.
	Problems []Problem
}

// Problem is what stops one profile from being reviewed.
type Problem struct {
	Profile string
	Err     error
}

// Pending lists what there is to decide for the named profiles (empty means
// all), asking once for what several profiles share. A profile that cannot be
// looked at is left out; Look says why.
func Pending(env Env, cfg *config.Config, names []string) ([]Item, error) {
	found, err := Look(env, cfg, names)
	return found.Items, err
}

// Look is Pending with what it has to say besides.
func Look(env Env, cfg *config.Config, names []string) (found Found, err error) {
	profiles, err := selected(cfg, names)
	if err != nil {
		return found, err
	}
	groups := map[string]int{}
	for _, p := range profiles {
		questions, err := questionsOf(env, p)
		if err != nil {
			found.Problems = append(found.Problems, Problem{p.Name, err})
			continue
		}
		if questions, err = unknownParts(env, cfg, p, questions, &found); err != nil {
			found.Problems = append(found.Problems, Problem{p.Name, err})
			continue
		}
		for _, q := range questions {
			if q.Kind == agents.NoticeNote {
				found.Notes = append(found.Notes, fmt.Sprintf("profile %q: %s", p.Name, q.Text))
				continue
			}
			if i, ok := groups[q.Group]; ok && q.Group != "" {
				found.Items[i].Profiles = append(found.Items[i].Profiles, p.Name)
				continue
			}
			groups[q.Group] = len(found.Items)
			found.Items = append(found.Items, Item{Profiles: []string{p.Name}, Question: q})
		}
	}
	for i := range found.Items {
		if found.Items[i].Question.Removes {
			shared(env, cfg, &found.Items[i])
		}
	}
	return found, nil
}

// sharedFile is the file of the profile that others may use too, if any.
func sharedFile(p config.Profile) (agents.Sharer, string) {
	r, ok := p.Rules.(agents.Sharer)
	if !ok {
		return nil, ""
	}
	return r, r.SharedFile()
}

// sharers names the profiles that use file, and those of them, other than the
// ones in except, that gentle-ai still sends the part.
func sharers(env Env, cfg *config.Config, file, part string, except []string) (users, still []string) {
	for _, other := range cfg.Profiles {
		r, its := sharedFile(other)
		if its == "" || !fsutil.SamePath(its, file) {
			continue
		}
		users = append(users, strconv.Quote(other.Name))
		if slices.Contains(except, other.Name) {
			continue
		}
		pa := env.pathsOf(other)
		if _, err := os.Stat(pa.root); err != nil {
			continue // never synced
		}
		rc, err := reviewCtx(env, other, pa)
		receives := false
		if err == nil {
			receives, err = r.Receives(rc, part)
		}
		// Not knowing counts as still getting it.
		if receives || err != nil {
			still = append(still, strconv.Quote(other.Name))
		}
	}
	return users, still
}

// unknownParts takes out the parts a file asks for that gentle-ai does not send
// this profile. One that another user of the file gets is only worth a note;
// any other is a mistake in the file.
func unknownParts(env Env, cfg *config.Config, p config.Profile, questions []agents.Question, found *Found) (out []agents.Question, err error) {
	for _, q := range questions {
		if q.Kind != agents.NoticeUnknownPart {
			out = append(out, q)
			continue
		}
		_, file := sharedFile(p)
		_, still := sharers(env, cfg, file, q.Subject, []string{p.Name})
		if len(still) == 0 {
			return nil, &agents.InputError{File: file, Problem: fmt.Sprintf("it asks for a part called %q, and gentle-ai has no part with that name", q.Subject)}
		}
		found.Notes = append(found.Notes, fmt.Sprintf("profile %q: gentle-ai does not send it the part %q, which your file of review rules asks for. %s gets it and uses the same file, so there is nothing to fix; the review rules of %q are left as they are.", p.Name, q.Subject, strings.Join(still, " and "), p.Name))
	}
	return out, nil
}

// shared warns that a removal rewrites a file other profiles use, and does not
// offer it while one of them still gets the part.
func shared(env Env, cfg *config.Config, it *Item) {
	// The names come from the config; one that did not would share nothing.
	p, _ := findProfile(cfg, it.Profiles[0])
	_, file := sharedFile(p)
	users, still := sharers(env, cfg, file, it.Question.Subject, it.Profiles)
	if len(users) < 2 {
		return
	}
	q := &it.Question
	q.Text += fmt.Sprintf(" The file with your wording is used by the profiles %s.", strings.Join(users, " and "))
	if len(still) == 0 {
		q.Text += " Removing it changes it for all of them."
		return
	}
	q.Yes = ""
	q.Text += fmt.Sprintf(" gentle-ai still sends this part to %s, so kunshi will not remove it from that file.", strings.Join(still, " and "))
	// A copied part is one line of the shared file; a rewritten one can be kept
	// by recording it, which leaves the file alone.
	if q.Kind == agents.NoticeRemoved {
		q.No = ""
	}
}

// reviewCtx is what the agent's rules see during a review: nothing is written,
// and stored upstream text stands in for what the sync filtered out.
func reviewCtx(env Env, p config.Profile, pa paths) (agents.RuleCtx, error) {
	text, err := os.ReadFile(pa.instr)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return agents.RuleCtx{}, &agents.InputError{File: pa.instr, Problem: "the file cannot be read"}
	}
	return ruleCtx{env: env, p: p, pa: pa, useSnapshot: true}.agentCtx(string(text)), nil
}

// questionsOf lists one profile's questions: the agent's own first.
func questionsOf(env Env, p config.Profile) ([]agents.Question, error) {
	pa := env.pathsOf(p)
	if _, err := os.Stat(pa.root); err != nil {
		return nil, nil // nothing was ever synced there; sync reports it
	}
	rc, err := reviewCtx(env, p, pa)
	if err != nil {
		return nil, err
	}
	var out []agents.Question
	if r, ok := p.Rules.(agents.Reviewer); ok {
		if out, err = r.Questions(rc); err != nil {
			return nil, err
		}
	}
	name := p.Driver.InstructionFile()
	add := func(kind, subject, text string, diff []string, yes, no string) {
		out = append(out, agents.Question{Kind: kind, Subject: subject, Text: text, Diff: diff, Yes: yes, No: no, State: strings.Join(diff, "\n")})
	}
	cm := p.PostRules.InstructionFile
	if cm != nil {
		blocks, err := postrules.UnknownBlocks(rc.Instruction, cm.KeepBlocks, cm.DropBlocks)
		if err != nil {
			return nil, &agents.InputError{File: pa.instr, Problem: err.Error()}
		}
		nodes, _ := markers.Parse(rc.Instruction)
		for _, b := range blocks {
			node, _ := markers.Find(nodes, b)
			diff := prefixed("+ ", node.Inner())
			if label, ok := strings.CutPrefix(b, "gentle-ai:"); ok {
				if _, linked := fsutil.LinkTarget(pa.instr); linked {
					add(agents.NoticeBlock, b, fmt.Sprintf("gentle-ai added new instructions to %s, under the name %q. That file is a link, which kunshi never rewrites, so it can only keep them.", name, label), diff, "Yes, keep them", "")
					continue
				}
				add(agents.NoticeBlock, b, fmt.Sprintf("gentle-ai added new instructions to %s, under the name %q.", name, label), diff, "Yes, keep them", "No, remove them")
				continue
			}
			// Only gentle-ai's own can be removed: it writes them again if wanted.
			add(agents.NoticeBlock, b, fmt.Sprintf("%s has a marked section called %q that kunshi was not told about. It may be your own, so kunshi will not remove it.", name, b), diff, "Yes, keep it", "")
		}
	}
	for _, entry := range changedEntries(env, pa) {
		path := filepath.Join(pa.root, entry)
		what, diff := describeEntry(path)
		text := fmt.Sprintf("gentle-ai changed the %s %q, which you had refused.", what, entry)
		yes := "Yes, keep it and back it up"
		why := notRememberable(entry, p.Driver.RuntimeEntries())
		if why == "" {
			why = notRememberableContent(path)
		}
		if why != "" {
			yes, text = "", text+" It cannot be backed up: "+why+"."
		}
		add(agents.NoticeNewEntry, entry, text, diff, yes, "No, leave it where it is and keep it out of the backups")
		out[len(out)-1].State += "\x00" + fingerprint(path)
	}
	last := readLastSync(env, p.Name)
	if last == nil {
		return out, nil
	}
	if lines := pendingText(rc.Instruction, cm, last.Notices); len(lines) > 0 {
		add(agents.NoticeText, strings.Join(lines, "\n"), fmt.Sprintf("gentle-ai added new lines to %s. It writes them again at every sync, so they can only be kept.", name), prefixed("+ ", strings.Join(lines, "\n")), "Yes, keep them", "")
	}
	for _, entry := range pendingEntries(env, pa, last.Notices) {
		path := filepath.Join(pa.root, entry)
		what, diff := describeEntry(path)
		no := "No, leave it where it is but stop backing it up"
		if trash(pa, entry) {
			no = "No, delete it (a log or temporary file)"
		}
		add(agents.NoticeNewEntry, entry, fmt.Sprintf("gentle-ai added a new %s called %q.", what, entry), diff, "Yes, keep it and back it up", no)
		out[len(out)-1].State += "\x00" + fingerprint(path)
	}
	return out, nil
}

func prefixed(mark, text string) []string {
	var out []string
	for _, l := range strings.Split(strings.Trim(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n") {
		out = append(out, mark+l)
	}
	return out
}

// pendingText are the recorded new lines that are still in the instruction
// file and not accepted.
func pendingText(instruction string, cm *config.InstructionFile, notices []agents.Notice) (out []string) {
	if cm == nil {
		return nil
	}
	present := map[string]bool{}
	for _, l := range strings.Split(instruction, "\n") {
		present[strings.TrimRight(l, "\r")] = true
	}
	for _, n := range notices {
		if n.Kind != agents.NoticeText {
			continue
		}
		for _, l := range strings.Split(n.Subject, "\n") {
			l = strings.TrimRight(l, "\r")
			if present[l] && !slices.Contains(cm.AcceptedText, l) && !slices.Contains(out, l) {
				out = append(out, l)
			}
		}
	}
	return out
}

// pendingEntries are the recorded new entries that are still backed up and
// still there.
func pendingEntries(env Env, pa paths, notices []agents.Notice) (out []string) {
	remembered := rememberedNames(env, pa.p.Name)
	for _, n := range notices {
		if n.Kind != agents.NoticeNewEntry || !slices.Contains(remembered, n.Subject) || slices.Contains(out, n.Subject) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(pa.root, n.Subject)); err == nil {
			out = append(out, n.Subject)
		}
	}
	return out
}

// carried are the pending notices of the previous record that this sync did
// not raise again.
func carried(env Env, pa paths, previous *LastSync, fresh []agents.Notice) (out []agents.Notice) {
	if previous == nil {
		return nil
	}
	instruction, _ := os.ReadFile(pa.instr)
	raised := func(kind, subject string) bool {
		return slices.ContainsFunc(fresh, func(n agents.Notice) bool { return n.Kind == kind && n.Subject == subject })
	}
	if lines := pendingText(string(instruction), pa.p.PostRules.InstructionFile, previous.Notices); len(lines) > 0 {
		if subject := strings.Join(lines, "\n"); !raised(agents.NoticeText, subject) {
			out = append(out, agents.Notice{Profile: pa.p.Name, Kind: agents.NoticeText, Subject: subject, Text: fmt.Sprintf("instruction_file: new text outside blocks is kept in %s (%d line(s), first: %q)", pa.p.Driver.InstructionFile(), len(lines), truncate(lines[0], 80))})
		}
	}
	for _, name := range pendingEntries(env, pa, previous.Notices) {
		if !raised(agents.NoticeNewEntry, name) {
			out = append(out, agents.Notice{Profile: pa.p.Name, Kind: agents.NoticeNewEntry, Subject: name, Text: fmt.Sprintf("top-level entry %s: part of this profile's backup and restore", name)})
		}
	}
	return out
}

// describeEntry says whether path is a file or a folder and what it holds.
func describeEntry(path string) (what string, diff []string) {
	st, err := os.Lstat(path)
	switch {
	case err != nil:
		return "file", nil
	case st.IsDir():
		_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(filepath.Dir(path), p)
				diff = append(diff, "+ "+filepath.ToSlash(rel))
			}
			if len(diff) >= maxShown {
				return fs.SkipAll
			}
			return nil
		})
		return "folder", diff
	}
	data, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(data) || slices.Contains(data, 0) {
		return "file", []string{fmt.Sprintf("+ (%d bytes, not text)", st.Size())}
	}
	diff = prefixed("+ ", string(data))
	if len(diff) > maxShown {
		diff = append(diff[:maxShown], fmt.Sprintf("  (and %d more lines)", len(diff)-maxShown))
	}
	return "file", diff
}

// trash reports whether a refused entry is certainly trash: a log or temporary
// file that the backup taken before deleting it holds.
func trash(pa paths, name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	st, err := os.Lstat(filepath.Join(pa.root, name))
	return (ext == ".log" || ext == ".tmp") && err == nil && st.Mode().IsRegular() &&
		slices.ContainsFunc(pa.remembered, func(t backup.Target) bool { return filepath.Base(t.Path) == name })
}

// plan is everything Apply is about to change, worked out before it writes.
type plan struct {
	profiles  []config.Profile // those with an answer, in run order
	staged    map[string][]byte
	decisions map[string]*config.Decision
	// accepted lines, kept and refused entries and files to delete, by profile.
	text, kept, refused, remove map[string][]string
}

// stage works the answers into a plan. Answers about something that is not as
// it was are returned as skipped.
func stage(env Env, cfg *config.Config, names []string, answers []Answer) (*plan, []Item, error) {
	found, err := Look(env, cfg, names)
	if err != nil {
		return nil, nil, err
	}
	// Answers are applied together: a problem that came up for a profile they
	// are for stops all of them.
	for _, problem := range found.Problems {
		if slices.ContainsFunc(answers, func(a Answer) bool { return slices.Contains(a.Item.Profiles, problem.Profile) }) {
			return nil, nil, problem.Err
		}
	}
	items := found.Items
	pl := &plan{staged: map[string][]byte{}, decisions: map[string]*config.Decision{},
		text: map[string][]string{}, kept: map[string][]string{}, refused: map[string][]string{}, remove: map[string][]string{}}
	var skipped []Item
	var chosen []Answer // about the items as they are now
	for _, a := range answers {
		if a.Choice == agents.ChoiceLater {
			continue
		}
		want := a.Item.Question
		i := slices.IndexFunc(items, func(it Item) bool {
			q := it.Question
			return q.Kind == want.Kind && q.Subject == want.Subject && q.State == want.State && slices.Equal(it.Profiles, a.Item.Profiles)
		})
		if i < 0 || (a.Choice == agents.ChoiceYes && want.Yes == "") || (a.Choice == agents.ChoiceNo && want.No == "") {
			skipped = append(skipped, a.Item)
			continue
		}
		chosen = append(chosen, Answer{items[i], a.Choice})
	}
	chosen, clashed := apart(cfg, chosen)
	skipped = append(skipped, clashed...)
	answered := map[string]bool{}
	for _, a := range chosen {
		for _, name := range a.Item.Profiles {
			if err := pl.add(env, cfg, name, a.Item.Question, a.Choice); err != nil {
				var bad *agents.InputError
				if errors.As(err, &bad) {
					return nil, nil, err
				}
				skipped = append(skipped, a.Item)
				break
			}
			answered[name] = true
		}
	}
	all, err := selected(cfg, names)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range all {
		if answered[p.Name] {
			pl.profiles = append(pl.profiles, p)
		}
	}
	return pl, skipped, nil
}

// apart splits off the answers that cannot be in a shared file together with
// another one about the same part. What leaves text as it is wins over what
// changes it, and that over what removes it; between two texts, the first.
func apart(cfg *config.Config, answers []Answer) (apply []Answer, refused []Item) {
	// place is where an answer writes: "" when in no file others use.
	place := func(a Answer) string {
		q := a.Item.Question
		native := q.Kind == agents.NoticeSection || q.Kind == agents.NoticeRemoved || q.Kind == agents.NoticeHeading
		// A part that is in no file of the user's only stops being tracked.
		untracked := q.Kind == agents.NoticeSection && q.No == "" && len(q.Diff) == 0
		if !native || untracked {
			return ""
		}
		p, _ := findProfile(cfg, a.Item.Profiles[0])
		_, file := sharedFile(p)
		return file + "\x00" + q.Subject
	}
	strength := func(a Answer) int {
		switch {
		case a.Choice == agents.ChoiceNo:
			return 0
		case a.Item.Question.Removes:
			return 2
		}
		return 1
	}
	first := map[string]Answer{}
	for _, a := range answers {
		if key := place(a); key != "" {
			if won, ok := first[key]; !ok || strength(a) < strength(won) {
				first[key] = a
			}
		}
	}
	for _, a := range answers {
		won, ok := first[place(a)]
		// Removing twice, adding a part twice and recording without writing
		// agree with each other; two texts for one place do not.
		kind := a.Item.Question.Kind
		agree := !ok || slices.Equal(won.Item.Profiles, a.Item.Profiles) && won.Item.Question.State == a.Item.Question.State ||
			strength(a) == strength(won) && (strength(a) == 2 || strength(a) == 0 && kind != agents.NoticeRemoved || strength(a) == 1 && kind == agents.NoticeHeading)
		if agree {
			apply = append(apply, a)
			continue
		}
		it := a.Item
		it.Why = fmt.Sprintf("the answer for %s about this part was applied instead: both use the same file with your wording, and it cannot hold both answers", strings.Join(won.Item.Profiles, ", "))
		refused = append(refused, it)
	}
	return apply, refused
}

func (pl *plan) add(env Env, cfg *config.Config, name string, q agents.Question, choice agents.Choice) error {
	p, err := findProfile(cfg, name)
	if err != nil {
		return err
	}
	pa := env.pathsOf(p)
	d := pl.decisions[name]
	if d == nil {
		d = &config.Decision{Profile: name, Alias: p.Driver.InstructionAlias()}
		pl.decisions[name] = d
	}
	yes := choice == agents.ChoiceYes
	switch q.Kind {
	case agents.NoticeBlock:
		if yes {
			d.KeepBlocks = append(d.KeepBlocks, q.Subject)
		} else {
			d.DropBlocks = append(d.DropBlocks, q.Subject)
		}
	case agents.NoticeText:
		d.AcceptedText = append(d.AcceptedText, strings.Split(q.Subject, "\n")...)
		pl.text[name] = append(pl.text[name], q.Subject)
	case agents.NoticeNewEntry:
		switch {
		case yes:
			pl.kept[name] = append(pl.kept[name], q.Subject)
		default:
			pl.refused[name] = append(pl.refused[name], q.Subject)
			if trash(pa, q.Subject) {
				pl.remove[name] = append(pl.remove[name], q.Subject)
			}
		}
	default:
		r, ok := p.Rules.(agents.Reviewer)
		if !ok {
			return fmt.Errorf("profile %q cannot answer %s", name, q.Kind)
		}
		rc, err := reviewCtx(env, p, pa)
		if err != nil {
			return err
		}
		edit, err := r.Answer(rc, q, choice, pl.staged)
		if err != nil {
			return err
		}
		if edit != nil {
			d.Extra = append(d.Extra, edit)
		}
	}
	return nil
}

// Apply backs up every profile with an answer and applies all the answers
// together; any failure puts everything back. The caller holds the run lock.
func Apply(env Env, cfgPath string, names []string, answers []Answer) (res ReviewResult, err error) {
	if ReviewInterrupted(env) {
		return res, errors.New("an interrupted review has to be finished first: fix what was said above and run kunshi review again")
	}
	cfg, err := config.Load(cfgPath, env.Home)
	if err != nil {
		return res, err
	}
	pl, skipped, err := stage(env, cfg, names, answers)
	if err != nil {
		return res, err
	}
	res.Skipped = skipped
	if len(pl.profiles) == 0 {
		return res, nil
	}
	s := &syncer{env: env, cfg: cfg, version: "review"}
	note := func(format string, a ...any) { res.Notes = append(res.Notes, fmt.Sprintf(format, a...)) }

	// The last-sync records change while applying; a failure puts them back.
	var records []fileChange
	for _, p := range pl.profiles {
		path := lastSyncPath(env, p.Name)
		before, err := content(path)
		if err != nil {
			return res, err
		}
		records = append(records, fileChange{Path: path, Before: before, Mode: 0o600})
	}

	type taken struct {
		p  config.Profile
		pa paths
		m  *backup.Manifest
	}
	var backups []taken
	j := &journal{Config: cfgPath, Records: records, Text: pl.text, Kept: pl.kept, Refused: pl.refused}
	written := false
	fail := func(err error) (ReviewResult, error) {
		kept := false
		if written {
			// Recorded first, so a kill during the way back finishes it too.
			j.undo()
			if serr := j.save(env); serr != nil {
				note("warning: could not record that the answers are being taken back (%s)", failureReason(serr))
			}
		}
		restored := map[string]bool{}
		for _, b := range backups {
			restored[b.p.Name] = true
			if !written {
				continue
			}
			lines, links, ok := s.rollbackResult(b.p, b.pa, b.m)
			restored[b.p.Name] = ok
			for _, l := range append(lines, links...) {
				note("%s: %s", b.p.Name, l)
			}
		}
		if written {
			failed := append(j.writeFiles(), j.putBack()...)
			res.Notes, kept = append(res.Notes, failed...), len(failed) > 0
		}
		for _, b := range backups {
			unmarkIfRestored(env, b.p.Name, b.m.ID, restored[b.p.Name], note)
		}
		if !kept {
			_ = os.Remove(journalPath(env))
		}
		return res, err
	}
	for _, p := range pl.profiles {
		pa := env.pathsOf(p)
		targets := pa.targets()
		for _, path := range p.Rules.Allowed() {
			// The user's own files a review changes. A linked one is left to the
			// journal: a backup holds the link, not the text.
			if _, linked := fsutil.LinkTarget(path); pl.staged[path] != nil && !linked {
				targets = append(targets, backup.Target{Path: path})
			}
		}
		m, err := backup.Create(env.StateDir, p.Name, env.now(), targets, "review")
		if err != nil {
			return fail(fmt.Errorf("backup: %w", err))
		}
		backups = append(backups, taken{p, pa, m})
		j.Backups = append(j.Backups, journalBackup{p.Name, m.ID})
		if err := markUnfinished(env.StateDir, p.Name, m.ID); err != nil {
			return fail(fmt.Errorf("backup: could not mark it as unfinished: %w", err))
		}
		res.Backups = append(res.Backups, p.Name+" "+m.ID)
	}

	// Everything is worked out, and the config edit checked, before the first
	// write. The config is written last: what it records is then already in
	// the user's files.
	if j.Files, err = pl.changes(env, cfgPath); err != nil {
		return fail(err)
	}
	if err := j.save(env); err != nil {
		return fail(err)
	}
	written = true
	for _, f := range j.Files {
		if err := put(f.Path, f.After, f.Mode); err != nil {
			return fail(err)
		}
	}
	if cfg, err = config.Load(cfgPath, env.Home); err != nil {
		return fail(err)
	}
	s.cfg = cfg
	for _, b := range backups {
		p, err := findProfile(cfg, b.p.Name)
		if err != nil {
			return fail(err)
		}
		pa := env.pathsOf(p)
		rc := ruleCtx{env: env, p: p, pa: pa, write: true, useSnapshot: true}
		was := pa.generated()
		_, notices, err := rc.apply()
		j.add(was)
		if serr := j.save(env); serr != nil && err == nil {
			err = serr
		}
		if err != nil {
			return fail(fmt.Errorf("profile %s: %w", p.Name, err))
		}
		if _, err := verify(env, b.m, pa, p); err != nil {
			return fail(fmt.Errorf("profile %s: verify: %w", p.Name, err))
		}
		if err := pl.record(env, p.Name, notices); err != nil {
			return fail(err)
		}
	}
	for _, b := range backups {
		unmarkBackup(env, b.p.Name, b.m.ID, note)
	}
	if err := os.Remove(journalPath(env)); err != nil {
		note("warning: could not remove the record of the review (%s)", failureReason(err))
	}
	return res, nil
}

// changes are the writes of the answers, in order: the user's own files, the
// state records, then the config.
func (pl *plan) changes(env Env, cfgPath string) (out []fileChange, err error) {
	add := func(path string, after *[]byte, mode os.FileMode) {
		c, cerr := change(path, after, mode)
		if cerr != nil {
			err = errors.Join(err, cerr)
		} else if !same(c.Before, c.After) {
			out = append(out, c)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(pl.staged)) {
		data := pl.staged[path]
		add(path, &data, 0o644)
	}
	var decisions []config.Decision
	for _, p := range pl.profiles {
		decisions = append(decisions, *pl.decisions[p.Name])
		if eerr := pl.entries(env, p, add); eerr != nil {
			return nil, eerr
		}
	}
	data, changed, perr := config.Prepare(cfgPath, env.Home, decisions)
	if perr != nil {
		return nil, perr
	}
	if changed {
		add(cfgPath, &data, 0o600)
	}
	return out, err
}

// entries records the answers about new entries and deletes the trash.
func (pl *plan) entries(env Env, p config.Profile, add func(string, *[]byte, os.FileMode)) error {
	kept, refused := pl.kept[p.Name], pl.refused[p.Name]
	if len(kept)+len(refused) == 0 {
		return nil
	}
	remembered := slices.DeleteFunc(rememberedNames(env, p.Name), func(n string) bool { return slices.Contains(refused, n) })
	declined := readDeclined(env, p.Name)
	for _, name := range kept {
		if _, was := declined[name]; was {
			delete(declined, name)
			remembered = append(remembered, name)
		}
	}
	for _, name := range refused {
		declined[name] = refusal{Hash: fingerprint(filepath.Join(p.Root, name))}
	}
	for path, value := range map[string]any{rememberedPath(env, p.Name): remembered, declinedPath(env, p.Name): declined} {
		data, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		add(path, &data, 0o600)
	}
	for _, name := range pl.remove[p.Name] {
		add(filepath.Join(p.Root, name), nil, 0o600)
	}
	return nil
}

// record takes what was answered off the last-sync record and renews the
// notices the post-rules produce.
func (pl *plan) record(env Env, name string, notices []agents.Notice) error {
	rec := readLastSync(env, name)
	if rec == nil {
		return nil
	}
	rec.Notices = slices.DeleteFunc(rec.Notices, func(n agents.Notice) bool {
		switch n.Kind {
		case agents.NoticeText:
			return slices.ContainsFunc(pl.text[name], func(accepted string) bool {
				lines := strings.Split(accepted, "\n")
				return !slices.ContainsFunc(strings.Split(n.Subject, "\n"), func(l string) bool { return !slices.Contains(lines, strings.TrimRight(l, "\r")) })
			})
		case agents.NoticeNewEntry:
			return slices.Contains(pl.kept[name], n.Subject) || slices.Contains(pl.refused[name], n.Subject)
		}
		return rulesNotice(n.Kind)
	})
	for _, n := range notices {
		n.Profile = name
		rec.Notices = append(rec.Notices, n)
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(lastSyncPath(env, name), data, 0o600)
}
