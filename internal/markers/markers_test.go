package markers

import (
	"strings"
	"testing"
)

const sample = "intro\n<!-- a -->\nA1\n<!-- b:c -->\nB\n<!-- /b:c -->\nA2\n<!-- /a -->\ntail\n"

func TestParseRoundTripsExactBytes(t *testing.T) {
	for _, in := range []string{sample, "", "no markers\n", "no trailing newline", "<!-- x -->\n<!-- /x -->"} {
		nodes, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		var sb strings.Builder
		for _, n := range nodes {
			sb.WriteString(n.Raw())
		}
		if sb.String() != in {
			t.Errorf("round trip mismatch: got %q want %q", sb.String(), in)
		}
	}
}

func TestParseNesting(t *testing.T) {
	nodes, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 3 || nodes[1].Name != "a" || nodes[0].Name != "" || nodes[2].Name != "" {
		t.Fatalf("unexpected top level: %+v", nodes)
	}
	inner, ok := Find(nodes, "b:c")
	if !ok || inner.Inner() != "B\n" {
		t.Fatalf("nested block not found or wrong inner: %+v", inner)
	}
	if got := nodes[1].Inner(); got != "A1\n<!-- b:c -->\nB\n<!-- /b:c -->\nA2\n" {
		t.Errorf("Inner = %q", got)
	}
	if _, ok := Find(nodes, "missing"); ok {
		t.Error("Find(missing) = true")
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"unclosed": "<!-- a -->\nx\n",
		"stray":    "x\n<!-- /a -->\n",
		"mismatch": "<!-- a -->\n<!-- b -->\n<!-- /a -->\n<!-- /b -->\n",
	}
	for name, in := range cases {
		if _, err := Parse(in); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestParseIgnoresFencesAndNonPairMarkers(t *testing.T) {
	in := "```\n<!-- a -->\n```\n<!-- foo:start -->\ntext\n<!-- foo:end -->\n  <!-- inline --> text\n"
	nodes, err := Parse(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Name != "" {
		t.Fatalf("expected a single text node, got %+v", nodes)
	}
}
