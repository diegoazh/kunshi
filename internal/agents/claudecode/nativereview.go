package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// Status is the outcome of a native-review regeneration.
type Status int

const (
	// StatusOK means Output is complete and may be written.
	StatusOK Status = iota
	// StatusFail means upstream no longer fits the template; nothing may be written.
	StatusFail
	// StatusNeedsReview means an adapted section's upstream text changed; nothing may be written.
	StatusNeedsReview
)

// String returns the status name used in reports.
func (s Status) String() string {
	return [...]string{"ok", "fail", "needs_review"}[s]
}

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
	Template  string
	Upstream  string // text of the extracted gentle-ai:orchestrator block
	Adapted   []AdaptedSection
	Forbidden []string
}

// NativeReviewResult reports the outcome. Output is set only for StatusOK.
type NativeReviewResult struct {
	Status   Status
	Output   string
	Problems []string
	// Hashes holds the current upstream hash of every adapted section found
	// upstream, also on needs_review so an explicit accept step can record them.
	Hashes []AdaptedSection
}

type section struct {
	level, start, endFull, endOwn int
	heading                       string
}

var (
	headingRe     = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*$`)
	placeholderRe = regexp.MustCompile(`^\s*<!--\s*(upstream|upstream-own):(.+?)\s*-->\s*$`)
)

// RegenerateNativeReview fills the template from the upstream block.
func RegenerateNativeReview(in NativeReviewInput) NativeReviewResult {
	up := splitLines(in.Upstream)
	secs := parseSections(up)
	var res NativeReviewResult
	fail := func(format string, a ...any) {
		res.Status = StatusFail
		res.Problems = append(res.Problems, fmt.Sprintf(format, a...))
	}

	var out []string
	for _, line := range strings.Split(lf(in.Template), "\n") {
		m := placeholderRe.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line)
			continue
		}
		heading := strings.TrimSpace(m[2])
		text, err := sectionText(up, secs, heading, m[1] == "upstream-own")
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

	var needsReview []string
	for _, a := range in.Adapted {
		text, err := sectionText(up, secs, a.Heading, false)
		if err != nil {
			fail("adapted section %q: %v", a.Heading, err)
			continue
		}
		cur := hashText(text)
		res.Hashes = append(res.Hashes, AdaptedSection{Heading: a.Heading, UpstreamSHA256: cur})
		if cur != a.UpstreamSHA256 {
			needsReview = append(needsReview, fmt.Sprintf("adapted section %q: upstream text changed since it was adapted (recorded %.8s, now %.8s); review the local version", a.Heading, a.UpstreamSHA256, cur))
		}
	}
	if res.Status == StatusFail {
		res.Problems = append(res.Problems, needsReview...)
		return res
	}
	if len(needsReview) > 0 {
		res.Status = StatusNeedsReview
		res.Problems = needsReview
		return res
	}
	res.Output = strings.Join(out, "\n")
	return res
}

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
		return "", fmt.Errorf("upstream heading %q not found", heading)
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
