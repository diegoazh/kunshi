package engine

import (
	"path/filepath"
	"strings"
	"testing"
)

func (x *tt) fixAppend(old, repl string) {
	x.t.Helper()
	md := rd(x.t, x.fix+"/claude.md")
	if !strings.Contains(md, old) {
		x.t.Fatalf("fixture lacks %q", old)
	}
	wr(x.t, x.fix+"/claude.md", strings.Replace(md, old, repl, 1))
}

func TestUnknownBlockNestedInKeptBlockIsReportedAsKeptNotHeldOut(t *testing.T) {
	x := newT(t)
	x.fixAppend("<!-- /gentle-ai:engram-protocol -->", "<!-- gentle-ai:nested -->\nn\n<!-- /gentle-ai:nested -->\n<!-- /gentle-ai:engram-protocol -->")
	r := x.syncPersonal()
	if r.Status != StatusNeedsReview {
		t.Fatalf("%v\n%s", r.Status, joined(r))
	}
	n := strings.Join(r.NeedsReview, "\n")
	if !strings.Contains(n, `"gentle-ai:nested"`) || !strings.Contains(n, `stays in CLAUDE.md inside kept block "gentle-ai:engram-protocol"`) || strings.Contains(n, "held out") {
		t.Errorf("needs=%s", n)
	}
	if !strings.Contains(rd(t, x.personalRoot+"/CLAUDE.md"), "gentle-ai:nested") {
		t.Error("nested block stays in the file")
	}
	if exists(x.state + "/upstream/personal/pending-blocks.json") {
		t.Error("only held-out blocks are pending")
	}
}

func TestHeldOutBlockIsNotReportedAsDropped(t *testing.T) {
	x := newT(t)
	x.fixAppend("<!-- gentle-ai:persona -->", "<!-- gentle-ai:newthing -->\nn\n<!-- /gentle-ai:newthing -->\n<!-- gentle-ai:persona -->")
	r := x.syncPersonal()
	out := joined(r)
	if !strings.Contains(out, "instruction_file: rewrote; dropped gentle-ai:persona, gentle-ai:orchestrator, gentle-ai:agent-routing") ||
		!strings.Contains(out, "instruction_file: held out (needs review): gentle-ai:newthing") {
		t.Errorf("report:\n%s", out)
	}
	if strings.Contains(strings.Join(r.Lines, "\n"), "dropped gentle-ai:newthing") || strings.Contains(strings.Join(r.Lines, "\n"), ", gentle-ai:newthing,") {
		t.Errorf("held-out block must not be reported as dropped:\n%s", out)
	}
}

func TestNewUnmarkedTextIsHeldOutAndAcceptRecordsIt(t *testing.T) {
	x := newT(t)
	wr(t, x.personalRoot+"/CLAUDE.md", "my note\n")
	x.fixAppend("<!-- acme:core -->", "my note\n<!-- acme:core -->")
	md := rd(t, x.fix+"/claude.md")
	wr(t, x.fix+"/claude.md", md+"\nstray unmarked line\n<!-- thing:start -->\n")
	r := x.syncPersonal()
	if r.Status != StatusNeedsReview {
		t.Fatalf("%v\n%s", r.Status, joined(r))
	}
	n := strings.Join(r.NeedsReview, "\n")
	if !strings.Contains(n, `"stray unmarked line"`) {
		t.Errorf("must name the first line: %s", n)
	}
	got := rd(t, x.personalRoot+"/CLAUDE.md")
	if !strings.Contains(got, "my note") || strings.Contains(got, "stray unmarked") || strings.Contains(got, "thing:start") || !strings.Contains(got, "acme:core") {
		t.Errorf("pre-existing text stays, new text held out, harness kept:\n%.300s", got)
	}
	path := x.writeConfig()
	res, err := Accept(x.env, path, "personal")
	if err != nil || res.Status != StatusOK {
		t.Fatalf("%v %v\n%s", res.Status, err, joined(res))
	}
	if !strings.Contains(joined(res), "accepted: instruction_file accepted_text += ") {
		t.Errorf("report:\n%s", joined(res))
	}
	x.cfg = x.reload(path)
	r = x.syncPersonal()
	if r.Status != StatusOK {
		t.Fatalf("after accept the text is known: %v\n%s", r.Status, joined(r))
	}
	if !strings.Contains(rd(t, x.personalRoot+"/CLAUDE.md"), "stray unmarked line") {
		t.Error("accepted text stays in the file")
	}
}

func TestStatusExitsOnPendingAndNeedsReviewUntilAccept(t *testing.T) {
	x := newT(t)
	x.fixAppend("<!-- gentle-ai:persona -->", "<!-- gentle-ai:newthing -->\nn\n<!-- /gentle-ai:newthing -->\n<!-- gentle-ai:persona -->")
	x.syncPersonal()
	sts, _ := Status(x.env, x.cfg, []string{"personal"})
	d := strings.Join(sts[0].Drift, "\n")
	if !strings.Contains(d, "pending: block gentle-ai:newthing was held out") || !strings.Contains(d, "last sync ended needs_review") {
		t.Errorf("drift=%s", d)
	}
	path := x.writeConfig()
	if _, err := Accept(x.env, path, "personal"); err != nil {
		t.Fatal(err)
	}
	cfg := x.reload(path)
	sts, _ = Status(x.env, cfg, []string{"personal"})
	if len(sts[0].Drift) != 0 || sts[0].LastSync.Status != StatusOK || len(sts[0].LastSync.NeedsReview) != 0 {
		t.Errorf("after accept: drift=%v last=%+v", sts[0].Drift, sts[0].LastSync)
	}
}

func TestStatusReportsNativeReviewNeedsReviewFromLastSync(t *testing.T) {
	x := newT(t)
	x.fixAppend("### Safety\n", "### Brand New Section\n\ntext\n\n### Safety\n")
	x.syncPersonal()
	sts, _ := Status(x.env, x.cfg, []string{"personal"})
	d := strings.Join(sts[0].Drift, "\n")
	if !strings.Contains(d, "last sync ended needs_review") || !strings.Contains(d, `"Brand New Section"`) {
		t.Errorf("drift=%s", d)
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
