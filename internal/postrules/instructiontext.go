package postrules

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/diegoazh/kunshi/internal/markers"
)

// UnknownBlock is a marker block named in neither keep nor drop.
type UnknownBlock struct {
	Name string
	// KeptParent is the nearest kept ancestor when the block sits inside a kept
	// block (it then stays in the file); empty when FilterInstructionFile holds it out.
	KeptParent string
}

// ClassifyUnknownBlocks is UnknownBlocks with placement: one entry per name, in
// document order.
func ClassifyUnknownBlocks(input string, keep, drop []string) ([]UnknownBlock, error) {
	nodes, err := markers.Parse(input)
	if err != nil {
		return nil, fmt.Errorf("instruction file markers: %w", err)
	}
	var out []UnknownBlock
	var walk func(ns []markers.Node, keptParent string)
	walk = func(ns []markers.Node, keptParent string) {
		for _, n := range ns {
			if n.Name == "" {
				continue
			}
			known := slices.Contains(keep, n.Name) || slices.Contains(drop, n.Name)
			if !known && !slices.ContainsFunc(out, func(u UnknownBlock) bool { return u.Name == n.Name }) {
				out = append(out, UnknownBlock{Name: n.Name, KeptParent: keptParent})
			}
			child := keptParent
			if slices.Contains(keep, n.Name) && child == "" {
				child = n.Name
			}
			walk(n.Children, child)
		}
	}
	walk(nodes, "")
	return out, nil
}

// HoldOutNewText removes non-blank top-level lines (text outside marker
// blocks, including plain-text range markers such as x:start) that are not in
// known. It returns the new text and the removed lines in order.
func HoldOutNewText(input string, known map[string]bool) (string, []string, error) {
	nodes, err := markers.Parse(input)
	if err != nil {
		return "", nil, fmt.Errorf("instruction file markers: %w", err)
	}
	var held []string
	var sb strings.Builder
	for _, n := range nodes {
		if n.Name != "" {
			sb.WriteString(n.Raw())
			continue
		}
		for _, line := range strings.SplitAfter(n.Text, "\n") {
			trimmed := strings.TrimRight(line, "\r\n")
			if strings.TrimSpace(trimmed) != "" && !known[trimmed] {
				held = append(held, trimmed)
				continue
			}
			sb.WriteString(line)
		}
	}
	return sb.String(), held, nil
}

// RewriteConfigRoot rewrites the stock config root ("~/<rel>/" and
// "<home>/<rel>/", where rel is the agent's config root relative to home, for
// example ".claude") to the profile root inside gentle-ai managed blocks (name
// prefix "gentle-ai:", any depth) and nowhere else. root is written in tilde
// form when it is under home. It returns the number of replacements. A root
// inside the stock root would expand on every run, so that case is left alone.
func RewriteConfigRoot(input, home, root, rel string) (string, int, error) {
	nodes, err := markers.Parse(input)
	if err != nil {
		return "", 0, fmt.Errorf("instruction file markers: %w", err)
	}
	target := filepath.ToSlash(root)
	if r, ok := strings.CutPrefix(target, filepath.ToSlash(home)+"/"); ok {
		target = "~/" + r
	}
	target += "/"
	tilde, abs := "~/"+rel+"/", filepath.ToSlash(home)+"/"+rel+"/"
	if strings.HasPrefix(target, tilde) || strings.HasPrefix(target, abs) {
		return input, 0, nil
	}
	count := 0
	repl := strings.NewReplacer(tilde, target, abs, target)
	var emit func(ns []markers.Node, managed bool) string
	emit = func(ns []markers.Node, managed bool) string {
		var sb strings.Builder
		for _, n := range ns {
			switch {
			case n.Name == "" && managed:
				count += strings.Count(n.Text, tilde) + strings.Count(n.Text, abs)
				sb.WriteString(repl.Replace(n.Text))
			case n.Name == "":
				sb.WriteString(n.Text)
			default:
				sb.WriteString(n.Open)
				sb.WriteString(emit(n.Children, managed || strings.HasPrefix(n.Name, "gentle-ai:")))
				sb.WriteString(n.Close)
			}
		}
		return sb.String()
	}
	return emit(nodes, false), count, nil
}
