package claudecode

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/markers"
	"github.com/diegoazh/kunshi/internal/yamledit"
)

func snapshotPath(rc agents.RuleCtx) string {
	return filepath.Join(rc.StateDir, "upstream", rc.Profile.Name, "native-source.md")
}

// nativeSource returns the upstream block text, empty when CLAUDE.md has no
// such block. A sync reads it from the unfiltered CLAUDE.md and stores a
// snapshot; accept and dry-run may fall back to the snapshot, a sync never
// does, so it cannot use stale upstream text.
func nativeSource(rc agents.RuleCtx, nr *NativeReview) (string, error) {
	nodes, err := markers.Parse(rc.Instruction)
	if err != nil {
		return "", fmt.Errorf("CLAUDE.md markers: %w", err)
	}
	block, ok := markers.Find(nodes, nr.SourceBlock)
	if !ok && rc.UseSnapshot {
		b, err := os.ReadFile(snapshotPath(rc))
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return string(b), err
	}
	up := ""
	if ok {
		up = block.Inner()
	}
	if rc.Write {
		p := snapshotPath(rc)
		if err := fsutil.MkdirAllPrivate(filepath.Dir(p)); err != nil {
			return "", err
		}
		if err := fsutil.WriteFileAtomic(p, []byte(up), 0o600); err != nil {
			return "", err
		}
	}
	return up, nil
}

// regenerate reads the template and applies it to the block and the modules.
func regenerate(rc agents.RuleCtx, nr *NativeReview, up string) (tpl string, modules []string, res NativeReviewResult, err error) {
	b, err := os.ReadFile(nr.Template)
	if err != nil {
		return "", nil, res, err
	}
	modules = moduleDocs(rc.Profile.Root)
	res = RegenerateNativeReview(NativeReviewInput{Template: string(b), Upstream: up, Modules: modules, Adapted: nr.AdaptedSections, Forbidden: nr.ForbiddenPhrases})
	return string(b), modules, res, nil
}

// unreviewed lists the new headings of the block and of the module files that
// supplied a heading; other module files are none of this file's business.
func unreviewed(nr *NativeReview, tpl, up string, modules []string, res NativeReviewResult) []string {
	docs := []string{up}
	for _, i := range res.Used {
		docs = append(docs, modules[i])
	}
	var out []string
	for i, d := range docs {
		var moved []string
		if i > 0 {
			moved = wrapperHeadings(d)
		}
		for _, h := range UnreviewedUpstreamHeadings(tpl, d, nr.AdaptedSections, nr.IgnoredUpstreamSections) {
			if !slices.Contains(out, h) && !slices.Contains(moved, h) {
				out = append(out, h)
			}
		}
	}
	return out
}

// wrapperHeadings are the headings a separate file has only because text was
// moved into it: its title, and headings with no text of their own.
func wrapperHeadings(doc string) (out []string) {
	lines := splitLines(doc)
	secs := parseSections(lines)
	first := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) != "" })
	for i, s := range secs {
		title := i == 0 && len(secs) > 1 && s.start == first && s.endFull == len(lines)
		if title || strings.TrimSpace(strings.Join(lines[s.start+1:s.endOwn], "")) == "" {
			out = append(out, s.heading)
		}
	}
	return out
}

// nativeReview regenerates the target from the template and the upstream
// documents, or leaves the user's file as it is and says why.
func (r *rules) nativeReview(rc agents.RuleCtx, nr *NativeReview) (agents.Outcome, error) {
	var out agents.Outcome
	say := func(format string, a ...any) { out.Lines = append(out.Lines, fmt.Sprintf(format, a...)) }
	note := func(kind, subject, format string, a ...any) {
		out.Notices = append(out.Notices, agents.Notice{Kind: kind, Subject: subject, Text: "native_review: " + fmt.Sprintf(format, a...)})
	}
	name := filepath.Base(nr.Target)
	if rc.Write {
		// Before the stored block is replaced: what it holds may be the text an
		// adapted section started from.
		if old, err := os.ReadFile(snapshotPath(rc)); err == nil {
			if tpl, err := os.ReadFile(nr.Template); err == nil {
				if err := remember(rc, nr, string(tpl), append([]string{string(old)}, moduleDocs(rc.Profile.Root)...)); err != nil {
					return out, err
				}
			}
		}
	}
	up, err := nativeSource(rc, nr)
	if err != nil {
		if rc.Dry {
			say("native_review: cannot check (%v); run a real sync first", err)
			return out, nil
		}
		return out, err
	}
	tpl, modules, res, err := regenerate(rc, nr, up)
	if err != nil {
		return out, fmt.Errorf("template: %w", err)
	}
	if rc.Write {
		if err := remember(rc, nr, tpl, append([]string{up}, modules...)); err != nil {
			return out, err
		}
	}
	for _, n := range res.Notes {
		note(agents.NoticeSection, n.Heading, "%s", n.Text)
		if n.Detail != "" {
			say("native_review: %s", n.Detail)
		}
	}
	for _, h := range unreviewed(nr, tpl, up, modules, res) {
		note(agents.NoticeHeading, h, "upstream heading %q is not imported, adapted or ignored", h)
	}
	cur, err := os.ReadFile(nr.Target)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	if len(res.Problems) > 0 {
		say("native_review: left %s as it is", name)
		problems := slices.Clone(res.Problems)
		// A copied part gentle-ai removed is a question for review, not a
		// mistake to fix by hand.
		removed, _ := review{rc: rc, nr: nr, up: up, modules: modules, tpl: lf(tpl)}.removedCopies()
		for _, c := range removed {
			note(agents.NoticeRemoved, c.heading, "upstream no longer has the copied part %q", c.heading)
			missing := fmt.Sprintf("upstream heading %q %v", c.heading, errNoHeading)
			problems = slices.DeleteFunc(problems, func(p string) bool { return p == missing })
		}
		if len(problems) > 0 {
			note(agents.NoticeNativeReview, name, "%s was left as it is: %s", name, strings.Join(problems, "; "))
		}
		return out, nil
	}
	switch target, linked := fsutil.LinkTarget(nr.Target); {
	case err == nil && string(cur) == res.Output:
		say("native_review: unchanged")
	case linked:
		say("native_review: skipped, %s is a symlink to %s", name, target)
		note(agents.NoticeLinked, name, "skipped, %s is a symlink to %s (this tool never replaces a link with a regular file)", name, target)
	case rc.Write:
		if err := fsutil.MkdirAllPrivate(filepath.Dir(nr.Target)); err != nil {
			return out, err
		}
		if err := fsutil.WriteFileAtomic(nr.Target, []byte(res.Output), 0o644); err != nil {
			return out, err
		}
		say("native_review: wrote %s", nr.Target)
	default:
		say("native_review: would write %s", nr.Target)
	}
	return out, nil
}

const driftMissing = "your review rules file does not exist yet; run kunshi sync"

// nativeDrift compares the target with a regeneration from the last stored
// upstream snapshot, which is all that is left of the block once CLAUDE.md is
// filtered. A regeneration that is not possible is not drift: the sync says so
// in a notice and keeps the file.
func (r *rules) nativeDrift(rc agents.RuleCtx, nr *NativeReview) []string {
	cur, cerr := os.ReadFile(nr.Target)
	missing := errors.Is(cerr, fs.ErrNotExist)
	snap, err := os.ReadFile(snapshotPath(rc))
	if err != nil {
		if missing {
			return []string{driftMissing}
		}
		return nil // never synced: nothing to compare with
	}
	_, _, res, err := regenerate(rc, nr, string(snap))
	switch {
	case err != nil:
		return []string{"the file with your wording of the review rules cannot be read: " + nr.Template}
	case len(res.Problems) > 0:
		return nil
	case missing:
		return []string{driftMissing}
	case res.Output != string(cur):
		return []string{"your review rules file is not what kunshi would write now; run kunshi sync"}
	}
	return nil
}

// acceptPlan is what accept records for native_review.
type acceptPlan struct {
	ignored []string
	hashes  map[string]string
	order   []string
}

// Describe lists, one line each, what accept would record in the config.
func (p *acceptPlan) Describe() []string {
	var out []string
	if len(p.ignored) > 0 {
		q := make([]string, len(p.ignored))
		for i, s := range p.ignored {
			q[i] = fmt.Sprintf("%q", s)
		}
		out = append(out, "accepted: native_review ignored_upstream_sections += "+strings.Join(q, ", "))
	}
	for _, h := range p.order {
		out = append(out, fmt.Sprintf("accepted: native_review adapted %q now records upstream hash %.8s", h, p.hashes[h]))
	}
	return out
}

// Apply edits the post_rules YAML node in place: new ignored headings and the new upstream hash of adapted sections.
func (p *acceptPlan) Apply(postRules *yaml.Node) error {
	nr := yamledit.Child(postRules, "native_review", false)
	if nr == nil {
		return errors.New("profile has no native_review rule")
	}
	if len(p.ignored) > 0 {
		yamledit.AppendUnique(yamledit.Child(nr, "ignored_upstream_sections", true), p.ignored)
	}
	adapted := yamledit.Child(nr, "adapted_sections", false)
	for _, heading := range p.order {
		done := false
		if adapted != nil {
			for _, e := range adapted.Content {
				if h := yamledit.Child(e, "heading", false); h != nil && h.Value == heading {
					v := yamledit.Child(e, "upstream_sha256", false)
					if v == nil {
						return fmt.Errorf("adapted section %q has no upstream_sha256", heading)
					}
					v.Value, v.Tag, v.Style = p.hashes[heading], "!!str", 0
					done = true
				}
			}
		}
		if !done {
			return fmt.Errorf("adapted section %q not found in config", heading)
		}
	}
	return nil
}

// PlanAccept computes the headings and hashes accept would record.
func (r *rules) PlanAccept(rc agents.RuleCtx) (agents.AcceptPlan, error) {
	nr := r.NativeReview
	if nr == nil {
		return nil, nil
	}
	up, err := nativeSource(rc, nr)
	if err != nil {
		return nil, fmt.Errorf("native_review: %w", err)
	}
	tpl, modules, res, err := regenerate(rc, nr, up)
	if err != nil {
		return nil, fmt.Errorf("native_review template: %w", err)
	}
	recorded := map[string]string{}
	for _, a := range nr.AdaptedSections {
		recorded[a.Heading] = a.UpstreamSHA256
	}
	plan := &acceptPlan{hashes: map[string]string{}}
	for _, h := range res.Hashes {
		if recorded[h.Heading] != h.UpstreamSHA256 {
			plan.hashes[h.Heading] = h.UpstreamSHA256
			plan.order = append(plan.order, h.Heading)
		}
	}
	sortStrings(plan.order)
	plan.ignored = unreviewed(nr, tpl, up, modules, res)
	return plan, nil
}
