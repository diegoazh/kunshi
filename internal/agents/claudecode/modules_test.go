package claudecode

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRegenerateLooksInTheBlockThenInModules(t *testing.T) {
	in := NativeReviewInput{
		Template: "<!-- upstream:Alpha -->\n<!-- upstream:Beta -->\n",
		Upstream: "## Alpha\nfrom the block\n",
		Modules:  []string{"## Alpha\nfrom a module\n## Beta\nfirst\n", "## Beta\nsecond\n"},
	}
	res := RegenerateNativeReview(in)
	if len(res.Problems) != 0 || !strings.Contains(res.Output, "from the block") || !strings.Contains(res.Output, "first") || strings.Contains(res.Output, "second") {
		t.Errorf("%+v", res)
	}
	if len(res.Used) != 1 || res.Used[0] != 0 {
		t.Errorf("used=%v", res.Used)
	}
}

func TestRegenerateWithChangedOrMissingAdaptedSectionStillWrites(t *testing.T) {
	res := RegenerateNativeReview(NativeReviewInput{
		Template: "mine\n",
		Upstream: "## Alpha\nnew text\n## Twice\n## Twice\n",
		Adapted: []AdaptedSection{
			{Heading: "Alpha", UpstreamSHA256: strings.Repeat("0", 64)},
			{Heading: "Gone", UpstreamSHA256: strings.Repeat("0", 64)},
			{Heading: "Twice", UpstreamSHA256: strings.Repeat("0", 64)},
		},
	})
	if res.Output != "mine\n" || len(res.Problems) != 0 || len(res.Notes) != 3 || len(res.Hashes) != 1 {
		t.Errorf("%+v", res)
	}
}

func TestModuleDocs(t *testing.T) {
	root := t.TempDir()
	put := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if d := moduleDocs(root); d != nil {
		t.Errorf("no folder: %v", d)
	}
	put("gentle-ai/b.md", "b")
	put("gentle-ai/a/x.MD", "a")
	put("gentle-ai/c.json", "no")
	put("gentle-ai/huge.md", strings.Repeat("x", maxModuleBytes+1))
	if got := strings.Join(moduleDocs(root), ","); got != "a,b" {
		t.Errorf("got %q", got)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// A linked folder is read; a link inside it is not followed.
	moved := filepath.Join(t.TempDir(), "gentle-ai")
	if err := os.Rename(filepath.Join(root, "gentle-ai"), moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, filepath.Join(root, "gentle-ai")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(moved, "b.md"), filepath.Join(moved, "d.md")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(moduleDocs(root), ","); got != "a,b" {
		t.Errorf("got %q", got)
	}
}

func TestAdaptedSectionNoteIsInPlainWords(t *testing.T) {
	res := RegenerateNativeReview(NativeReviewInput{
		Template: "mine\n",
		Upstream: "## Alpha\nnew text\n",
		Adapted:  []AdaptedSection{{Heading: "Alpha", UpstreamSHA256: strings.Repeat("0", 64)}},
	})
	if len(res.Notes) != 1 || strings.Contains(res.Notes[0].Text, "000000") || !strings.Contains(res.Notes[0].Text, "changed since you adapted it") || !strings.Contains(res.Notes[0].Detail, "recorded 00000000") {
		t.Errorf("%+v", res.Notes)
	}
}
