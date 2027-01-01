package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// NativeReviewInput is everything RegenerateNativeReview needs; no I/O is done.
//
// Template placeholders are whole lines:
//
//	<!-- upstream:Heading -->      full upstream section: the heading line up to
//	                               the next heading of the same or higher level
//	<!-- upstream-own:Heading -->  the heading and its own text only, up to the
//	                               next heading of any level
//
// "own" exists because upstream's heading levels are not nested consistently
// (a level-1 title sits inside a level-4 section, and level-3 sections swallow
// unrelated level-4 siblings), so the full-section rule cannot express them.
type NativeReviewInput struct {
	Template string
	Upstream string // text of the extracted gentle-ai:orchestrator block
	// Modules are the other upstream documents. Each heading is looked for in
	// Upstream first and then in these, in order.
	Modules   []string
	Adapted   []AdaptedSection
	Forbidden []string
}

// NativeReviewResult reports the outcome.
type NativeReviewResult struct {
	// Output is the regenerated file; empty when there are Problems.
	Output string
	// Problems are why the file cannot be regenerated.
	Problems []string
	// Notes are adapted sections whose upstream text changed or is gone. The
	// template holds the user's own text, so they do not stop the regeneration.
	Notes []SectionNote
	// Hashes holds the current upstream hash of every adapted section found
	// upstream, so accept can record them.
	Hashes []AdaptedSection
	// Used lists the Modules that supplied at least one heading.
	Used []int
}

// SectionNote is something to review about one adapted section.
type SectionNote struct {
	Heading, Text string
	// Detail is for the steps of a report only.
	Detail string
}

type section struct {
	level, start, endFull, endOwn int
	heading                       string
}

var (
	headingRe     = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*$`)
	placeholderRe = regexp.MustCompile(`^\s*<!--\s*(upstream|upstream-own):(.+?)\s*-->\s*$`)
)

// RegenerateNativeReview fills the template from the upstream documents.
func RegenerateNativeReview(in NativeReviewInput) NativeReviewResult {
	type doc struct {
		lines []string
		secs  []section
	}
	var docs []doc
	for _, text := range append([]string{in.Upstream}, in.Modules...) {
		lines := splitLines(text)
		docs = append(docs, doc{lines, parseSections(lines)})
	}
	var res NativeReviewResult
	used := make([]bool, len(docs))
	lookup := func(heading string, own bool) (string, error) {
		for i, d := range docs {
			text, err := sectionText(d.lines, d.secs, heading, own)
			if errors.Is(err, errNoHeading) {
				continue
			}
			used[i] = used[i] || err == nil
			return text, err
		}
		return "", fmt.Errorf("upstream heading %q %w", heading, errNoHeading)
	}
	fail := func(format string, a ...any) { res.Problems = append(res.Problems, fmt.Sprintf(format, a...)) }

	var out []string
	for _, line := range strings.Split(lf(in.Template), "\n") {
		m := placeholderRe.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line)
			continue
		}
		heading := strings.TrimSpace(m[2])
		text, err := lookup(heading, m[1] == "upstream-own")
		if err != nil {
			fail("%v", err)
			continue
		}
		for _, phrase := range in.Forbidden {
			if strings.Contains(text, phrase) {
				fail("forbidden phrase %q in imported section %q", phrase, heading)
			}
		}
		out = append(out, strings.TrimSuffix(text, "\n"))
	}

	note := func(heading, format string, a ...any) {
		res.Notes = append(res.Notes, SectionNote{Heading: heading, Text: fmt.Sprintf(format, a...)})
	}
	for _, a := range in.Adapted {
		text, err := lookup(a.Heading, false)
		if errors.Is(err, errNoHeading) && a.UpstreamSHA256 == goneHash {
			continue // removed upstream, and the user chose to keep theirs
		}
		if err != nil {
			note(a.Heading, "adapted section %q: %v; your text is kept", a.Heading, err)
			continue
		}
		cur := hashText(text)
		res.Hashes = append(res.Hashes, AdaptedSection{Heading: a.Heading, UpstreamSHA256: cur})
		if cur != a.UpstreamSHA256 {
			note(a.Heading, "adapted section %q: upstream text changed since you adapted it; your text is kept", a.Heading)
			res.Notes[len(res.Notes)-1].Detail = fmt.Sprintf("adapted section %q: recorded %.8s, now %.8s", a.Heading, a.UpstreamSHA256, cur)
		}
	}
	for i := 1; i < len(docs); i++ {
		if used[i] {
			res.Used = append(res.Used, i-1)
		}
	}
	if len(res.Problems) == 0 {
		res.Output = strings.Join(out, "\n")
	}
	return res
}

var errNoHeading = errors.New("not found")

// UpstreamSectionHash returns the SHA-256 (hex) of the full upstream section,
// the value recorded in config adapted_sections.
func UpstreamSectionHash(upstream, heading string) (string, error) {
	lines := splitLines(upstream)
	text, err := sectionText(lines, parseSections(lines), heading, false)
	if err != nil {
		return "", err
	}
	return hashText(text), nil
}

func hashText(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// lf turns CRLF line endings into LF, so text that went through a Windows
// checkout hashes and splits like the same text with LF endings.
func lf(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// splitLines splits on "\n" (after lf), dropping the empty element after a
// final newline.
func splitLines(s string) []string {
	return strings.Split(strings.TrimSuffix(lf(s), "\n"), "\n")
}

// parseSections finds ATX headings outside fenced code blocks.
func parseSections(lines []string) []section {
	var secs []section
	inFence := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			continue
		}
		if m := headingRe.FindStringSubmatch(l); m != nil && !inFence {
			secs = append(secs, section{level: len(m[1]), heading: m[2], start: i})
		}
	}
	for i := range secs {
		secs[i].endFull, secs[i].endOwn = len(lines), len(lines)
		if i+1 < len(secs) {
			secs[i].endOwn = secs[i+1].start
		}
		for j := i + 1; j < len(secs); j++ {
			if secs[j].level <= secs[i].level {
				secs[i].endFull = secs[j].start
				break
			}
		}
	}
	return secs
}

// sectionText returns the section's lines, trailing blank lines trimmed, with a final newline.
func sectionText(lines []string, secs []section, heading string, own bool) (string, error) {
	var found []section
	for _, s := range secs {
		if s.heading == heading {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("upstream heading %q %w", heading, errNoHeading)
	case 1:
	default:
		return "", fmt.Errorf("upstream heading %q appears more than once", heading)
	}
	s := found[0]
	end := s.endFull
	if own {
		end = s.endOwn
	}
	for end > s.start+1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return strings.Join(lines[s.start:end], "\n") + "\n", nil
}
