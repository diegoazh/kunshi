package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// linkSetup turns the work profile's skills directory and instruction file
// into links to a shared "dotfiles" directory outside the profile root.
func (x *tt) linkSetup() (shared string) {
	x.t.Helper()
	shared = filepath.Join(x.dir, "dotfiles")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		x.t.Fatal(err)
	}
	must := func(err error) {
		x.t.Helper()
		if err != nil {
			x.t.Skipf("symlinks unavailable or failed: %v", err)
		}
	}
	must(os.Rename(x.workRoot+"/skills", shared+"/skills"))
	must(os.Symlink(shared+"/skills", x.workRoot+"/skills"))
	must(os.Rename(x.workRoot+"/CLAUDE.md", shared+"/CLAUDE.md"))
	must(os.Symlink(shared+"/CLAUDE.md", x.workRoot+"/CLAUDE.md"))
	must(os.Rename(x.workRoot+"/settings.json", shared+"/settings.json"))
	must(os.Symlink(shared+"/settings.json", x.workRoot+"/settings.json"))
	return shared
}

func isLink(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode()&os.ModeSymlink != 0
}

func TestSyncWithLinkedManagedPathsNeverAbortsKeepsLinksAndListsThem(t *testing.T) {
	x := newT(t)
	shared := x.linkSetup()
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	r := x.result(rep, "work")
	if r.Status == StatusFailed {
		t.Fatalf("a link must never abort the sync: %v\n%s", r.Err, joined(r))
	}
	for _, p := range []string{"skills", "CLAUDE.md", "settings.json"} {
		if !isLink(x.workRoot + "/" + p) {
			t.Errorf("%s was replaced: this tool never replaces a link with a regular file", p)
		}
	}
	out := joined(r)
	m, _ := backup.Load(x.state, "work", r.BackupID)
	copyDir := filepath.Join(x.state, "backups", "work", r.BackupID, "linked")
	for _, w := range []string{
		filepath.FromSlash("symlink " + x.workRoot + "/skills -> " + shared + "/skills"),
		filepath.FromSlash("symlink " + x.workRoot + "/CLAUDE.md -> " + shared + "/CLAUDE.md"),
		copyDir, "never restored automatically", "CHANGED",
		"CLAUDE.md is a symlink",
		"output_style: skipped",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("report lacks %q:\n%s", w, out)
		}
	}
	if strings.Contains(out, "instruction_file: rewrote") || strings.Contains(out, "output_style: set") {
		t.Errorf("post-rules must not write a linked file:\n%s", out)
	}
	if r.BackupID == "" || m == nil || len(m.Links) != 3 {
		t.Fatalf("backup=%q manifest=%+v", r.BackupID, m)
	}
	// The copy holds the content as it was before gentle-ai wrote through the link.
	var skillsCopy string
	for _, l := range m.Links {
		if l.Path == filepath.FromSlash(x.workRoot+"/skills") {
			skillsCopy = l.Copy
		}
	}
	if got := rd(t, copyDir+"/"+skillsCopy+"/skills/old/SKILL.md"); got != "old skill\n" {
		t.Errorf("copy: %q", got)
	}
	if !exists(shared + "/skills/gentle-skill/SKILL.md") {
		t.Error("the fake gentle-ai writes through the link, as the real one may")
	}
}

func TestUnchangedSyncKeepsItsBackupWhenLinkedContentChanged(t *testing.T) {
	x := newT(t)
	shared := x.linkSetup()
	x.fixAppend("<!-- /gentle-ai:engram-protocol -->", "skills at ~/.claude/skills\n<!-- /gentle-ai:engram-protocol -->")
	if _, err := x.sync(SyncOptions{Profiles: []string{"work"}}); err != nil {
		t.Fatal(err)
	}
	// Second sync: nothing in the root changes, linked content is unchanged too.
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.BackupID != "" || !strings.Contains(joined(r), "no changes; backup removed") {
		t.Fatalf("an unchanged sync removes its backup: %q\n%s", r.BackupID, joined(r))
	}
	if !strings.Contains(joined(r), "linked content unchanged") {
		t.Errorf("links are still listed:\n%s", joined(r))
	}
	// Third sync: gentle-ai's write through the link changes the linked content only.
	wr(t, shared+"/skills/gentle-skill/SKILL.md", "edited elsewhere\n")
	rep, _ = x.sync(SyncOptions{Profiles: []string{"work"}})
	r = x.result(rep, "work")
	if r.BackupID == "" || strings.Contains(joined(r), "backup removed") {
		t.Fatalf("a changed linked content must keep the backup: %q\n%s", r.BackupID, joined(r))
	}
	if !strings.Contains(joined(r), "CHANGED") {
		t.Errorf("report must say the linked content changed:\n%s", joined(r))
	}
	if x.lastSync("work").BackupID != r.BackupID {
		t.Error("last-sync must point at the kept backup")
	}
}

func TestRollbackLeavesLinkedContentAloneAndSaysSo(t *testing.T) {
	x := newT(t)
	shared := x.linkSetup()
	x.set("FAKE_PARTIAL", "1") // writes into the root (through the links), then fails
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusFailed {
		t.Fatalf("status %v\n%s", r.Status, joined(r))
	}
	out := joined(r)
	if !strings.Contains(out, "restored profile from backup") {
		t.Errorf("rollback line missing:\n%s", out)
	}
	for _, w := range []string{"never restored automatically", "CHANGED", "rollback and restore leave it as it is", filepath.Join(x.state, "backups", "work", r.BackupID, "linked")} {
		if !strings.Contains(out, w) {
			t.Errorf("rollback report lacks %q:\n%s", w, out)
		}
	}
	for _, p := range []string{"skills", "CLAUDE.md", "settings.json"} {
		if !isLink(x.workRoot + "/" + p) {
			t.Errorf("%s: the link must still be a link after rollback", p)
		}
	}
	if !exists(shared + "/skills/gentle-skill/new.md") {
		t.Error("linked content written through the link must be left as it is, not deleted by the prune")
	}
	if strings.Contains(strings.ToLower(out), "linked content was restored") {
		t.Errorf("must never claim linked content was restored:\n%s", out)
	}
}

func TestRestoreCommandListsLinksAndNeverTouchesLinkedContent(t *testing.T) {
	x := newT(t)
	shared := x.linkSetup()
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.BackupID == "" {
		t.Fatal("no backup")
	}
	before := rd(t, shared+"/skills/gentle-skill/SKILL.md")
	res, err := Restore(x.env, x.cfg, "work", r.BackupID)
	if err != nil {
		t.Fatal(err)
	}
	if res.LinksKept != 3 || !strings.Contains(strings.Join(res.Notes, "\n"), "never restored automatically") {
		t.Errorf("res=%+v", res)
	}
	if rd(t, shared+"/skills/gentle-skill/SKILL.md") != before {
		t.Error("restore changed linked content")
	}
}

func TestPostRulesWriteThroughNothingWhenOnlyTheInstructionFileIsLinked(t *testing.T) {
	x := newT(t)
	shared := filepath.Join(x.dir, "dotfiles")
	wr(t, shared+"/CLAUDE.md", "mine\n")
	if err := os.Remove(x.workRoot + "/CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared+"/CLAUDE.md", x.workRoot+"/CLAUDE.md"); err != nil {
		t.Skip(err)
	}
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status == StatusFailed {
		t.Fatalf("%v\n%s", r.Err, joined(r))
	}
	if !isLink(x.workRoot + "/CLAUDE.md") {
		t.Error("link replaced")
	}
	if len(r.NeedsReview) != 0 {
		t.Errorf("a skipped linked file must not invent review items: %v", r.NeedsReview)
	}
	if !strings.Contains(joined(r), filepath.FromSlash("CLAUDE.md is a symlink to "+shared+"/CLAUDE.md: post-rules not applied")) {
		t.Errorf("skip must be reported:\n%s", joined(r))
	}
}

func TestDryRunReportsTheSkippedLink(t *testing.T) {
	x := newT(t)
	x.linkSetup()
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}, DryRun: true})
	r := x.result(rep, "work")
	if r.Status == StatusFailed || !strings.Contains(joined(r), "post-rules not applied") {
		t.Errorf("%v\n%s", r.Err, joined(r))
	}
}

func TestAProfileRootThatIsASymlinkIsStillRefused(t *testing.T) {
	x := newT(t)
	real := filepath.Join(x.dir, "real-root")
	if err := os.Rename(x.workRoot, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, x.workRoot); err != nil {
		t.Skip(err)
	}
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if r := x.result(rep, "work"); r.Status != StatusFailed || !strings.Contains(r.Err.Error(), "is a symlink") {
		t.Errorf("%v %v", r.Status, r.Err)
	}
}

// Diagnosed (not changed): an instruction file that does not exist is a
// failure, in a dry run too. gentle-ai's --dry-run writes nothing, so a
// profile that was never synced has no instruction file for the rules to read.
func TestDryRunOfANeverSyncedProfileFailsReadingTheMissingInstructionFile(t *testing.T) {
	x := newT(t)
	removeAll(t, x.workRoot+"/CLAUDE.md")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}, DryRun: true})
	r := x.result(rep, "work")
	if r.Status != StatusFailed || r.Err == nil || !strings.Contains(r.Err.Error(), "CLAUDE.md: open") {
		t.Errorf("%v %v", r.Status, r.Err)
	}
}

func TestABrokenInstructionFileLinkIsReportedNotFatal(t *testing.T) {
	x := newT(t)
	removeAll(t, x.workRoot+"/CLAUDE.md")
	if err := os.Symlink(filepath.Join(x.dir, "gone.md"), x.workRoot+"/CLAUDE.md"); err != nil {
		t.Skip(err)
	}
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}, DryRun: true})
	r := x.result(rep, "work")
	if r.Status == StatusFailed || !strings.Contains(joined(r), "CLAUDE.md is a symlink to") {
		t.Errorf("%v %v\n%s", r.Status, r.Err, joined(r))
	}
}

// Stock gentle-ai 5.3.0 refuses to read a symlinked instruction file, for
// Claude Code (CLAUDE.md), Codex and OpenCode (AGENTS.md), and fails the run;
// the profile is rolled back. The report must say why and what to do about it.
func TestAFailedRunOnALinkedInstructionFileExplainsTheUpstreamRefusal(t *testing.T) {
	cases := []struct {
		name, profile, file string
		root                func(m *multi) string
	}{
		{"codex", "cx-work", "AGENTS.md", func(m *multi) string { return m.cxWork }},
		{"opencode", "oc-link", "AGENTS.md", func(m *multi) string { return m.ocLink }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newMulti(t)
			testutil.NeedSymlinks(t)
			root := tc.root(m)
			shared := filepath.Join(m.dir, "dotfiles-"+tc.profile)
			wr(t, shared+"/"+tc.file, "mine\n")
			removeAll(t, root+"/"+tc.file)
			if err := os.Symlink(shared+"/"+tc.file, root+"/"+tc.file); err != nil {
				t.Fatal(err)
			}
			m.set("FAKE_REFUSE_LINK", "1")
			r := m.one(tc.profile)
			out := joined(r)
			if r.Status != StatusFailed {
				t.Fatalf("status %v\n%s", r.Status, out)
			}
			for _, w := range []string{filepath.FromSlash(tc.file + " is a symlink to " + shared + "/" + tc.file), "refuses to read a symlinked instruction file", "replace the link with a regular file"} {
				if !strings.Contains(out, w) {
					t.Errorf("the report must mention %q:\n%s", w, out)
				}
			}
			if !isLink(root + "/" + tc.file) {
				t.Error("the link must be put back, never replaced")
			}
		})
	}
}

func TestAFailedRunOnARegularInstructionFileHasNoLinkAdvice(t *testing.T) {
	m := newMulti(t)
	m.set("FAKE_PARTIAL", "1")
	r := m.one("cx-work")
	if r.Status != StatusFailed || strings.Contains(joined(r), "symlinked instruction file") {
		t.Errorf("%v\n%s", r.Status, joined(r))
	}
}

func TestAFailedClaudeRunOnALinkedInstructionFileExplainsTheUpstreamRefusal(t *testing.T) {
	x := newT(t)
	testutil.NeedSymlinks(t)
	shared := filepath.Join(x.dir, "dotfiles")
	wr(t, shared+"/CLAUDE.md", "mine\n")
	removeAll(t, x.workRoot+"/CLAUDE.md")
	if err := os.Symlink(shared+"/CLAUDE.md", x.workRoot+"/CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
	x.set("FAKE_REFUSE_LINK", "1")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	out := joined(r)
	if r.Status != StatusFailed || !strings.Contains(out, filepath.FromSlash("CLAUDE.md is a symlink to "+shared+"/CLAUDE.md")) || !strings.Contains(out, "refuses to read a symlinked instruction file") || !strings.Contains(out, "replace the link with a regular file") {
		t.Errorf("%v\n%s", r.Status, out)
	}
	if !isLink(x.workRoot + "/CLAUDE.md") {
		t.Error("the link must be put back, never replaced")
	}
}

// Other managed files are refused through a link too (observed with gentle-ai
// 5.3.0 for settings.json): the report names each linked file, not only the
// instruction file, and says what to do. A linked directory (skills/) is fine
// and gets no advice.
func TestAFailedRunOnALinkedSettingsFileExplainsTheUpstreamRefusal(t *testing.T) {
	x := newT(t)
	testutil.NeedSymlinks(t)
	shared := filepath.Join(x.dir, "dotfiles")
	wr(t, shared+"/settings.json", oldSettings)
	wr(t, shared+"/skills/mine/SKILL.md", "mine\n")
	removeAll(t, x.workRoot+"/settings.json")
	removeAll(t, x.workRoot+"/skills")
	if err := os.Symlink(shared+"/settings.json", x.workRoot+"/settings.json"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared+"/skills", x.workRoot+"/skills"); err != nil {
		t.Fatal(err)
	}
	x.set("FAKE_REFUSE_LINK_FILES", "settings.json")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	out := joined(r)
	for _, w := range []string{filepath.FromSlash("settings.json is a symlink to " + shared + "/settings.json"), "may also refuse to read other managed files through a link", "5.3.0", "replace the link with a regular file"} {
		if r.Status != StatusFailed || !strings.Contains(out, w) {
			t.Errorf("status %v: the report must mention %q:\n%s", r.Status, w, out)
		}
	}
	if strings.Contains(out, "symlinked instruction file") {
		t.Errorf("the instruction file is a regular file here:\n%s", out)
	}
	if strings.Contains(out, "skills is a symlink") {
		t.Errorf("a linked directory is not the cause and gets no advice:\n%s", out)
	}
	if !isLink(x.workRoot+"/settings.json") || !isLink(x.workRoot+"/skills") {
		t.Error("links are put back, never replaced")
	}
}

func TestAFailedRunWithNoLinkedFileHasNoLinkAdviceForSettings(t *testing.T) {
	x := newT(t)
	x.set("FAKE_PARTIAL", "1")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if out := joined(x.result(rep, "work")); strings.Contains(out, "refuses to read") {
		t.Errorf("no link, no advice:\n%s", out)
	}
}

func linkedHints(t *testing.T, x *tt, profile string) []string {
	t.Helper()
	p, err := findProfile(x.cfg, profile)
	if err != nil {
		t.Fatal(err)
	}
	return linkedFileHints(x.env.pathsOf(p))
}

// The instruction file is explained once, by its own hint, not again as "another
// managed file".
func TestALinkedInstructionFileIsExplainedOnce(t *testing.T) {
	x := newT(t)
	testutil.NeedSymlinks(t)
	shared := filepath.Join(x.dir, "dotfiles")
	wr(t, shared+"/CLAUDE.md", "mine\n")
	removeAll(t, x.workRoot+"/CLAUDE.md")
	if err := os.Symlink(shared+"/CLAUDE.md", x.workRoot+"/CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
	hints := linkedHints(t, x, "work")
	if len(hints) != 1 || !strings.Contains(hints[0], "symlinked instruction file") {
		t.Errorf("one hint, the instruction file's own: %q", hints)
	}
}

// A linked file that is not in the profile root (the state file of the default
// profile lives next to it) is not named: only files of the root are.
func TestALinkedManagedFileOutsideTheRootGetsNoHint(t *testing.T) {
	x := newT(t)
	testutil.NeedSymlinks(t)
	shared := filepath.Join(x.dir, "dotfiles")
	wr(t, shared+"/state.json", "{}")
	outside := x.home + "/.claude.json"
	removeAll(t, outside)
	if err := os.Symlink(shared+"/state.json", outside); err != nil {
		t.Fatal(err)
	}
	p, _ := findProfile(x.cfg, "personal")
	pa := x.env.pathsOf(p)
	var seen bool
	for _, tg := range pa.targets() {
		if tg.Path == outside {
			seen = true
		}
	}
	if !seen {
		t.Skip("this driver does not manage a file outside the root")
	}
	if hints := linkedHints(t, x, "personal"); len(hints) != 0 {
		t.Errorf("a file outside the root gets no hint: %q", hints)
	}
}
