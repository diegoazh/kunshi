package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
)

// noticed reports whether a notice of kind names want in its subject or text.
func noticed(r ProfileResult, kind, want string) bool {
	for _, n := range r.Notices {
		if n.Kind == kind && (strings.Contains(n.Subject, want) || strings.Contains(n.Text, want)) {
			return true
		}
	}
	return false
}

// run syncs one profile and requires that it ends ok.
func (x *tt) run(name string) ProfileResult {
	x.t.Helper()
	rep, err := x.sync(SyncOptions{Profiles: []string{name}})
	if err != nil {
		x.t.Fatal(err)
	}
	r := x.result(rep, name)
	if r.Status != StatusOK || r.Err != nil {
		x.t.Fatalf("%s: %s %v\n%s", name, r.Status, r.Err, joined(r))
	}
	return r
}

const verificationModule = "gentle-ai/orchestrator/orchestrator-verification.md"

// The trigger seen with a newer gentle-ai: a new folder in the root that
// CLAUDE.md names by absolute path under HOME.
func TestSyncRewritesTemporaryHomePathsInAnExtraProfile(t *testing.T) {
	x := newT(t)
	x.set("FAKE_TEMPPATHS", "CLAUDE.md,"+verificationModule+",themes/dark.json")
	r := x.run("work")
	root := x.workRoot
	for _, rel := range []string{"CLAUDE.md", verificationModule, "themes/dark.json"} {
		got := rd(t, filepath.Join(root, rel))
		if strings.Contains(got, tempPrefix) {
			t.Errorf("%s still names the temporary HOME:\n%s", rel, got)
		}
		// The fake appends "/x.md" and "/other" itself, so those stay as written.
		for _, want := range []string{"link=" + filepath.Clean(root) + "/x.md", "home=" + x.home + "/other", "json=" + filepath.Join(x.home, ".claude.json")} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: lacks %q:\n%s", rel, want, got)
			}
		}
	}
	if noticed(r, agents.NoticeTempPath, "") {
		t.Errorf("notices=%v", r.Notices)
	}
	second := x.run("work")
	if second.BackupID != "" || !strings.Contains(joined(second), "no changes") {
		t.Errorf("a second sync must report no changes:\n%s", joined(second))
	}
}

func TestSyncTempPathInLinkedContentIsANotice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	x := newT(t)
	shared := filepath.Join(x.dir, "dotfiles", "skills")
	wr(t, shared+"/keep.md", "keep\n")
	removeAll(t, x.workRoot+"/skills")
	if err := os.Symlink(shared, x.workRoot+"/skills"); err != nil {
		t.Fatal(err)
	}
	x.set("FAKE_LEAKFILE", "skills/leaked.md")
	r := x.run("work")
	if !noticed(r, agents.NoticeTempPath, "leaked.md") {
		t.Errorf("notices=%v", r.Notices)
	}
	if !strings.Contains(rd(t, shared+"/leaked.md"), tempPrefix) {
		t.Error("linked content must not be written through the link")
	}
}

func TestSyncUnreadableNewFileIsANotice(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions that deny reading")
	}
	x := newT(t)
	x.set("FAKE_UNREADABLE", "themes/secret.json")
	r := x.run("work")
	if !noticed(r, agents.NoticeTempPath, "secret.json") {
		t.Errorf("notices=%v", r.Notices)
	}
}

func TestSyncUnknownOutsideFilesAreDroppedWithANotice(t *testing.T) {
	x := newT(t)
	x.set("FAKE_UNEXPECTED", ".brandnew/state.bin")
	x.set("FAKE_OUTSIDE", ".claude.json="+x.fix+"/mcp-work.json")
	wr(t, x.fix+"/mcp-work.json", `{"newKey":1,"mcpServers":{"context7":{"command":"npx"}}}`)
	r := x.run("work")
	if !noticed(r, agents.NoticeOutsideFile, ".brandnew/state.bin") || !noticed(r, agents.NoticeOutsideState, "newKey") {
		t.Errorf("notices=%v", r.Notices)
	}
	cj := rd(t, x.workRoot+"/.claude.json")
	if !strings.Contains(cj, "context7") || strings.Contains(cj, "newKey") {
		t.Errorf(".claude.json=%s", cj)
	}
}

func TestSyncKeepsBlocksAndTextTheConfigDoesNotMention(t *testing.T) {
	x := newT(t)
	wr(t, x.fix+"/claude.md", rd(t, x.fix+"/claude.md")+"\n<!-- gentle-ai:newthing -->\nnew rules\n<!-- /gentle-ai:newthing -->\n\nloose new line\n")
	r := x.run("personal")
	md := rd(t, x.personalRoot+"/CLAUDE.md")
	for _, want := range []string{"new rules", "loose new line", "core text"} {
		if !strings.Contains(md, want) {
			t.Errorf("CLAUDE.md lacks %q", want)
		}
	}
	if strings.Contains(md, "gentle-ai:persona") {
		t.Error("drop_blocks must keep working")
	}
	if !noticed(r, agents.NoticeBlock, "gentle-ai:newthing") || !noticed(r, agents.NoticeText, "loose new line") {
		t.Errorf("notices=%v", r.Notices)
	}
	second := x.run("personal")
	if second.BackupID != "" || noticed(second, agents.NoticeText, "") || !noticed(second, agents.NoticeBlock, "gentle-ai:newthing") {
		t.Errorf("second sync: %s %v", joined(second), second.Notices)
	}

	cfgPath := x.writeConfig()
	res, err := Accept(x.env, cfgPath, "personal")
	if err != nil || res.Status != StatusOK {
		t.Fatalf("accept: %v\n%s", err, joined(res))
	}
	x.useConfig(rd(t, cfgPath))
	ls := readLastSync(x.env, "personal")
	for _, n := range ls.Notices {
		if n.Kind == agents.NoticeBlock || n.Kind == agents.NoticeText {
			t.Errorf("accept must clear the notice: %+v", n)
		}
	}
	after := x.run("personal")
	if noticed(after, agents.NoticeBlock, "newthing") || rd(t, x.personalRoot+"/CLAUDE.md") != md {
		t.Errorf("accept keeps the block and stops the notice: %v", after.Notices)
	}
}

func TestNativeReviewReadsHeadingsMovedToModuleFiles(t *testing.T) {
	x := newT(t)
	block := rd(t, x.fix+"/claude.md")
	start := strings.Index(block, "## Lens selection")
	if start < 0 {
		start = strings.Index(block, "# Lens selection")
	}
	end := strings.Index(block, "<!-- /gentle-ai:orchestrator -->")
	if start < 0 || end < start {
		t.Fatal("fixture has no Lens selection section")
	}
	wr(t, x.fix+"/claude.md", block[:start]+block[end:])
	wr(t, x.fix+"/module.md", "# Module\n\n"+block[start:end])
	x.set("FAKE_MODULE", verificationModule+"="+x.fix+"/module.md")
	x.run("personal")
	if got := rd(t, x.nrTarget); got != rd(t, "testdata/native-review.installed.md") {
		t.Errorf("target not regenerated from the module file:\n%s", got)
	}
}

func TestNativeReviewKeepsTheTargetWithANotice(t *testing.T) {
	x := newT(t)
	wr(t, x.fix+"/claude.md", strings.ReplaceAll(rd(t, x.fix+"/claude.md"), "Capture and correction", "Capture and fixes"))
	r := x.run("personal")
	if rd(t, x.nrTarget) != "old native review\n" {
		t.Error("the user's file must stay")
	}
	if !noticed(r, agents.NoticeNativeReview, "Capture and correction") {
		t.Errorf("notices=%v", r.Notices)
	}
	sts, err := Status(x.env, x.cfg, []string{"personal"})
	if err != nil || len(sts[0].Drift) != 0 {
		t.Errorf("status must not need attention: %v %v", err, sts[0].Drift)
	}
}

// A future gentle-ai renames blocks, headings, files and folders at once.
func TestSyncSurvivesARenamedFutureRelease(t *testing.T) {
	x := newT(t)
	future := strings.NewReplacer(
		"gentle-ai:", "gentle-ai:v9-",
		"## ", "## New ",
	).Replace(rd(t, x.fix+"/claude.md"))
	wr(t, x.fix+"/claude.md", future)
	wr(t, x.fix+"/module.md", "# Renamed module\n")
	x.set("FAKE_MODULE", "gentle-next/modules/renamed.md="+x.fix+"/module.md")
	x.set("FAKE_UNEXPECTED", ".gentle-next/cache.db")
	x.set("FAKE_TEMPPATHS", "gentle-next/modules/paths.md")
	for _, name := range []string{"personal", "work"} {
		r := x.run(name)
		if len(r.Notices) == 0 {
			t.Errorf("%s: no notices", name)
		}
		x.run(name)
	}
	if !strings.Contains(rd(t, x.workRoot+"/CLAUDE.md"), "core text") {
		t.Error("the user's block was lost")
	}
}

func TestSyncRememberNewTopLevelEntries(t *testing.T) {
	x := newT(t)
	x.set("FAKE_NEWTOP", "snippets")
	x.set("FAKE_NEWTOP2", "projects")
	x.set("FAKE_LIST", "snippets,projects")
	r := x.run("work")
	if !noticed(r, agents.NoticeNewEntry, "snippets") || !noticed(r, agents.NoticeNotBackedUp, "projects") {
		t.Errorf("notices=%v", r.Notices)
	}
	x.set("FAKE_NEWTOP", "")
	x.set("FAKE_NEWTOP2", "")
	wr(t, x.workRoot+"/snippets", "before\n")
	wr(t, x.workRoot+"/projects", "before\n")
	x.set("FAKE_NEWTOP", "snippets")
	x.set("FAKE_NEWTOP2", "projects")
	second := x.run("work")
	m, err := backup.Load(x.state, "work", second.BackupID)
	if err != nil {
		t.Fatal(err)
	}
	has := func(name string) bool {
		_, ok, _ := m.Blob(x.state, filepath.Join(x.workRoot, name))
		return ok
	}
	if !has("snippets") || has("projects") {
		t.Errorf("snippets must be backed up and projects never: %v %v", has("snippets"), has("projects"))
	}
	// A failed run restores it.
	x.set("FAKE_PARTIAL", "1")
	wr(t, x.workRoot+"/snippets", "mine\n")
	x.set("FAKE_EARLY", "snippets")
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil || x.result(rep, "work").Status != StatusFailed {
		t.Fatalf("err=%v", err)
	}
	if rd(t, x.workRoot+"/snippets") != "mine\n" {
		t.Error("the remembered entry was not restored")
	}
}

func TestSyncFailedFirstRunLeavesAndNamesTheNewEntry(t *testing.T) {
	x := newT(t)
	x.set("FAKE_EARLY", "newstuff")
	x.set("FAKE_PARTIAL", "1")
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	r := x.result(rep, "work")
	if r.Status != StatusFailed || !exists(x.workRoot+"/newstuff") {
		t.Fatalf("r=%+v", r)
	}
	if !strings.Contains(strings.Join(r.Recovery, "\n"), "newstuff") || !strings.Contains(strings.Join(r.Recovery, "\n"), "restored profile from backup") {
		t.Errorf("recovery=%v", r.Recovery)
	}
	if exists(x.state + "/remembered/work") {
		t.Error("a failed run must not remember anything")
	}
}

func TestRollbackRemovesANewGentleAIFolder(t *testing.T) {
	x := newT(t)
	x.set("FAKE_EARLY", verificationModule)
	x.set("FAKE_PARTIAL", "1")
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil || x.result(rep, "work").Status != StatusFailed {
		t.Fatal(err)
	}
	if exists(x.workRoot + "/gentle-ai") {
		t.Error("rollback left the new folder behind")
	}
}

func TestRenameCarriesRememberedEntries(t *testing.T) {
	x := newT(t)
	x.set("FAKE_NEWTOP", "extensions")
	x.set("FAKE_LIST", "extensions")
	x.run("work")
	cfgPath := x.writeConfig()
	if _, err := RenameProfile(x.env, cfgPath, "work", "job"); err != nil {
		t.Fatal(err)
	}
	if !exists(x.state+"/remembered/job/entries.json") || exists(x.state+"/remembered/work") {
		t.Error("the remembered entries did not move")
	}
}

// gentle-ai 5.4.0 writes themes into the profile root.
func TestRollbackCoversTheThemesFolder(t *testing.T) {
	x := newT(t)
	x.set("FAKE_EARLY", "themes/gentleman.json")
	x.set("FAKE_PARTIAL", "1")
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil || x.result(rep, "work").Status != StatusFailed {
		t.Fatal(err)
	}
	if exists(x.workRoot + "/themes") {
		t.Error("rollback left the themes folder behind")
	}
	wr(t, x.workRoot+"/themes/gentleman.json", "mine")
	rep, _ = x.sync(SyncOptions{Profiles: []string{"work"}})
	if got := rd(t, x.workRoot+"/themes/gentleman.json"); got != "mine" {
		t.Errorf("a failed run must restore the theme: %q\n%s", got, joined(x.result(rep, "work")))
	}
}

func TestNoBlockPreferenceMeansNoBlockNotice(t *testing.T) {
	x := newT(t)
	x.cfg.Profiles[1].PostRules.InstructionFile = nil
	r := x.run("work")
	if noticed(r, agents.NoticeBlock, "") || noticed(r, agents.NoticeMissingBlock, "") {
		t.Errorf("notices=%v", r.Notices)
	}
}

// A root or HOME spelled uncleanly (on Windows: with "/") must not be written
// as spelled into files.
func TestSyncWritesCleanedPathsForAnUncleanRootAndHome(t *testing.T) {
	x := newT(t)
	root, home := filepath.Clean(x.workRoot), filepath.Clean(x.home)
	sep := string(filepath.Separator)
	x.cfg.Profiles[1].Root = x.home + sep + "." + sep + filepath.Base(root) + sep
	x.env.Home = x.home + sep + "." + sep
	x.set("FAKE_TEMPPATHS", "CLAUDE.md,"+verificationModule)
	x.run("work")
	for _, rel := range []string{"CLAUDE.md", verificationModule} {
		got := rd(t, filepath.Join(root, rel))
		for _, want := range []string{"link=" + root + "/x.md\n", "home=" + home + "/other\n", "json=" + filepath.Join(home, ".claude.json") + "\n"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: lacks %q:\n%s", rel, want, got)
			}
		}
	}
	if second := x.run("work"); second.BackupID != "" || !strings.Contains(joined(second), "no changes") {
		t.Errorf("a second sync must report no changes:\n%s", joined(second))
	}
}
