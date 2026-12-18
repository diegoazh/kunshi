package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/testutil"
	"github.com/diegoazh/kunshi/internal/yamledit"
)

const acceptCfgText = `# top comment
gentle_ai: /bin/ga
profiles:
  - name: personal
    root: /r
    default: true
    post_rules:
      instruction_file:
        keep_blocks: [core]   # kept
        drop_blocks: [gentle-ai:persona]
        first_block: core
  - name: aliased
    root: /w
    post_rules:
      alpha_md:
        keep_blocks: [core]
        first_block: core
  - name: plain
    root: /p
`

var acceptCfg = testutil.YAML(acceptCfgText)

func write(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o640); err != nil { // explicit: the umask may have removed bits
		t.Fatal(err)
	}
	return p
}

func TestAcceptRecordsReviewedItemsPreservingCommentsAndMode(t *testing.T) {
	p := write(t, acceptCfg)
	err := Accept(p, h, "personal", "alpha_md", Acceptance{DropBlocks: []string{"gentle-ai:new", "gentle-ai:persona"}, AcceptedText: []string{"stray", "stray"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	for _, want := range []string{"# top comment", "# kept"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("comment %q lost:\n%s", want, raw)
		}
	}
	c, err := Load(p, h)
	if err != nil {
		t.Fatalf("result must stay valid: %v", err)
	}
	f := c.Profiles[0].PostRules.InstructionFile
	if strings.Join(f.DropBlocks, ",") != "gentle-ai:persona,gentle-ai:new" || len(f.AcceptedText) != 1 {
		t.Errorf("file=%+v (no duplicates, appended)", f)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != testutil.Perm(0o640) {
		t.Errorf("mode=%v", st.Mode())
	}
}

func TestAcceptEditsTheAliasKeyTheUserAlreadyUses(t *testing.T) {
	p := write(t, acceptCfg)
	if err := Accept(p, h, "aliased", "alpha_md", Acceptance{DropBlocks: []string{"x"}}, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if strings.Count(string(raw), "instruction_file:") != 1 || !strings.Contains(string(raw), "alpha_md:") {
		t.Errorf("must edit alpha_md in place, not add instruction_file:\n%s", raw)
	}
	c, err := Load(p, h)
	if err != nil || len(c.Profiles[1].PostRules.InstructionFile.DropBlocks) != 1 {
		t.Fatalf("err=%v", err)
	}
}

func TestAcceptRunsTheAgentEditOnPostRules(t *testing.T) {
	p := write(t, acceptCfg)
	extra := func(post *yaml.Node) error {
		yamledit.AppendUnique(yamledit.Child(yamledit.Child(post, "instruction_file", false), "drop_blocks", true), []string{"from-agent"})
		return nil
	}
	if err := Accept(p, h, "personal", "", Acceptance{}, extra); err != nil {
		t.Fatal(err)
	}
	c, _ := Load(p, h)
	if got := c.Profiles[0].PostRules.InstructionFile.DropBlocks; got[len(got)-1] != "from-agent" {
		t.Errorf("drop=%v", got)
	}
	boom := func(*yaml.Node) error { return fmt.Errorf("boom") }
	if err := Accept(p, h, "personal", "", Acceptance{}, boom); err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), `"personal"`) {
		t.Errorf("agent edit error: %v", err)
	}
}

func TestAcceptErrorsAndNoOp(t *testing.T) {
	p := write(t, acceptCfg)
	if err := Accept(p, h, "nope", "", Acceptance{}, nil); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("unknown profile: %v", err)
	}
	if err := Accept(p, h, "plain", "", Acceptance{DropBlocks: []string{"x"}}, nil); err == nil || !strings.Contains(err.Error(), "no instruction_file rule") {
		t.Errorf("no rule: %v", err)
	}
	if err := Accept(p, h, "personal", "", Acceptance{}, nil); err != nil {
		t.Errorf("empty acceptance is a no-op: %v", err)
	}
	if err := Accept(filepath.Join(t.TempDir(), "none.yaml"), h, "x", "", Acceptance{DropBlocks: []string{"x"}}, nil); err == nil {
		t.Error("missing file")
	}
	if err := Accept(write(t, "profiles: [\n"), h, "x", "", Acceptance{DropBlocks: []string{"x"}}, nil); err == nil {
		t.Error("invalid yaml")
	}
	if err := Accept(write(t, "- a\n- b\n"), h, "x", "", Acceptance{DropBlocks: []string{"x"}}, nil); err == nil {
		t.Error("not a mapping")
	}
	// An edit must not leave an invalid config behind.
	bad := func(post *yaml.Node) error {
		yamledit.Child(yamledit.Child(post, "instruction_file", false), "first_block", false).Value = "nope"
		return nil
	}
	if err := Accept(p, h, "personal", "", Acceptance{}, bad); err == nil || !strings.Contains(err.Error(), "refusing to write an invalid config") {
		t.Errorf("invalid result: %v", err)
	}
	if raw, _ := os.ReadFile(p); string(raw) != acceptCfg {
		t.Error("a failed Accept must not modify the file")
	}
}

// accept edits the user's own config on explicit request: a symlinked config
// keeps its link and the real file is updated.
func TestAcceptUpdatesTheRealFileBehindASymlinkedConfigAndKeepsTheLink(t *testing.T) {
	real := write(t, acceptCfg)
	link := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := Accept(link, h, "personal", "", Acceptance{DropBlocks: []string{"gentle-ai:new"}}, nil); err != nil {
		t.Fatal(err)
	}
	if tgt, err := os.Readlink(link); err != nil || tgt != real {
		t.Fatalf("the config link must stay: %q %v", tgt, err)
	}
	b, _ := os.ReadFile(real)
	st, _ := os.Stat(real)
	if !strings.Contains(string(b), "gentle-ai:new") || !strings.Contains(string(b), "# top comment") || st.Mode().Perm() != testutil.Perm(0o640) {
		t.Errorf("real file not updated in place (%v):\n%s", st.Mode(), b)
	}
}

// The edited config is checked with the real home, as Load does. With a root
// of "/" a "~/" root on Windows lost its drive letter and was refused as not
// absolute, although the README example uses "~/" roots.
func TestAcceptValidatesTheEditedConfigWithTheRealHome(t *testing.T) {
	cfg := testutil.YAML(strings.Replace(acceptCfgText, "root: /r", "root: ~/profile-r", 1))
	p := write(t, cfg)
	home := t.TempDir()
	if err := Accept(p, home, "personal", "", Acceptance{DropBlocks: []string{"x"}}, nil); err != nil {
		t.Fatalf("a ~/ root must stay valid with the real home: %v", err)
	}
	c, err := Load(p, home)
	if err != nil || c.Profiles[0].Root != filepath.Join(home, "profile-r") {
		t.Fatalf("root=%v err=%v", c.Profiles[0].Root, err)
	}
	// A home that cannot make a ~/ root absolute is refused, the file is untouched
	// (with "/" the same config would have passed, whatever the real home is).
	q := write(t, cfg)
	err = Accept(q, "relative-home", "personal", "", Acceptance{DropBlocks: []string{"x"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "refusing to write an invalid config") {
		t.Fatalf("validated with the wrong home: %v", err)
	}
	if raw, _ := os.ReadFile(q); string(raw) != cfg {
		t.Error("a refused Accept must not modify the file")
	}
}
