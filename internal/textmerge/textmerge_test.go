package textmerge

import (
	"slices"
	"strings"
	"testing"
)

func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, " ")
}

func TestDiffMarksRemovedAndAddedLines(t *testing.T) {
	got := Diff(split("a b c d"), split("a x c d e"))
	want := []string{"  a", "- b", "+ x", "  c", "  d", "+ e"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if got := Diff(nil, split("a")); !slices.Equal(got, []string{"+ a"}) {
		t.Errorf("all new: %q", got)
	}
	if got := Diff(split("a"), nil); !slices.Equal(got, []string{"- a"}) {
		t.Errorf("all gone: %q", got)
	}
}

func TestMerge(t *testing.T) {
	for _, c := range []struct {
		name, base, ours, theirs, want string
		ok                             bool
	}{
		{"only theirs changed", "a b c", "a b c", "a B c", "a B c", true},
		{"only ours changed", "a b c", "a B c", "a b c", "a B c", true},
		{"separate changes", "a b c d e", "A b c d e", "a b c d E", "A b c d E", true},
		{"already applied", "a b c", "a B c", "a B c", "a B c", true},
		{"already applied beside another change", "a b c d e", "A b c D e", "a b c D e", "A b c D e", true},
		{"same line changed twice", "a b c", "a mine c", "a theirs c", "", false},
		{"neighbouring lines", "a b c d", "a mine c d", "a b theirs d", "", false},
		{"both insert at one place", "a b", "a x b", "a y b", "", false},
		{"ours deleted what theirs changed", "a b c", "a c", "a B c", "", false},
		{"theirs adds at the end, ours at the start", "a b", "s a b", "a b e", "s a b e", true},
		{"theirs removes", "a b c d e", "A b c d e", "a b c e", "A b c e", true},
		{"rewritten", "a b c", "p q r", "a b z", "", false},
	} {
		got, ok := Merge(split(c.base), split(c.ours), split(c.theirs))
		if ok != c.ok || (ok && !slices.Equal(got, split(c.want))) {
			t.Errorf("%s: got %q ok=%v", c.name, got, ok)
		}
	}
}

// Texts too large to compare line by line are never guessed at.
func TestHugeTextsAreNotMerged(t *testing.T) {
	big := make([]string, 3000)
	for i := range big {
		big[i] = "x"
	}
	other := append(slices.Clone(big), "y")
	if _, ok := Merge(big, other, append([]string{"z"}, big...)); ok {
		t.Error("merged")
	}
	d := Diff(big, other)
	if len(d) != len(big)+len(other) || d[0] != "- x" || d[len(d)-1] != "+ y" {
		t.Errorf("len=%d", len(d))
	}
}
