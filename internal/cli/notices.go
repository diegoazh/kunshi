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
	agents.NoticeHeading:      "native_review: %d new sections in gentle-ai's text are not in your template",
	agents.NoticeBlock:        "instruction_file: %d blocks in neither keep_blocks nor drop_blocks are kept",
	agents.NoticeMissingBlock: "instruction_file: %d keep_blocks entries were not found",
	agents.NoticeOutsideFile:  "%d files gentle-ai wrote outside the profile were not kept",
	agents.NoticeNewEntry:     "%d new files or folders are now in the backups",
	agents.NoticeNotBackedUp:  "%d files or folders are not in the backups",
	agents.NoticeTempPath:     "%d items need a look for temporary paths",
	agents.NoticeLinked:       "%d linked paths were left as they are",
	agents.NoticeSetting:      "%d settings were changed by gentle-ai",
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
// first and always named. A single notice keeps its own text, and so does every
// warning. omitted reports that a line names only how many there are.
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
		if len(group) == 1 || kind == agents.NoticeWarning {
			for _, n := range group {
				lines = append(lines, n.Text)
			}
			continue
		}
		names := make([]string, len(group))
		for i, n := range group {
			names[i] = strconv.Quote(n.Subject)
		}
		list := strings.Join(names, ", ")
		if kind == agents.NoticeSection {
			lines = append(lines, fmt.Sprintf("native_review: %d sections you adapted need a look, your text is kept: %s", len(group), list))
			continue
		}
		format, ok := kindSummary[kind]
		if !ok {
			format = "%d " + kind + " notices"
		}
		line := fmt.Sprintf(format, len(group))
		// The subject of new text is the text itself, never a name to list.
		// Which entries are backed up is always said.
		always := kind == agents.NoticeNewEntry || kind == agents.NoticeNotBackedUp
		if always || len(group) <= maxNamed && kind != agents.NoticeText {
			line += ": " + list
		} else {
			omitted = true
		}
		lines = append(lines, line)
	}
	return lines, omitted
}

// printNotices writes the one block of optional things to review, only when
// there are any: grouped by profile and kind, or every notice when verbose.
func printNotices(w io.Writer, results []engine.ProfileResult, verbose bool) {
	header, more := false, false
	for _, r := range results {
		if len(r.Notices) == 0 {
			continue
		}
		if !header {
			header = true
			fmt.Fprintln(w, "\nTo review (optional):")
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
