package postrules

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/diegoazh/kunshi/internal/markers"
)

// NewText lists the non-blank lines of the text outside marker blocks
// (including plain-text range markers such as x:start) that are not in known,
// in order.
func NewText(input string, known map[string]bool) ([]string, error) {
	nodes, err := markers.Parse(input)
	if err != nil {
		return nil, fmt.Errorf("instruction file markers: %w", err)
	}
	var out []string
	for _, n := range nodes {
		if n.Name != "" {
			continue
		}
		for _, line := range strings.Split(n.Text, "\n") {
			line = strings.TrimRight(line, "\r")
			if strings.TrimSpace(line) != "" && !known[line] {
				out = append(out, line)
			}
		}
	}
	return out, nil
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
