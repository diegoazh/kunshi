package claudecode

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestModuleDocsStopsAtItsLimitAndPassesOverWhatItCannotRead(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "gentle-ai")
	if err := os.MkdirAll(filepath.Join(dir, "locked"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range maxModuleFiles + 2 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("m%03d.md", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := maxModuleFiles
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		for _, p := range []string{filepath.Join(dir, "m000.md"), filepath.Join(dir, "locked")} {
			if err := os.Chmod(p, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
		}
	}
	if got := len(moduleDocs(root)); got != want {
		t.Errorf("got %d want %d", got, want)
	}
}

func TestNativeReviewSaysTheHashesAsAStep(t *testing.T) {
	x := newRfx(t, "")
	source := mustRead(t, "testdata/CLAUDE.unfiltered.md")
	changed := strings.Replace(source, "## Entry rule", "## Entry rule\n\nchanged upstream", 1)
	out, err := x.rules.Before(x.ctx(changed))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(out.Lines, func(l string) bool { return strings.Contains(l, "recorded ") }) {
		t.Errorf("lines=%v", out.Lines)
	}
}

// Status compares the target with a regeneration from the stored snapshot.
func TestNativeReviewDriftFromTheSnapshot(t *testing.T) {
	x := newRfx(t, "")
	source := mustRead(t, "testdata/CLAUDE.unfiltered.md")
	if _, err := x.rules.Before(x.ctx(source)); err != nil {
		t.Fatal(err)
	}
	drift := func() string { return strings.Join(x.rules.Drift(x.ctx("")), "\n") }
	if err := os.Remove(x.target); err != nil {
		t.Fatal(err)
	}
	if got := drift(); !strings.Contains(got, "rules file does not exist") {
		t.Errorf("missing target: %q", got)
	}
	x.write(x.target, "mine\n")
	x.write(x.tmpl, "<!-- upstream:No such heading -->\n")
	if got := drift(); strings.Contains(got, "review rules") {
		t.Errorf("a regeneration that is not possible is not drift: %q", got)
	}
}

func TestNativeReviewSnapshotErrors(t *testing.T) {
	x := newRfx(t, "")
	ctx := x.ctx("no block here\n")
	ctx.Write, ctx.UseSnapshot = false, true
	if _, err := x.rules.Before(ctx); err != nil {
		t.Errorf("no snapshot yet: %v", err)
	}
	x.write(x.state, "a file where the state directory should be")
	if _, err := x.rules.Before(x.ctx(mustRead(t, "testdata/CLAUDE.unfiltered.md"))); err == nil {
		t.Error("a snapshot that cannot be written is an error")
	}
}
