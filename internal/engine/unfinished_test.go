package engine

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/gaexec"
)

const fixtureID = "20261203T190000Z" // the backup a sync takes with the fixture clock

func (x *tt) marked(profile, id string) bool {
	return backup.IsUnfinished(x.state, profile, id)
}

// seedMarked makes a backup of a run that did not finish.
func (x *tt) seedMarked(profile, id string) {
	x.t.Helper()
	x.seedBackups(profile, id)
	if err := backup.MarkUnfinished(x.state, profile, id); err != nil {
		x.t.Fatal(err)
	}
}

// The marker is in the backup before gentle-ai runs, and gone when the sync ends OK.
func TestTheBackupIsMarkedBeforeGentleAIRunsAndUnmarkedWhenTheSyncEndsOK(t *testing.T) {
	x := newT(t)
	sawMarker, calls := false, 0
	withRunner(t, func(ctx context.Context, o gaexec.Options) (gaexec.Result, error) {
		calls++
		sawMarker = x.marked("work", fixtureID)
		return gaexec.Exec(ctx, o)
	})
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	r := x.result(rep, "work")
	if r.Status != StatusOK || r.BackupID != fixtureID || calls != 1 {
		t.Fatalf("%v %q calls=%d\n%s", r.Status, r.BackupID, calls, joined(r))
	}
	if !sawMarker {
		t.Error("the backup must already be marked when gentle-ai runs")
	}
	if x.marked("work", fixtureID) {
		t.Error("an OK sync must remove the marker")
	}
}

func TestMarkerIsRemovedWhenTheSyncEndsWithNotices(t *testing.T) {
	x := newT(t)
	wr(t, x.fix+"/claude.md", rd(t, x.fix+"/claude.md")+"\n<!-- gentle-ai:newthing -->\nnew\n<!-- /gentle-ai:newthing -->\n")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"personal"}})
	r := x.result(rep, "personal")
	if r.Status != StatusOK || r.BackupID != fixtureID || len(r.Notices) == 0 {
		t.Fatalf("%v %q", r.Status, r.BackupID)
	}
	if x.marked("personal", fixtureID) {
		t.Error("an OK sync must remove the marker")
	}
}

func TestMarkerIsRemovedWhenTheSyncFailedAndTheRollbackCompleted(t *testing.T) {
	x := newT(t)
	x.set("FAKE_PARTIAL", "1")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusFailed || !strings.Contains(joined(r), "restored profile from backup") {
		t.Fatalf("%v\n%s", r.Status, joined(r))
	}
	if !exists(filepath.Join(x.state, "backups", "work", fixtureID, "manifest.json")) {
		t.Fatal("a failure keeps its backup")
	}
	if x.marked("work", fixtureID) {
		t.Error("the rollback completed: no marker")
	}
}

func TestMarkerStaysWhenTheRollbackFails(t *testing.T) {
	x := newT(t)
	withRunner(t, func(ctx context.Context, o gaexec.Options) (gaexec.Result, error) {
		// Leave a directory with content where a managed file was: restore cannot put the file back.
		if err := os.Remove(x.workRoot + "/CLAUDE.md"); err != nil {
			t.Fatal(err)
		}
		wr(t, x.workRoot+"/CLAUDE.md/inner.txt", "in the way")
		return gaexec.Result{}, errors.New("boom")
	})
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	out := joined(r)
	if r.Status != StatusFailed || !strings.Contains(out, "RESTORE INCOMPLETE") {
		t.Fatalf("%v\n%s", r.Status, out)
	}
	if !x.marked("work", fixtureID) {
		t.Error("the rollback did not complete: the marker must stay")
	}
	if !strings.Contains(out, "stays marked as from a run that did not finish") {
		t.Errorf("the report must say it:\n%s", out)
	}
	if got := x.lastSync("work"); got.Status != StatusFailed || got.BackupID != fixtureID {
		t.Errorf("%+v", got)
	}
}

func TestAnUnchangedSyncLeavesNoBackupAndNoMarker(t *testing.T) {
	x := newT(t)
	x.settle()
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if r := x.result(rep, "work"); r.BackupID != "" {
		t.Fatalf("backup must be removed: %q", r.BackupID)
	}
	for _, id := range x.ids("work") {
		if x.marked("work", id) {
			t.Errorf("%s is marked", id)
		}
	}
}

// snapshotTree reads every file under root (relative path -> content).
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		rel, _ := filepath.Rel(root, p)
		out[rel] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, before, after map[string]string) {
	t.Helper()
	if len(before) != len(after) {
		t.Errorf("files changed: %d before, %d after", len(before), len(after))
	}
	for k, v := range before {
		if got, ok := after[k]; !ok || got != v {
			t.Errorf("%s changed (present=%v)", k, ok)
		}
	}
}

// If the marker cannot be written the sync stops before gentle-ai runs.
func TestSyncStopsBeforeGentleAIWhenTheMarkerCannotBeWritten(t *testing.T) {
	x := newT(t)
	calls := 0
	withRunner(t, func(ctx context.Context, o gaexec.Options) (gaexec.Result, error) {
		calls++
		return gaexec.Exec(ctx, o)
	})
	before := snapshotTree(t, x.workRoot)
	var markedID string
	old := markUnfinished
	markUnfinished = func(_, _, id string) error { markedID = id; return errors.New("disk says no") }
	t.Cleanup(func() { markUnfinished = old })
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusFailed || r.Err == nil || !strings.Contains(r.Err.Error(), "backup") || calls != 0 {
		t.Fatalf("%v %v calls=%d", r.Status, r.Err, calls)
	}
	if len(x.ids("work")) != 0 {
		t.Errorf("the unusable backup must be removed: %v", x.ids("work"))
	}
	if markedID == "" {
		t.Fatal("the marker was never attempted")
	}
	if exists(filepath.Join(x.state, "backups", "work", markedID)) {
		t.Errorf("the backup directory %s must be gone", markedID)
	}
	sameTree(t, before, snapshotTree(t, x.workRoot))
}

// A marker that cannot be removed is a warning, and the backup stays protected.
func TestAMarkerThatCannotBeClearedIsAWarningAndStaysProtected(t *testing.T) {
	x := newT(t)
	x.withBackups("work", "{keep: 1}")
	old := clearUnfinished
	clearUnfinished = func(string, string, string) error { return errors.New("locked") }
	t.Cleanup(func() { clearUnfinished = old })
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusOK || !strings.Contains(joined(r), "warning: could not remove the unfinished marker") {
		t.Fatalf("%v\n%s", r.Status, joined(r))
	}
	if !x.marked("work", fixtureID) {
		t.Error("still marked")
	}
}

// The crash case: a marked backup is never auto-pruned, even with keep=1, and it does not count against keep.
func TestAutoPruneNeverDeletesAMarkedBackup(t *testing.T) {
	x := newT(t)
	x.withBackups("work", "{keep: 1}")
	x.seedBackups("work", oldIDs[0], oldIDs[2], oldIDs[3])
	x.seedMarked("work", oldIDs[1])
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusOK {
		t.Fatalf("%v\n%s", r.Status, joined(r))
	}
	if got := strings.Join(x.ids("work"), ","); got != oldIDs[1]+","+fixtureID {
		t.Errorf("ids=%s", got)
	}
	if !x.marked("work", oldIDs[1]) {
		t.Error("the marker must stay")
	}
	out := joined(r)
	if !strings.Contains(out, "removed 3 old backups (keeps 1)") || !strings.Contains(out, "kept "+oldIDs[1]+": from a run that did not finish") {
		t.Errorf("report:\n%s", out)
	}
}

func TestManualPlanLabelsMarkedBackupsAndAppliesTheNormalKeepRule(t *testing.T) {
	x := newT(t)
	x.seedMarked("personal", oldIDs[0])
	x.seedMarked("personal", oldIDs[3])
	x.seedBackups("personal", oldIDs[1], oldIDs[2])
	plan, err := PlanPrune(x.env, x.cfg, PruneOptions{Profiles: []string{"personal"}, Keep: 2})
	if err != nil {
		t.Fatal(err)
	}
	pr := plan.Profiles[0]
	if len(pr.Drop) != 2 || pr.Drop[0].ID != oldIDs[0] || !pr.Drop[0].Unfinished || pr.Drop[1].Unfinished {
		t.Fatalf("drop=%+v", pr.Drop)
	}
	if len(pr.Kept) != 2 || pr.Kept[1].ID != oldIDs[3] || !pr.Kept[1].Unfinished || pr.Kept[0].Unfinished {
		t.Fatalf("kept=%+v", pr.Kept)
	}
	out := ExecutePrune(x.env, plan)
	if out[0].Removed != 2 || strings.Join(x.ids("personal"), ",") != oldIDs[2]+","+oldIDs[3] {
		t.Errorf("%+v %v", out, x.ids("personal"))
	}
}

func TestStatusListsBackupsOfSyncsThatDidNotFinish(t *testing.T) {
	x := newT(t)
	x.seedBackups("personal", oldIDs[0])
	x.seedMarked("personal", oldIDs[1])
	sts, err := Status(x.env, x.cfg, []string{"personal", "work"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(sts[0].Unfinished, ","); got != oldIDs[1] {
		t.Errorf("unfinished=%q", got)
	}
	if len(sts[1].Unfinished) != 0 || len(sts[0].Backups) != 2 {
		t.Errorf("%+v", sts)
	}
}

// accept takes a backup too; it follows the same marker rule.
func TestAcceptMarksItsBackupBeforeChangingFilesAndClearsItWhenItEnds(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	path := x.writeConfig()
	before := map[string]bool{}
	for _, id := range x.ids("personal") {
		before[id] = true
	}
	res, err := Accept(x.env, path, "personal")
	if err != nil || res.BackupID == "" || before[res.BackupID] {
		t.Fatalf("%v %v %q", err, res.Status, res.BackupID)
	}
	if x.marked("personal", res.BackupID) {
		t.Error("an accept that ended OK must clear the marker")
	}
}

func TestAcceptBackupIsMarkedWhileTheRulesRun(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	path := x.writeConfig()
	seen := ""
	old := clearUnfinished
	clearUnfinished = func(state, profile, id string) error {
		if x.marked(profile, id) {
			seen = id // still marked right before it is cleared: it was marked all along
		}
		return old(state, profile, id)
	}
	t.Cleanup(func() { clearUnfinished = old })
	res, err := Accept(x.env, path, "personal")
	if err != nil || seen != res.BackupID {
		t.Fatalf("%v seen=%q backup=%q", err, seen, res.BackupID)
	}
}

func TestAcceptStopsBeforeChangingFilesWhenTheMarkerCannotBeWritten(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	path := x.writeConfig()
	settings := rd(t, x.personalRoot+"/settings.json")
	before := snapshotTree(t, x.personalRoot)
	var markedID string
	old := markUnfinished
	markUnfinished = func(_, _, id string) error { markedID = id; return errors.New("disk says no") }
	t.Cleanup(func() { markUnfinished = old })
	ids := len(x.ids("personal"))
	res, err := Accept(x.env, path, "personal")
	if err == nil || res.Status != StatusFailed || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("%v %v", res.Status, err)
	}
	if rd(t, x.personalRoot+"/settings.json") != settings || len(x.ids("personal")) != ids {
		t.Error("nothing may change and the unusable backup is removed")
	}
	if markedID == "" {
		t.Fatal("the marker was never attempted")
	}
	if exists(filepath.Join(x.state, "backups", "personal", markedID)) {
		t.Errorf("the backup directory %s must be gone", markedID)
	}
	sameTree(t, before, snapshotTree(t, x.personalRoot))
}

func TestAcceptFailedWithACompletedRestoreClearsTheMarker(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	path := x.writeConfig()
	wr(t, x.personalRoot+"/settings.json", "{broken")
	res, err := Accept(x.env, path, "personal")
	if err == nil || res.Status != StatusFailed || res.BackupID == "" {
		t.Fatalf("%v %v", res.Status, err)
	}
	if x.marked("personal", res.BackupID) {
		t.Error("the restore completed: no marker")
	}
}

func TestAcceptKeepsTheMarkerWhenTheRestoreFails(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	path := x.writeConfig()
	wr(t, x.personalRoot+"/settings.json", "{broken") // makes the rules fail
	old := restoreBackup
	restoreBackup = func(string, string, string, string, []string, bool) (backup.RestoreResult, error) {
		return backup.RestoreResult{}, errors.New("cannot restore")
	}
	t.Cleanup(func() { restoreBackup = old })
	res, err := Accept(x.env, path, "personal")
	if err == nil || res.Status != StatusFailed {
		t.Fatalf("%v %v", res.Status, err)
	}
	if !x.marked("personal", res.BackupID) {
		t.Error("the restore did not complete: the marker stays")
	}
	if !strings.Contains(joined(res), "stays marked as from a run that did not finish") {
		t.Errorf("report:\n%s", joined(res))
	}
}
