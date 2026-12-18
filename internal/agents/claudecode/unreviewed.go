package claudecode

import "strings"

// UnreviewedUpstreamHeadings lists the headings of the upstream block that
// the template does not import, the config does not adapt, and the config
// does not list as ignored, in document order.
//
// Coverage: an `upstream:` placeholder covers its whole section, an
// `upstream-own:` placeholder only its heading, an adapted section its whole
// section (its hash guards the text), an ignored heading only itself (a
// section's range can swallow unrelated siblings, so a wider ignore would
// hide new content). Placeholders naming absent headings cover nothing;
// RegenerateNativeReview reports those.
func UnreviewedUpstreamHeadings(template, upstream string, adapted []AdaptedSection, ignored []string) []string {
	lines := splitLines(upstream)
	secs := parseSections(lines)
	covered := make([]bool, len(secs))
	cover := func(heading string, full bool) {
		for i, s := range secs {
			if s.heading != heading {
				continue
			}
			covered[i] = true
			if !full {
				continue
			}
			for j := i + 1; j < len(secs) && secs[j].start < s.endFull; j++ {
				covered[j] = true
			}
		}
	}
	for _, line := range strings.Split(lf(template), "\n") {
		if m := placeholderRe.FindStringSubmatch(line); m != nil {
			cover(strings.TrimSpace(m[2]), m[1] == "upstream")
		}
	}
	for _, a := range adapted {
		cover(a.Heading, true)
	}
	for _, h := range ignored {
		cover(h, false)
	}
	var out []string
	for i, s := range secs {
		if !covered[i] {
			out = append(out, s.heading)
		}
	}
	return out
}
