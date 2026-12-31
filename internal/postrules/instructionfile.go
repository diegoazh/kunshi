// Package postrules holds the pure, per-profile post-sync rules.
package postrules

import (
	"fmt"
	"slices"
	"strings"

	"github.com/diegoazh/kunshi/internal/markers"
)

// FilterResult is the outcome of FilterInstructionFile.
type FilterResult struct {
	Output      string
	Dropped     []string // top-level drop_blocks removed, in document order
	Duplicates  []string // kept blocks that appeared again and were removed
	MissingKeep []string // keep_blocks entries not present in the input
}

type chunk struct {
	name string // block name; empty for text
	raw  string
}

// FilterInstructionFile removes the drop blocks. Everything else stays: the
// keep blocks, the blocks and the text the config does not mention.
//
// first is emitted first (empty means the first entry of keep); everything else
// keeps document order. A block nested in a dropped block and not dropped
// itself is hoisted to the outer block's position (gentle-ai nests
// remote-authorization inside agent-routing); one nested in a block that stays,
// stays inside it, while drop blocks are removed from there too. Each keep
// block appears once; later copies are reported in Duplicates. Blank lines
// around chunks are normalized, so the output is a fixed point.
//
// A missing first block is an error only when it is not one of gentle-ai's
// (name prefix "gentle-ai:"): gentle-ai may rename or remove its own.
func FilterInstructionFile(input string, keep, drop []string, first string) (FilterResult, error) {
	var res FilterResult
	if len(keep) == 0 {
		return res, fmt.Errorf("keep_blocks is empty")
	}
	if first == "" {
		first = keep[0]
	}
	if !slices.Contains(keep, first) {
		return res, fmt.Errorf("first_block %q must be listed in keep_blocks", first)
	}
	nodes, err := markers.Parse(input)
	if err != nil {
		return res, fmt.Errorf("instruction file markers: %w", err)
	}

	seen := map[string]bool{}
	var chunks []chunk
	dropped := func(n markers.Node) bool { return n.Name != "" && slices.Contains(drop, n.Name) }
	// strip is a block that stays, without the drop blocks inside it.
	var strip func(n markers.Node) string
	strip = func(n markers.Node) string {
		if n.Name == "" {
			return n.Text
		}
		var sb strings.Builder
		var inside func(ns []markers.Node, inDropped bool)
		inside = func(ns []markers.Node, inDropped bool) {
			for _, c := range ns {
				switch {
				case dropped(c):
					inside(c.Children, true)
				case c.Name != "" || !inDropped:
					sb.WriteString(strip(c))
				}
			}
		}
		sb.WriteString(n.Open)
		inside(n.Children, false)
		sb.WriteString(n.Close)
		return sb.String()
	}
	var markSeen func([]markers.Node)
	markSeen = func(ns []markers.Node) {
		for _, n := range ns {
			if n.Name == "" || dropped(n) {
				markSeen(n.Children)
				continue
			}
			if slices.Contains(keep, n.Name) {
				if seen[n.Name] {
					res.Duplicates = append(res.Duplicates, n.Name)
				}
				seen[n.Name] = true
			}
			markSeen(n.Children)
		}
	}
	var walk func(ns []markers.Node, top bool)
	walk = func(ns []markers.Node, top bool) {
		for _, n := range ns {
			switch {
			case n.Name == "":
				if top {
					chunks = append(chunks, chunk{raw: trimBlankLines(n.Text)})
				}
			case dropped(n):
				if top {
					res.Dropped = append(res.Dropped, n.Name)
				}
				walk(n.Children, false)
			case slices.Contains(keep, n.Name) && seen[n.Name]:
				res.Duplicates = append(res.Duplicates, n.Name)
			default:
				if slices.Contains(keep, n.Name) {
					seen[n.Name] = true
				}
				chunks = append(chunks, chunk{name: n.Name, raw: strings.TrimRight(strip(n), "\n")})
				markSeen(n.Children)
			}
		}
	}
	walk(nodes, true)

	if !seen[first] && !strings.HasPrefix(first, "gentle-ai:") {
		return res, fmt.Errorf("first_block %q not found in the instruction file", first)
	}
	for _, k := range keep {
		if !seen[k] {
			res.MissingKeep = append(res.MissingKeep, k)
		}
	}

	var parts []string
	for _, c := range chunks {
		if c.name == first {
			parts = append(parts, c.raw)
		}
	}
	for _, c := range chunks {
		if c.name != first && c.raw != "" {
			parts = append(parts, c.raw)
		}
	}
	res.Output = strings.Join(parts, "\n\n") + "\n"
	return res, nil
}

// trimBlankLines removes leading and trailing whitespace-only lines.
func trimBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}
