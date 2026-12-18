package claudecode

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

// nativeSource returns the upstream block text. A normal sync reads it from
// the unfiltered CLAUDE.md and stores a snapshot; accept and dry-run may fall
// back to the snapshot, a sync never does, so it cannot use stale upstream text.
func nativeSource(rc agents.RuleCtx, nr *NativeReview) (string, error) {
	nodes, err := markers.Parse(rc.Instruction)
	if err != nil {
		return "", fmt.Errorf("CLAUDE.md markers: %w", err)
	}
	if block, ok := markers.Find(nodes, nr.SourceBlock); ok {
		up := block.Inner()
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
	if rc.UseSnapshot {
		if b, err := os.ReadFile(snapshotPath(rc)); err == nil {
			return string(b), nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("source block %q not found in CLAUDE.md", nr.SourceBlock)
}

// nativeReview regenerates the target from the template and the upstream source block, or keeps the previous file and asks for review.
func (r *rules) nativeReview(rc agents.RuleCtx, nr *NativeReview) (agents.Outcome, error) {
	var out agents.Outcome
	say := func(format string, a ...any) { out.Lines = append(out.Lines, fmt.Sprintf(format, a...)) }
	up, err := nativeSource(rc, nr)
	if err != nil {
		if rc.Dry {
			say("native_review: cannot check (%v); run a real sync first", err)
			return out, nil
		}
		return out, err
	}
	tpl, err := os.ReadFile(nr.Template)
	if err != nil {
		return out, fmt.Errorf("template: %w", err)
	}
	res := RegenerateNativeReview(NativeReviewInput{Template: string(tpl), Upstream: up, Adapted: nr.AdaptedSections, Forbidden: nr.ForbiddenPhrases})
	switch res.Status {
	case StatusFail:
		return out, errors.New(strings.Join(res.Problems, "; "))
	case StatusNeedsReview:
		for _, p := range res.Problems {
			out.Needs = append(out.Needs, "native_review: "+p)
		}
	}
	for _, h := range UnreviewedUpstreamHeadings(string(tpl), up, nr.AdaptedSections, nr.IgnoredUpstreamSections) {
		out.Needs = append(out.Needs, fmt.Sprintf("native_review: upstream heading %q is not imported, adapted or ignored", h))
	}
	if len(out.Needs) > 0 {
		say("native_review: kept previous %s", filepath.Base(nr.Target))
		return out, nil
	}
	cur, err := os.ReadFile(nr.Target)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	switch target, linked := fsutil.LinkTarget(nr.Target); {
	case err == nil && string(cur) == res.Output:
		say("native_review: unchanged")
	case linked:
		say("native_review: skipped, %s is a symlink to %s (this tool never replaces a link with a regular file)", filepath.Base(nr.Target), target)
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

// nativeDrift compares native-review.md with a regeneration from the stored
// upstream snapshot, which is all that is left once CLAUDE.md is filtered.
// nativeDrift compares the target with a regeneration from the last stored upstream snapshot.
func (r *rules) nativeDrift(rc agents.RuleCtx, nr *NativeReview) []string {
	cur, err := os.ReadFile(nr.Target)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{"native_review: target does not exist"}
	}
	snap, err := os.ReadFile(snapshotPath(rc))
	if err != nil {
		return nil // never synced: nothing to compare with
	}
	tpl, err := os.ReadFile(nr.Template)
	if err != nil {
		return []string{"native_review: template is unreadable"}
	}
	res := RegenerateNativeReview(NativeReviewInput{Template: string(tpl), Upstream: string(snap), Adapted: nr.AdaptedSections, Forbidden: nr.ForbiddenPhrases})
	if res.Status == StatusOK && res.Output != string(cur) {
		return []string{"native_review: native-review.md differs from regenerating the last upstream snapshot"}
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
	tpl, err := os.ReadFile(nr.Template)
	if err != nil {
		return nil, fmt.Errorf("native_review template: %w", err)
	}
	res := RegenerateNativeReview(NativeReviewInput{Template: string(tpl), Upstream: up, Adapted: nr.AdaptedSections, Forbidden: nr.ForbiddenPhrases})
	if res.Status == StatusFail {
		return nil, fmt.Errorf("native_review cannot be accepted, it needs a template or config fix: %s", strings.Join(res.Problems, "; "))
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
	plan.ignored = UnreviewedUpstreamHeadings(string(tpl), up, nr.AdaptedSections, nr.IgnoredUpstreamSections)
	return plan, nil
}
