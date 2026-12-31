package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
)

// remembered makes "extensions" a remembered entry of the work profile.
func (x *tt) remembered() {
	x.t.Helper()
	x.set("FAKE_MODULE", "extensions/a.md="+x.fix+"/claude.md")
	x.set("FAKE_LIST", "extensions/a.md")
	x.run("work")
	x.set("FAKE_MODULE", "")
	x.set("FAKE_LIST", "")
	if got := rememberedNames(x.env, "work"); !slices.Equal(got, []string{"extensions"}) {
		x.t.Fatalf("remembered=%v", got)
	}
}

func TestANewEntryGentleAIDoesNotListIsNeverTaken(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"not listed":     {"FAKE_LIST": "skills/gentle-skill/SKILL.md"},
		"no list":        {},
		"unknown format": {"FAKE_LIST": "snippets", "FAKE_LIST_HEADER": "Files touched:"},
	} {
		x := newT(t)
		x.set("FAKE_NEWTOP", "snippets")
		for k, v := range env {
			x.set(k, v)
		}
		r := x.run("work")
		if !noticed(r, agents.NoticeNotBackedUp, "snippets") || len(rememberedNames(x.env, "work")) != 0 {
			t.Errorf("%s: notices=%v", name, r.Notices)
		}
		x.set("FAKE_PARTIAL", "1")
		if _, err := x.sync(SyncOptions{Profiles: []string{"work"}}); err != nil {
			t.Fatal(err)
		}
		if !exists(x.workRoot + "/snippets") {
			t.Errorf("%s: it must never be deleted", name)
		}
	}
}

func TestRollbackAndRestoreNeverDeleteInARememberedEntry(t *testing.T) {
	x := newT(t)
	x.remembered()
	entry := x.workRoot + "/extensions"
	before := rd(t, entry+"/a.md")
	x.set("FAKE_EARLY", "extensions/new.md")
	x.set("FAKE_PARTIAL", "1")
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if err != nil || r.Status != StatusFailed {
		t.Fatalf("err=%v %s", err, joined(r))
	}
	recovery := strings.Join(r.Recovery, "\n")
	if !exists(entry+"/new.md") || !strings.Contains(recovery, filepath.Join(entry, "new.md")) {
		t.Errorf("the new file is left and named:\n%s", recovery)
	}
	wr(t, entry+"/a.md", "changed\n")
	res, err := backup.Restore(x.state, "work", r.BackupID, x.workRoot, x.env.pathsOf(x.cfg.Profiles[1]).allowed(), false)
	if err != nil || rd(t, entry+"/a.md") != before || !exists(entry+"/new.md") {
		t.Errorf("restore puts back the backed-up file only: err=%v %v", err, res.Notes)
	}
}

func TestADatabaseThatAppearsInARememberedEntryIsLeftAlone(t *testing.T) {
	x := newT(t)
	x.remembered()
	entry := x.workRoot + "/extensions"
	wr(t, entry+"/state_9.sqlite-wal", "live")
	r := x.run("work")
	if !noticed(r, agents.NoticeNotBackedUp, "extensions") {
		t.Errorf("notices=%v", r.Notices)
	}
	x.set("FAKE_PARTIAL", "1")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if x.result(rep, "work").Status != StatusFailed || rd(t, entry+"/state_9.sqlite-wal") != "live" {
		t.Errorf("%s", joined(x.result(rep, "work")))
	}
}

func TestAnUnreadableFileInARememberedEntryDoesNotFailTheSync(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions that deny reading")
	}
	x := newT(t)
	x.remembered()
	p := x.workRoot + "/extensions/a.md"
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
	for range 2 {
		if r := x.run("work"); !noticed(r, agents.NoticeNotBackedUp, "extensions") {
			t.Errorf("notices=%v", r.Notices)
		}
	}
}

func TestARememberedEntryThatIsAlsoManagedStaysManaged(t *testing.T) {
	x := newT(t)
	wr(t, x.workRoot+"/themes/a", "1")
	wr(t, rememberedPath(x.env, "work"), `["themes","skills"]`)
	pa := x.env.pathsOf(x.cfg.Profiles[1])
	n := 0
	for _, target := range pa.targets() {
		if b := filepath.Base(target.Path); b == "themes" || b == "skills" {
			n++
			if target.Keep {
				t.Errorf("managed pruning must stay: %+v", target)
			}
		}
	}
	if n != 2 {
		t.Errorf("themes and skills once each, got %d", n)
	}
}

func TestAFileThatIsNotTextIsNotRewritten(t *testing.T) {
	x := newT(t)
	x.set("FAKE_TEMPPATHS", "themes/nul.bin,themes/latin1.txt")
	wr(t, x.workRoot+"/themes/nul.bin", "a\x00b\n")
	wr(t, x.workRoot+"/themes/latin1.txt", "caf\xe9\n")
	r := x.run("work")
	for rel, start := range map[string]string{"nul.bin": "a\x00b\n", "latin1.txt": "caf\xe9\n"} {
		got := rd(t, x.workRoot+"/themes/"+rel)
		if !strings.HasPrefix(got, start) || !strings.Contains(got, tempPrefix) {
			t.Errorf("%s was rewritten: %q", rel, got)
		}
		n := 0
		for _, notice := range r.Notices {
			if strings.Contains(notice.Text, rel) {
				n++
				if !strings.Contains(notice.Text, "not text") {
					t.Errorf("notice: %s", notice.Text)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s: %d notices: %v", rel, n, r.Notices)
		}
	}
}

func TestARewrittenFileKeepsItsMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes")
	}
	x := newT(t)
	x.set("FAKE_TEMPPATHS", "themes/run.sh,themes/private.md")
	for rel, mode := range map[string]os.FileMode{"run.sh": 0o755, "private.md": 0o600} {
		p := x.workRoot + "/themes/" + rel
		wr(t, p, "")
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	x.run("work")
	for rel, mode := range map[string]os.FileMode{"run.sh": 0o755, "private.md": 0o600} {
		st, err := os.Stat(x.workRoot + "/themes/" + rel)
		if err != nil || st.Mode().Perm() != mode || strings.Contains(rd(t, x.workRoot+"/themes/"+rel), tempPrefix) {
			t.Errorf("%s: %v %v", rel, st.Mode(), err)
		}
	}
}

func TestAnEntryLeftByAFailedFirstRunIsRememberedOnceListed(t *testing.T) {
	x := newT(t)
	wr(t, x.workRoot+"/extensions/a.md", "left behind")
	wr(t, x.workRoot+"/theirs/a.md", "another program's")
	x.set("FAKE_LIST", "extensions/a.md,skills/gentle-skill/SKILL.md")
	r := x.run("work")
	if got := rememberedNames(x.env, "work"); !slices.Equal(got, []string{"extensions"}) || !noticed(r, agents.NoticeNewEntry, "extensions") {
		t.Errorf("remembered=%v notices=%v", got, r.Notices)
	}
	if noticed(r, agents.NoticeNotBackedUp, "theirs") {
		t.Errorf("an entry that was already there and is not listed gets no notice: %v", r.Notices)
	}
	if again := x.run("work"); noticed(again, agents.NoticeNewEntry, "extensions") {
		t.Errorf("said once: %v", again.Notices)
	}
}

func TestAFolderThatBecomesALinkDuringAFailedRunIsNotWrittenThrough(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	x := newT(t)
	x.remembered()
	entry, mine := x.workRoot+"/extensions", x.workRoot+"/mine"
	wr(t, mine+"/a.md", "mine")
	x.set("FAKE_SWAP", "extensions=mine")
	x.set("FAKE_PARTIAL", "1")
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if err != nil || r.Status != StatusFailed || rd(t, mine+"/a.md") != "mine" {
		t.Errorf("err=%v mine=%q\n%s", err, rd(t, mine+"/a.md"), joined(r))
	}
	if !strings.Contains(strings.Join(r.Recovery, "\n"), filepath.Clean(entry)+" is a link") {
		t.Errorf("recovery=%v", r.Recovery)
	}
}
