package engine

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/backup"
)

// When a sync leaves every managed file byte-identical to what it was before
// the run, the report says "unchanged" and the run's backup is deleted.
func TestSyncWithNothingChangedReportsUnchangedAndDeletesBackup(t *testing.T) {
	x := newT(t)
	x.fixAppend("<!-- /gentle-ai:engram-protocol -->", "skills at ~/.claude/skills\n<!-- /gentle-ai:engram-protocol -->")
	if _, err := x.sync(SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"personal", "work"} {
		ids, _ := backup.List(x.state, n)
		if len(ids) != 1 {
			t.Fatalf("%s: first sync must keep its backup, got %v", n, ids)
		}
	}
	rep, err := x.sync(SyncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"personal", "work"} {
		r := x.result(rep, n)
		out := joined(r)
		if r.Status != StatusOK {
			t.Fatalf("%s: %v\n%s", n, r.Status, out)
		}
		if !strings.Contains(out, "instruction_file: unchanged") || strings.Contains(out, "rewrote") || strings.Contains(out, "instruction_file: rewrote") {
			t.Errorf("%s: report must say unchanged:\n%s", n, out)
		}
		if !strings.Contains(out, "re-added 3 managed block(s), filtered") {
			t.Errorf("%s: report must mention the filtered blocks once:\n%s", n, out)
		}
		if strings.Count(out, "re-added") != 1 {
			t.Errorf("%s: mention once:\n%s", n, out)
		}
		if r.BackupID != "" || !strings.Contains(out, "no changes; backup removed") {
			t.Errorf("%s: BackupID=%q\n%s", n, r.BackupID, out)
		}
		ids, _ := backup.List(x.state, n)
		if len(ids) != 1 {
			t.Errorf("%s: the unchanged run's backup must be deleted, got %v", n, ids)
		}
		last := x.lastSync(n)
		if last.BackupID != "" {
			t.Errorf("%s: last-sync must not point at a deleted backup: %q", n, last.BackupID)
		}
	}
	if !strings.Contains(joined(x.result(rep, "work")), "rewrite_config_root_paths: unchanged") {
		t.Errorf("work:\n%s", joined(x.result(rep, "work")))
	}
}

func TestSyncKeepsBackupWhenAnythingChanged(t *testing.T) {
	x := newT(t)
	if _, err := x.sync(SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	wr(t, x.fix+"/claude.md", rd(t, x.fix+"/claude.md")+"\n<!-- gentle-ai:newthing -->\nnew\n<!-- /gentle-ai:newthing -->\n")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"personal"}})
	r := x.result(rep, "personal")
	if r.Status != StatusNeedsReview || r.BackupID == "" {
		t.Fatalf("needs_review must keep its backup: %v %q", r.Status, r.BackupID)
	}
	ids, _ := backup.List(x.state, "personal")
	if len(ids) != 2 {
		t.Errorf("backups=%v", ids)
	}
}

func TestSyncKeepsBackupWhenOnlySettingsChanged(t *testing.T) {
	x := newT(t)
	if _, err := x.sync(SyncOptions{Profiles: []string{"personal"}}); err != nil {
		t.Fatal(err)
	}
	wr(t, x.personalRoot+"/settings.json", oldSettings)
	rep, _ := x.sync(SyncOptions{Profiles: []string{"personal"}})
	r := x.result(rep, "personal")
	if r.BackupID == "" || !strings.Contains(joined(r), "output_style: set") {
		t.Fatalf("a changed settings.json must keep the backup: %q\n%s", r.BackupID, joined(r))
	}
}

func TestBackupRemove(t *testing.T) {
	x := newT(t)
	if _, err := x.sync(SyncOptions{Profiles: []string{"personal"}}); err != nil {
		t.Fatal(err)
	}
	ids, _ := backup.List(x.state, "personal")
	if err := backup.Remove(x.state, "personal", ids[0]); err != nil {
		t.Fatal(err)
	}
	if ids, _ := backup.List(x.state, "personal"); len(ids) != 0 {
		t.Errorf("ids=%v", ids)
	}
	if err := backup.Remove(x.state, "personal", "../x"); err == nil {
		t.Error("unsafe id must be rejected")
	}
}

func (x *tt) lastSync(name string) LastSync {
	x.t.Helper()
	var l LastSync
	if err := json.Unmarshal([]byte(rd(x.t, x.state+"/last-sync/"+name+".json")), &l); err != nil {
		x.t.Fatal(err)
	}
	return l
}
