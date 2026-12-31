package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
)

func (x *tt) fixAppend(old, repl string) {
	x.t.Helper()
	md := rd(x.t, x.fix+"/claude.md")
	if !strings.Contains(md, old) {
		x.t.Fatalf("fixture lacks %q", old)
	}
	wr(x.t, x.fix+"/claude.md", strings.Replace(md, old, repl, 1))
}

func TestNewUnmarkedTextIsKeptAndAcceptRecordsIt(t *testing.T) {
	x := newT(t)
	wr(t, x.personalRoot+"/CLAUDE.md", "my note\n")
	x.fixAppend("<!-- acme:core -->", "my note\n<!-- acme:core -->")
	md := rd(t, x.fix+"/claude.md")
	wr(t, x.fix+"/claude.md", md+"\nstray unmarked line\n<!-- thing:start -->\n")
	r := x.syncPersonal()
	if r.Status != StatusOK || !noticed(r, agents.NoticeText, `"stray unmarked line"`) {
		t.Fatalf("%v\n%s", r.Status, joined(r))
	}
	got := rd(t, x.personalRoot+"/CLAUDE.md")
	if !strings.Contains(got, "my note") || !strings.Contains(got, "stray unmarked") || !strings.Contains(got, "thing:start") || !strings.Contains(got, "acme:core") {
		t.Errorf("all the text stays:\n%.300s", got)
	}
	path := x.writeConfig()
	res, err := Accept(x.env, path, "personal")
	if err != nil || res.Status != StatusOK {
		t.Fatalf("%v %v\n%s", res.Status, err, joined(res))
	}
	if !strings.Contains(joined(res), "accepted: instruction_file accepted_text += ") {
		t.Errorf("report:\n%s", joined(res))
	}
	accepted := x.reload(path).Profiles[0].PostRules.InstructionFile.AcceptedText
	if !slices.Contains(accepted, "stray unmarked line") || !slices.Contains(accepted, "<!-- thing:start -->") {
		t.Errorf("accepted_text=%q", accepted)
	}
	x.cfg = x.reload(path)
	wr(t, x.personalRoot+"/CLAUDE.md", "my note\n")
	if r = x.syncPersonal(); noticed(r, agents.NoticeText, "stray") {
		t.Errorf("accepted text is known: %v", r.Notices)
	}
}

func TestStatusShowsNoticesWithoutDrift(t *testing.T) {
	x := newT(t)
	x.fixAppend("<!-- gentle-ai:persona -->", "<!-- gentle-ai:newthing -->\nn\n<!-- /gentle-ai:newthing -->\n<!-- gentle-ai:persona -->")
	// A record left by an earlier version, which held the block out.
	wr(t, x.state+"/upstream/personal/pending-blocks.json", `{"blocks":["gentle-ai:newthing"]}`)
	x.syncPersonal()
	sts, _ := Status(x.env, x.cfg, []string{"personal"})
	if len(sts[0].Drift) != 0 || len(sts[0].LastSync.Notices) != 1 {
		t.Errorf("drift=%v notices=%v", sts[0].Drift, sts[0].LastSync.Notices)
	}
	if n := sts[0].LastSync.Notices[0]; n.Profile != "personal" || n.Kind != agents.NoticeBlock || n.Subject != "gentle-ai:newthing" {
		t.Errorf("notice=%+v", n)
	}
	if exists(x.state + "/upstream/personal/pending-blocks.json") {
		t.Error("the old record must be removed")
	}
}

func TestRewriteConfigRootPathsForExtraProfileOnly(t *testing.T) {
	x := newT(t)
	x.fixAppend("<!-- /gentle-ai:engram-protocol -->", "skills at ~/.claude/skills and "+filepath.ToSlash(x.home)+"/.claude/agents\n<!-- /gentle-ai:engram-protocol -->")
	x.fixAppend("core text", "core text ~/.claude/mine")
	rep, err := x.sync(SyncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w := rd(t, x.workRoot+"/CLAUDE.md")
	if !strings.Contains(w, "skills at ~/.claude-alt/skills and ~/.claude-alt/agents") || !strings.Contains(w, "core text ~/.claude/mine") {
		t.Errorf("work CLAUDE.md:\n%s", w)
	}
	if !strings.Contains(joined(x.result(rep, "work")), "rewrite_config_root_paths: rewrote 2 occurrence(s)") {
		t.Errorf("report:\n%s", joined(x.result(rep, "work")))
	}
	p := rd(t, x.personalRoot+"/CLAUDE.md")
	if !strings.Contains(p, "skills at ~/.claude/skills") || strings.Contains(joined(x.result(rep, "personal")), "rewrite_config_root_paths") {
		t.Error("default profile must not be rewritten")
	}
	_, _ = x.sync(SyncOptions{Profiles: []string{"work"}})
	if rd(t, x.workRoot+"/CLAUDE.md") != w {
		t.Error("not idempotent")
	}
	// Equivalence with what the fork wrote: every ~/.claude/ inside gentle-ai blocks becomes the profile path.
	off := false
	x.cfg.Profiles[1].PostRules.RewriteConfigRootPaths = &off
	x.sync(SyncOptions{Profiles: []string{"work"}})
	if !strings.Contains(rd(t, x.workRoot+"/CLAUDE.md"), "skills at ~/.claude/skills") {
		t.Error("rewrite_config_root_paths: false must leave paths alone")
	}
}

func TestRewriteDryRunPlansWithoutWriting(t *testing.T) {
	x := newT(t)
	wr(t, x.workRoot+"/CLAUDE.md", "<!-- acme:core -->\nc\n<!-- /acme:core -->\n<!-- gentle-ai:engram-protocol -->\n~/.claude/x\n<!-- /gentle-ai:engram-protocol -->\n")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}, DryRun: true})
	if !strings.Contains(joined(x.result(rep, "work")), "rewrite_config_root_paths: would rewrite 1 occurrence(s)") {
		t.Errorf("%s", joined(x.result(rep, "work")))
	}
	if !strings.Contains(rd(t, x.workRoot+"/CLAUDE.md"), "~/.claude/x") {
		t.Error("dry-run wrote")
	}
}
