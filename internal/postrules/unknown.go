package postrules

import (
	"fmt"
	"slices"

	"github.com/diegoazh/kunshi/internal/markers"
)

// UnknownBlocks lists every marker block, at any depth, whose name is in
// neither keep nor drop: gentle-ai content nobody has decided about. Names
// are returned once each, in document order. FilterInstructionFile would drop such
// blocks silently, so callers must stop on a non-empty result.
func UnknownBlocks(input string, keep, drop []string) ([]string, error) {
	nodes, err := markers.Parse(input)
	if err != nil {
		return nil, fmt.Errorf("instruction file markers: %w", err)
	}
	var out []string
	var walk func([]markers.Node)
	walk = func(ns []markers.Node) {
		for _, n := range ns {
			if n.Name == "" {
				continue
			}
			if !slices.Contains(keep, n.Name) && !slices.Contains(drop, n.Name) && !slices.Contains(out, n.Name) {
				out = append(out, n.Name)
			}
			walk(n.Children)
		}
	}
	walk(nodes)
	return out, nil
}
