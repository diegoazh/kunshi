package agents

import (
	"path/filepath"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

func TestAbsEnv(t *testing.T) {
	abs := testutil.Abs("/a/b")
	for name, tc := range map[string]struct{ val, want string }{
		"unset":       {"", ""},
		"blank":       {"   ", ""},
		"relative":    {"a/b", ""},
		"absolute":    {abs, abs},
		"needs clean": {abs + string(filepath.Separator) + ".." + string(filepath.Separator) + "b", abs},
		"padded":      {"  " + abs + " ", abs},
	} {
		if got := AbsEnv(func(string) string { return tc.val }, "K"); got != tc.want {
			t.Errorf("%s: got %q want %q", name, got, tc.want)
		}
	}
}
