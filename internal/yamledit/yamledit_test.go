package yamledit

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestChildFindsCreatesListsAndIgnoresNonMappings(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("a: 1\nb: [x]\n"), &doc); err != nil {
		t.Fatal(err)
	}
	m := doc.Content[0]
	if n := Child(m, "a", false); n == nil || n.Value != "1" {
		t.Errorf("a=%v", n)
	}
	if Child(m, "missing", false) != nil {
		t.Error("missing key without list creates nothing")
	}
	l := Child(m, "new", true)
	if l == nil || l.Kind != yaml.SequenceNode || Child(m, "new", false) != l {
		t.Errorf("list not created and reused: %v", l)
	}
	if Child(nil, "a", false) != nil || Child(Child(m, "b", false), "a", true) != nil {
		t.Error("nil and non-mapping parents yield nil")
	}
}

func TestAppendUniqueSkipsExistingAndDuplicates(t *testing.T) {
	seq := &yaml.Node{Kind: yaml.SequenceNode}
	AppendUnique(seq, []string{"a", "b", "a"})
	AppendUnique(seq, []string{"b", "c"})
	var got []string
	for _, n := range seq.Content {
		got = append(got, n.Value)
	}
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Errorf("got=%v", got)
	}
}
