package engine

import (
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
)

func (x *tt) syncPersonal() ProfileResult {
	x.t.Helper()
	rep, err := x.sync(SyncOptions{Profiles: []string{"personal"}})
	if err != nil {
		x.t.Fatal(err)
	}
	return x.result(rep, "personal")
}

func (x *tt) reload(path string) *config.Config {
	x.t.Helper()
	c, err := config.Load(path, x.home)
	if err != nil {
		x.t.Fatal(err)
	}
	return c
}

func TestAcceptUnknownClaudeMDBlockRecordsKeepAndStopsTheNotice(t *testing.T) {
	x := newT(t)
	wr(t, x.fix+"/claude.md", rd(t, x.fix+"/claude.md")+"\n<!-- gentle-ai:newthing -->\nnew\n<!-- /gentle-ai:newthing -->\n")
	if r := x.syncPersonal(); !noticed(r, agents.NoticeBlock, "gentle-ai:newthing") {
		t.Fatalf("setup: %v", r.Notices)
	}
	path := x.writeConfig()
	res, err := Accept(x.env, path, "personal")
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusOK || len(res.Notices) != 0 {
		t.Fatalf("res=%v\n%s", res.Status, joined(res))
	}
	if got := x.reload(path).Profiles[0].PostRules.InstructionFile.KeepBlocks; got[len(got)-1] != "gentle-ai:newthing" {
		t.Errorf("keep_blocks=%v", got)
	}
	md := rd(t, x.personalRoot+"/CLAUDE.md")
	if !strings.Contains(md, "gentle-ai:newthing") || strings.Contains(md, "gentle-ai:persona") {
		t.Error("post-rules must have been rerun on the reviewed file")
	}
	if !strings.Contains(joined(res), `accepted: instruction_file keep_blocks += gentle-ai:newthing`) {
		t.Errorf("report:\n%s", joined(res))
	}
}

func TestAcceptNewUpstreamHeadingUsesStoredSnapshotAfterCLAUDEMDWasFiltered(t *testing.T) {
	x := newT(t)
	wr(t, x.fix+"/claude.md", strings.Replace(rd(t, x.fix+"/claude.md"), "### Safety\n", "### Brand New Section\n\ntext\n\n### Safety\n", 1))
	if r := x.syncPersonal(); !noticed(r, agents.NoticeHeading, "Brand New Section") {
		t.Fatalf("setup: %v", r.Notices)
	}
	if strings.Contains(rd(t, x.personalRoot+"/CLAUDE.md"), "gentle-ai:orchestrator") {
		t.Fatal("setup: CLAUDE.md should already be filtered, so accept needs the stored snapshot")
	}
	path := x.writeConfig()
	res, err := Accept(x.env, path, "personal")
	if err != nil || res.Status != StatusOK {
		t.Fatalf("res=%v err=%v\n%s", res.Status, err, joined(res))
	}
	ign := x.nativeView(path).Ignored
	if ign[len(ign)-1] != "Brand New Section" {
		t.Errorf("ignored=%v", ign)
	}
	if rd(t, x.nrTarget) != rd(t, "testdata/native-review.installed.md") {
		t.Error("native-review.md must be regenerated after accept")
	}
}

func TestAcceptChangedAdaptedSectionRecordsNewHash(t *testing.T) {
	x := newT(t)
	wr(t, x.fix+"/claude.md", strings.Replace(rd(t, x.fix+"/claude.md"), "Pick lenses by consequence, never by file count.", "Pick lenses by consequence, never by file count. NEW.", 1))
	if r := x.syncPersonal(); !noticed(r, agents.NoticeSection, "Lens selection") {
		t.Fatalf("setup: %+v", r)
	}
	path := x.writeConfig()
	oldView := x.nativeView(path)
	res, err := Accept(x.env, path, "personal")
	if err != nil || res.Status != StatusOK {
		t.Fatalf("res=%v err=%v\n%s", res.Status, err, joined(res))
	}
	newCfg := x.reload(path)
	changed := 0
	for heading, hash := range x.nativeView(path).Adapted {
		if hash != oldView.Adapted[heading] {
			changed++
			if heading != "Lens selection" {
				t.Errorf("unexpected change of %s", heading)
			}
		}
	}
	if changed != 1 || !strings.Contains(joined(res), `accepted: native_review adapted "Lens selection"`) {
		t.Errorf("changed=%d\n%s", changed, joined(res))
	}
	x.cfg = newCfg
	if r := x.syncPersonal(); r.Status != StatusOK || len(r.Notices) != 0 {
		t.Errorf("after accept the next sync is clean: %v\n%s", r.Status, joined(r))
	}
}

func TestAcceptWithNothingPendingStillReappliesRules(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	path := x.writeConfig()
	res, err := Accept(x.env, path, "personal")
	if err != nil || res.Status != StatusOK || !strings.Contains(joined(res), "nothing to accept") {
		t.Fatalf("res=%v err=%v\n%s", res.Status, err, joined(res))
	}
}

func TestAcceptErrors(t *testing.T) {
	x := newT(t)
	path := x.writeConfig()
	if _, err := Accept(x.env, path, "nope"); err == nil {
		t.Error("unknown profile")
	}
	if _, err := Accept(x.env, x.dir+"/missing.yaml", "personal"); err == nil {
		t.Error("missing config")
	}
	// A template that does not fit keeps the user's file: accept says so.
	x.syncPersonal()
	wr(t, x.dir+"/templates/native-review.md", "<!-- upstream:Nope -->\n")
	if res, err := Accept(x.env, path, "personal"); err != nil || !noticed(res, agents.NoticeNativeReview, "Nope") {
		t.Errorf("res=%v err=%v", res.Notices, err)
	}
	// A template that cannot be read is an error.
	removeAll(t, x.dir+"/templates/native-review.md")
	if _, err := Accept(x.env, path, "personal"); err == nil || !strings.Contains(err.Error(), "template") {
		t.Errorf("err=%v", err)
	}
	// work has no native_review: accept just reapplies claude_md.
	if res, err := Accept(x.env, path, "work"); err == nil || !strings.Contains(joined(res), "") {
		t.Logf("work: %v %v", res.Status, err)
	}
}

func TestAcceptRestoresWhenRerunFails(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	path := x.writeConfig()
	wr(t, x.personalRoot+"/settings.json", "{broken")
	res, err := Accept(x.env, path, "personal")
	if err == nil || res.Status != StatusFailed {
		t.Fatalf("res=%v err=%v", res.Status, err)
	}
	if rd(t, x.personalRoot+"/settings.json") != "{broken" || !strings.Contains(joined(res), "restored") {
		t.Errorf("must restore the pre-accept state:\n%s", joined(res))
	}
}

func TestAcceptLeavesBlockMovedToKeepBlocksAlone(t *testing.T) {
	x := newT(t)
	wr(t, x.fix+"/claude.md", rd(t, x.fix+"/claude.md")+"\n<!-- gentle-ai:newthing -->\nnew\n<!-- /gentle-ai:newthing -->\n")
	x.syncPersonal()
	x.useConfig(strings.Replace(x.yamlText, "gentle-ai:remote-authorization]", "gentle-ai:remote-authorization, gentle-ai:newthing]", 1))
	path := x.writeConfig()
	if _, err := Accept(x.env, path, "personal"); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, b := range x.reload(path).Profiles[0].PostRules.InstructionFile.KeepBlocks {
		if b == "gentle-ai:newthing" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("a block already in keep_blocks must not be added again: %d", n)
	}
}
