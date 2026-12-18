package postrules

import (
	"reflect"
	"strings"
	"testing"
)

func TestClassifyUnknownBlocksSaysWhereTheyLive(t *testing.T) {
	in := "<!-- keepme -->\n<!-- inner -->\nx\n<!-- /inner -->\n<!-- /keepme -->\n<!-- dropme -->\n<!-- hidden -->\ny\n<!-- /hidden -->\n<!-- /dropme -->\n<!-- top -->\nz\n<!-- /top -->\n"
	got, err := ClassifyUnknownBlocks(in, []string{"keepme"}, []string{"dropme"})
	if err != nil {
		t.Fatal(err)
	}
	want := []UnknownBlock{{Name: "inner", KeptParent: "keepme"}, {Name: "hidden"}, {Name: "top"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%+v", got)
	}
	if _, err := ClassifyUnknownBlocks("<!-- a -->\n", nil, nil); err == nil {
		t.Error("parse error expected")
	}
}

func TestHoldOutNewTextOnlyTouchesTopLevelTextNotInKnown(t *testing.T) {
	in := "my note\nnew stray\n<!-- thing:start -->\n<!-- b -->\nnew inside block\n<!-- /b -->\n\n"
	out, held, err := HoldOutNewText(in, map[string]bool{"my note": true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(held, []string{"new stray", "<!-- thing:start -->"}) {
		t.Fatalf("held=%q", held)
	}
	if !strings.Contains(out, "my note\n") || strings.Contains(out, "new stray") || strings.Contains(out, "thing:start") || !strings.Contains(out, "new inside block") {
		t.Fatalf("out=%q", out)
	}
	out2, held2, _ := HoldOutNewText(in, map[string]bool{"my note": true, "new stray": true, "<!-- thing:start -->": true})
	if len(held2) != 0 || out2 != in {
		t.Fatalf("held=%q out=%q", held2, out2)
	}
	if _, _, err := HoldOutNewText("<!-- a -->\n", nil); err == nil {
		t.Error("parse error expected")
	}
}

const rrIn = "<!-- acme:core -->\nsee ~/.claude/skills\n<!-- /acme:core -->\nplain ~/.claude/x\n<!-- gentle-ai:a -->\nskills at ~/.claude/skills and /home/u/.claude/agents, ~/.claude.json, ~/.claude-other/x\n<!-- gentle-ai:inner -->\n~/.claude/deep\n<!-- /gentle-ai:inner -->\n<!-- /gentle-ai:a -->\n"

func TestRewriteConfigRoot(t *testing.T) {
	out, n, err := RewriteConfigRoot(rrIn, "/home/u", "/home/u/.claude-alt", ".claude")
	if err != nil {
		t.Fatal(err)
	}
	want := "<!-- acme:core -->\nsee ~/.claude/skills\n<!-- /acme:core -->\nplain ~/.claude/x\n<!-- gentle-ai:a -->\nskills at ~/.claude-alt/skills and ~/.claude-alt/agents, ~/.claude.json, ~/.claude-other/x\n<!-- gentle-ai:inner -->\n~/.claude-alt/deep\n<!-- /gentle-ai:inner -->\n<!-- /gentle-ai:a -->\n"
	if out != want || n != 3 {
		t.Fatalf("n=%d out=%q", n, out)
	}
	again, n2, _ := RewriteConfigRoot(out, "/home/u", "/home/u/.claude-alt", ".claude")
	if again != out || n2 != 0 {
		t.Errorf("not idempotent: n=%d", n2)
	}
	abs, _, _ := RewriteConfigRoot(rrIn, "/home/u", "/data/claude-alt", ".claude")
	if !strings.Contains(abs, "/data/claude-alt/skills") {
		t.Errorf("outside HOME uses the absolute path: %q", abs)
	}
	// A root nested under ~/.claude/ would expand again on every run: refuse to rewrite.
	if o, n, _ := RewriteConfigRoot(rrIn, "/home/u", "/home/u/.claude/sub", ".claude"); o != rrIn || n != 0 {
		t.Errorf("nested root must be a no-op")
	}
	if _, _, err := RewriteConfigRoot("<!-- a -->\n", "/h", "/h/.x", ".claude"); err == nil {
		t.Error("parse error expected")
	}
}
