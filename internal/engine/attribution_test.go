package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestListedPathsReadsOnlyTheKnownFormat(t *testing.T) {
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b c")
	list := "  - " + a + "\n  - " + b + "\n"
	for name, c := range map[string]struct {
		out  string
		want []string
	}{
		"as printed":         {"gentle-ai sync\nSync actions executed: 2 files changed\n" + list, []string{a, b}},
		"one file":           {"Sync actions executed: 1 file changed\n  - " + a + "\n", []string{a}},
		"carriage returns":   {strings.ReplaceAll("Sync actions executed: 2 files changed\n"+list, "\n", "\r\n"), []string{a, b}},
		"nothing changed":    {"gentle-ai sync — no managed sync actions needed\nNo files changed.\n", nil},
		"another header":     {"Files touched:\n" + list, nil},
		"no header":          {list, nil},
		"relative":           {"Sync actions executed: 1 files changed\n  - a/b\n", nil},
		"ends at other text": {"Sync actions executed: 2 files changed\n  - " + a + "\nWarnings:\n  - " + b + "\n", []string{a}},
	} {
		if got := listedPaths(c.out); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v want %v", name, got, c.want)
		}
	}
}

func TestAttributedNamesTheTopLevelEntryBelowAnySpellingOfTheRoot(t *testing.T) {
	d := t.TempDir()
	root, temp := filepath.Join(d, "root"), filepath.Join(d, "tmp", ".claude")
	out := "Sync actions executed: 5 files changed\n"
	for _, p := range []string{
		filepath.Join(root, "alpha", "x"), filepath.Join(temp, "beta", "y"), filepath.Join(temp, "gamma"),
		filepath.Join(d, "elsewhere", "delta"), root,
	} {
		out += "  - " + p + "\n"
	}
	got := attributed(out, []string{root, temp})
	if len(got) != 3 || !got["alpha"] || !got["beta"] || !got["gamma"] {
		t.Errorf("got %v", got)
	}
}
