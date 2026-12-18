// Package yamledit holds the yaml.v3 Node helpers used to edit the user's
// config in place without losing comments or key order.
package yamledit

import "gopkg.in/yaml.v3"

// Child returns the value node of key in mapping m. When the key is missing it
// returns nil, or, with list set, appends an empty sequence under key and
// returns it. A nil or non-mapping m yields nil.
func Child(m *yaml.Node, key string, list bool) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	if !list {
		return nil
	}
	v := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
	return v
}

// AppendUnique appends the items that seq does not contain yet.
func AppendUnique(seq *yaml.Node, items []string) {
	have := map[string]bool{}
	for _, n := range seq.Content {
		have[n.Value] = true
	}
	for _, it := range items {
		if !have[it] {
			have[it] = true
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: it})
		}
	}
}
