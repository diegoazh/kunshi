package cli

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/engine"
)

// maxNamed is how many subjects a grouped notice line names.
const maxNamed = 3

// kindSummary is the line for several notices of one kind; %d is their number.
var kindSummary = map[string]string{
	agents.NoticeHeading:      "gentle-ai added %d new parts to its review rules",
	agents.NoticeRemoved:      "gentle-ai removed %d parts of its review rules",
	agents.NoticeBlock:        "gentle-ai added %d sets of instructions to your instructions file",
	agents.NoticeMissingBlock: "%d sets of instructions you asked to keep are no longer in your instructions file",
	agents.NoticeOutsideFile:  "%d files gentle-ai wrote outside the profile were not kept",
	agents.NoticeNewEntry:     "%d new files or folders are now in the backups",
	agents.NoticeNotBackedUp:  "%d files or folders are not in the backups",
	agents.NoticeTempPath:     "%d items need a look for temporary paths",
	agents.NoticeLinked:       "%d linked paths were left as they are",
	agents.NoticeSetting:      "%d settings were changed by gentle-ai",
}

// plainText is a notice as the default output words it: without the names of
// kunshi's settings and parts, which --verbose keeps. A kind that has none in
// its own text keeps it.
func plainText(n agents.Notice) string {
	switch n.Kind {
	case agents.NoticeBlock:
		return fmt.Sprintf("gentle-ai added instructions called %q to your instructions file; they are kept", strings.TrimPrefix(n.Subject, "gentle-ai:"))
	case agents.NoticeText:
		return "gentle-ai added new lines to your instructions file; they are kept"
	case agents.NoticeMissingBlock:
		return fmt.Sprintf("the instructions called %q, which you asked to keep, are no longer in your instructions file", strings.TrimPrefix(n.Subject, "gentle-ai:"))
	case agents.NoticeSection:
		return fmt.Sprintf("the part %q of your review rules, in your own words, needs a look; yours is kept", n.Subject)
	case agents.NoticeHeading:
		return fmt.Sprintf("gentle-ai added a new part to its review rules: %q", n.Subject)
	case agents.NoticeRemoved:
		return fmt.Sprintf("gentle-ai removed the part %q of its review rules", n.Subject)
	case agents.NoticeNativeReview:
		return "your review rules file was left as it was (kunshi sync --verbose says why)"
	case agents.NoticeLinked:
		if n.Subject != "links" { // the summary of the backups says it plainly
			return fmt.Sprintf("%s is a link, so kunshi left it as it is", n.Subject)
		}
	case agents.NoticeOutsideState:
		return "gentle-ai changed some of your account settings that kunshi does not copy into this profile, to protect your data"
	}
	return n.Text
}

// sectionsFirst returns the notices with those about sections the user adapted
// ahead of the rest, otherwise in order.
func sectionsFirst(notices []agents.Notice) []agents.Notice {
	rank := func(n agents.Notice) int {
		if n.Kind == agents.NoticeSection {
			return 0
		}
		return 1
	}
	out := slices.Clone(notices)
	slices.SortStableFunc(out, func(a, b agents.Notice) int { return rank(a) - rank(b) })
	return out
}

// groupNotices returns one line per kind of notice, sections the user adapted
// first and always named. A single notice is worded by plainText, and so is
// every warning. omitted reports that a line names only how many there are.
func groupNotices(notices []agents.Notice) (lines []string, omitted bool) {
	var kinds []string
	byKind := map[string][]agents.Notice{}
	for _, n := range sectionsFirst(notices) {
		if byKind[n.Kind] == nil {
			kinds = append(kinds, n.Kind)
		}
		byKind[n.Kind] = append(byKind[n.Kind], n)
	}
	for _, kind := range kinds {
		group := byKind[kind]
		// New lines and a file left as it was say the same thing however many
		// there are: their subjects are not names to list.
		if kind == agents.NoticeText || kind == agents.NoticeNativeReview || kind == agents.NoticeOutsideState {
			lines = append(lines, plainText(group[0]))
			continue
		}
		if len(group) == 1 || kind == agents.NoticeWarning {
			for _, n := range group {
				lines = append(lines, plainText(n))
			}
			continue
		}
		names := make([]string, len(group))
		for i, n := range group {
			names[i] = strconv.Quote(strings.TrimPrefix(n.Subject, "gentle-ai:"))
		}
		list := strings.Join(names, ", ")
		if kind == agents.NoticeSection {
			lines = append(lines, fmt.Sprintf("%d parts of your review rules, in your own words, need a look; yours are kept: %s", len(group), list))
			continue
		}
		format, ok := kindSummary[kind]
		if !ok {
			format = "%d " + kind + " notices"
		}
		line := fmt.Sprintf(format, len(group))
		// Which entries are backed up is always said.
		always := kind == agents.NoticeNewEntry || kind == agents.NoticeNotBackedUp
		if always || len(group) <= maxNamed {
			line += ": " + list
		} else {
			omitted = true
		}
		lines = append(lines, line)
	}
	return lines, omitted
}

// printNotices writes the one block of messages that ask nothing, only when
// there are any: grouped by profile and kind, or every notice when verbose.
func printNotices(w io.Writer, results []engine.ProfileResult, verbose bool) {
	header, more := false, false
	for _, r := range results {
		if len(r.Notices) == 0 {
			continue
		}
		if !header {
			header = true
			fmt.Fprintln(w, "\nNotes:")
		}
		fmt.Fprintf(w, "  %s:\n", r.Name)
		var lines []string
		if verbose {
			for _, n := range sectionsFirst(r.Notices) {
				lines = append(lines, n.Text)
			}
		} else {
			var omitted bool
			lines, omitted = groupNotices(r.Notices)
			more = more || omitted
		}
		for _, l := range lines {
			fmt.Fprintf(w, "    - %s\n", strings.ReplaceAll(l, "\n", "\n      "))
		}
	}
	if more {
		fmt.Fprintln(w, "  (sync --verbose lists every item)")
	}
}
