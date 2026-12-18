// Package markers parses <!-- name --> ... <!-- /name --> blocks in text files.
//
// A marker is a line whose trimmed content is exactly the comment. Markers
// inside fenced code blocks are ignored, and so are the range markers that
// gentle-ai uses as plain text (<!-- name:start --> / <!-- name:end -->).
package markers

import (
	"fmt"
	"regexp"
	"strings"
)

// Node is either a text run (Name == "") or a marker block.
type Node struct {
	Name     string
	Text     string // raw text run
	Open     string // raw opening marker line, including its line ending
	Close    string // raw closing marker line, including its line ending
	Children []Node
}

var markerRe = regexp.MustCompile(`^<!--\s+(/?)([A-Za-z0-9][A-Za-z0-9_.:-]*)\s+-->$`)

// Raw reconstructs the exact source bytes of the node.
func (n Node) Raw() string {
	if n.Name == "" {
		return n.Text
	}
	return n.Open + n.Inner() + n.Close
}

// Inner returns the exact source bytes between the markers.
func (n Node) Inner() string {
	if n.Name == "" {
		return n.Text
	}
	var sb strings.Builder
	for _, c := range n.Children {
		sb.WriteString(c.Raw())
	}
	return sb.String()
}

type frame struct {
	node Node
	line int
}

// Parse splits text into nodes.
func Parse(text string) ([]Node, error) {
	var stack []frame
	var top []Node
	var run strings.Builder
	inFence := false

	add := func(n Node) {
		if len(stack) == 0 {
			top = append(top, n)
		} else {
			f := &stack[len(stack)-1]
			f.node.Children = append(f.node.Children, n)
		}
	}
	flush := func() {
		if run.Len() > 0 {
			add(Node{Text: run.String()})
			run.Reset()
		}
	}

	for i, line := range strings.SplitAfter(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
		}
		m := markerRe.FindStringSubmatch(trimmed)
		if inFence || m == nil || strings.HasSuffix(m[2], ":start") || strings.HasSuffix(m[2], ":end") {
			run.WriteString(line)
			continue
		}
		flush()
		name := m[2]
		if m[1] == "" {
			stack = append(stack, frame{node: Node{Name: name, Open: line}, line: i + 1})
			continue
		}
		if len(stack) == 0 {
			return nil, fmt.Errorf("line %d: closing marker %q without an opening marker", i+1, name)
		}
		f := stack[len(stack)-1]
		if f.node.Name != name {
			return nil, fmt.Errorf("line %d: closing marker %q does not match open block %q (line %d)", i+1, name, f.node.Name, f.line)
		}
		stack = stack[:len(stack)-1]
		f.node.Close = line
		add(f.node)
	}
	if len(stack) > 0 {
		f := stack[len(stack)-1]
		return nil, fmt.Errorf("line %d: block %q is never closed", f.line, f.node.Name)
	}
	flush()
	return top, nil
}

// Find returns the first block called name, at any depth, in document order.
func Find(nodes []Node, name string) (Node, bool) {
	for _, n := range nodes {
		if n.Name == "" {
			continue
		}
		if n.Name == name {
			return n, true
		}
		if c, ok := Find(n.Children, name); ok {
			return c, true
		}
	}
	return Node{}, false
}
