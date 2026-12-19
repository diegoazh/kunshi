package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/backup"
)

// oldIDs are backup IDs older than the fixture clock (2026-12-03T19:00:00Z),
// oldest first.
var oldIDs = []string{"20261101T100000Z", "20261102T100000Z", "20261103T100000Z", "20261104T100000Z"}

// seedBackups makes plain backup directories for a profile; each holds a
// manifest.json of len(id) bytes so its size is known exactly.
func (x *tt) seedBackups(profile string, ids ...string) {
	x.t.Helper()
	for _, id := range ids {
		wr(x.t, filepath.Join(x.state, "backups", profile, id, "manifest.json"), id)
	}
}

// withBackups adds a backups block to a profile of the fixture configuration.
func (x *tt) withBackups(profile, block string) {
	x.t.Helper()
	root := map[string]string{"personal": x.personalRoot, "work": x.workRoot}[profile]
	text := x.yamlFor(true)
	line := "    root: " + root + "\n"
	if !strings.Contains(text, line) {
		x.t.Fatalf("no %q in config", line)
	}
	x.useConfig(strings.Replace(text, line, line+"    backups: "+block+"\n", 1))
}

func (x *tt) ids(profile string) []string {
	x.t.Helper()
	ids, err := backup.List(x.state, profile)
	if err != nil {
		x.t.Fatal(err)
	}
	return ids
}

func TestSyncPrunesOldBackupsAfterAnOKSync(t *testing.T) {
	x := newT(t)
	x.withBackups("work", "{keep: 2}")
	x.seedBackups("work", oldIDs...)
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	r := x.result(rep, "work")
	if r.Status != StatusOK || r.BackupID != "20261203T190000Z" {
		t.Fatalf("%v %q\n%s", r.Status, r.BackupID, joined(r))
	}
	if !strings.Contains(joined(r), "removed 3 old backups (keeps 2)") {
		t.Errorf("no report line:\n%s", joined(r))
	}
	if got, want := x.ids("work"), []string{"20261104T100000Z", "20261203T190000Z"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ids=%v want %v", got, want)
	}
}

func TestSyncPruneReportSaysOldBackupInTheSingular(t *testing.T) {
	x := newT(t)
	x.withBackups("work", "{keep: 3}")
	x.seedBackups("work", oldIDs[:3]...)
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if out := joined(x.result(rep, "work")); !strings.Contains(out, "removed 1 old backup (keeps 3)") {
		t.Errorf("%s", out)
	}
}

func TestSyncSaysNothingWhenThereIsNothingToPrune(t *testing.T) {
	x := newT(t)
	x.seedBackups("work", oldIDs[0])
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusOK || strings.Contains(joined(r), "old backup") {
		t.Errorf("%v\n%s", r.Status, joined(r))
	}
	if len(x.ids("work")) != 2 {
		t.Errorf("ids=%v", x.ids("work"))
	}
}

func TestSyncDoesNotPruneWhenAutoPruneIsOff(t *testing.T) {
	x := newT(t)
	x.withBackups("work", "{auto_prune: false, keep: 1}")
	x.seedBackups("work", oldIDs...)
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if r := x.result(rep, "work"); r.Status != StatusOK || strings.Contains(joined(r), "old backup") {
		t.Errorf("%v\n%s", r.Status, joined(r))
	}
	if len(x.ids("work")) != 5 {
		t.Errorf("ids=%v", x.ids("work"))
	}
}

func TestSyncDoesNotPruneAfterAFailure(t *testing.T) {
	x := newT(t)
	x.withBackups("work", "{keep: 1}")
	x.seedBackups("work", oldIDs...)
	x.set("FAKE_LEAK", "1")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.Status != StatusFailed || strings.Contains(joined(r), "old backup") {
		t.Fatalf("%v\n%s", r.Status, joined(r))
	}
	if len(x.ids("work")) != 5 { // the four old ones and the failed run's own backup
		t.Errorf("ids=%v", x.ids("work"))
	}
}

func TestSyncDoesNotPruneWhenSomethingNeedsReview(t *testing.T) {
	x := newT(t)
	x.withBackups("personal", "{keep: 1}")
	x.seedBackups("personal", oldIDs...)
	wr(t, x.fix+"/claude.md", rd(t, x.fix+"/claude.md")+"\n<!-- gentle-ai:newthing -->\nnew\n<!-- /gentle-ai:newthing -->\n")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"personal"}})
	r := x.result(rep, "personal")
	if r.Status != StatusNeedsReview || strings.Contains(joined(r), "old backup") {
		t.Fatalf("%v\n%s", r.Status, joined(r))
	}
	if len(x.ids("personal")) != 5 {
		t.Errorf("ids=%v", x.ids("personal"))
	}
}

func TestDryRunSyncDoesNotPrune(t *testing.T) {
	x := newT(t)
	if _, err := x.sync(SyncOptions{Profiles: []string{"work"}}); err != nil {
		t.Fatal(err)
	}
	x.withBackups("work", "{keep: 1}")
	x.seedBackups("work", oldIDs...)
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}, DryRun: true})
	if r := x.result(rep, "work"); r.Status != StatusDryRun || strings.Contains(joined(r), "old backup") {
		t.Errorf("%v %v\n%s", r.Status, r.Err, joined(r))
	}
	if len(x.ids("work")) != 5 {
		t.Errorf("ids=%v", x.ids("work"))
	}
}

func TestSyncPrunesAlsoWhenTheRunChangedNothing(t *testing.T) {
	x := newT(t)
	x.fixAppend("<!-- /gentle-ai:engram-protocol -->", "skills at ~/.claude/skills\n<!-- /gentle-ai:engram-protocol -->")
	if _, err := x.sync(SyncOptions{Profiles: []string{"work"}}); err != nil {
		t.Fatal(err)
	}
	x.withBackups("work", "{keep: 1}")
	x.seedBackups("work", oldIDs...)
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	if r.BackupID != "" || !strings.Contains(joined(r), "no changes; backup removed") || !strings.Contains(joined(r), "removed 4 old backups (keeps 1)") {
		t.Errorf("%q\n%s", r.BackupID, joined(r))
	}
	if got := x.ids("work"); len(got) != 1 || got[0] != "20261203T190000Z" {
		t.Errorf("ids=%v", got)
	}
}

func TestSyncPruneFailuresAreWarningsNotFailures(t *testing.T) {
	x := newT(t)
	x.withBackups("work", "{keep: 1}")
	x.seedBackups("work", oldIDs[:2]...)
	old := deleteBackup
	t.Cleanup(func() { deleteBackup = old })
	deleteBackup = func(state, profile, id string) error {
		if id == oldIDs[0] {
			return errors.New("busy")
		}
		return old(state, profile, id)
	}
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	out := joined(r)
	if r.Status != StatusOK || r.Err != nil {
		t.Fatalf("%v %v", r.Status, r.Err)
	}
	if !strings.Contains(out, "warning: could not remove old backup "+oldIDs[0]+": busy") || !strings.Contains(out, "removed 1 old backup (keeps 1)") {
		t.Errorf("%s", out)
	}
}

func TestSyncPruneReportsEntriesItLeftAlone(t *testing.T) {
	x := newT(t)
	x.withBackups("work", "{keep: 1}")
	x.seedBackups("work", oldIDs[0])
	wr(t, filepath.Join(x.state, "backups", "work", "notes.txt"), "mine")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if out := joined(x.result(rep, "work")); !strings.Contains(out, "left alone in the backups folder (not backups): notes.txt") {
		t.Errorf("%s", out)
	}
	if !exists(filepath.Join(x.state, "backups", "work", "notes.txt")) {
		t.Error("stray file removed")
	}
}

func TestSyncPruneFailsSoftWhenTheBackupsFolderCannotBeListed(t *testing.T) {
	x := newT(t)
	var warn []string
	s := &syncer{env: x.env}
	res := &ProfileResult{Name: "work"}
	p, _ := findProfile(x.cfg, "work")
	wr(t, filepath.Join(x.state, "backups", "work"), "a file where the folder should be")
	s.autoPrune(p, res)
	warn = res.Lines
	if len(warn) != 1 || !strings.Contains(warn[0], "warning: could not list the backups to prune") {
		t.Errorf("%v", warn)
	}
}

func TestPlanRetentionSeparatesTheLastSyncBackupFromTheExtraProtected(t *testing.T) {
	x := newT(t)
	x.seedBackups("work", oldIDs...)
	wr(t, lastSyncPath(x.env, "work"), `{"status":"ok","backup_id":"`+oldIDs[0]+`"}`)
	pl, err := planRetention(x.env, "work", 1, []string{oldIDs[1]}, planOptions{Manual: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pl.Protected, []string{oldIDs[0], oldIDs[1]}) || pl.LastSync != oldIDs[0] {
		t.Errorf("protected=%v lastSync=%q", pl.Protected, pl.LastSync)
	}
	// A last-sync backup that is among the newest is not kept because of it.
	pl, err = planRetention(x.env, "work", 4, nil, planOptions{Manual: true})
	if err != nil {
		t.Fatal(err)
	}
	if pl.LastSync != "" || len(pl.Protected) != 0 {
		t.Errorf("protected=%v lastSync=%q", pl.Protected, pl.LastSync)
	}
}

func TestPlanRetentionProtectsTheBackupOfTheLastSync(t *testing.T) {
	x := newT(t)
	x.seedBackups("work", oldIDs...)
	wr(t, lastSyncPath(x.env, "work"), `{"status":"ok","backup_id":"`+oldIDs[0]+`"}`)
	pl, err := planRetention(x.env, "work", 2, nil, planOptions{Manual: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := idsOf(pl.Kept); !reflect.DeepEqual(got, []string{oldIDs[0], oldIDs[2], oldIDs[3]}) {
		t.Errorf("kept=%v", got)
	}
	if got := idsOf(pl.Drop); !reflect.DeepEqual(got, []string{oldIDs[1]}) || !reflect.DeepEqual(pl.Protected, []string{oldIDs[0]}) {
		t.Errorf("drop=%v protected=%v", got, pl.Protected)
	}
}

func idsOf(l []BackupInfo) []string {
	var out []string
	for _, b := range l {
		out = append(out, b.ID)
	}
	return out
}

// planFixture: personal has 3 backups, work has 4, "gone" is not configured.
func (x *tt) planFixture() {
	x.seedBackups("personal", oldIDs[:3]...)
	x.seedBackups("work", oldIDs...)
	x.seedBackups("gone", oldIDs[:2]...)
}

func TestPlanPruneListsKeptAndDroppedWithAgeAndExactSize(t *testing.T) {
	x := newT(t)
	x.planFixture()
	x.withBackups("work", "{keep: 3}")
	pl, err := PlanPrune(x.env, x.cfg, PruneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Profiles) != 2 || pl.Profiles[0].Name != "personal" || pl.Profiles[1].Name != "work" {
		t.Fatalf("%+v", pl.Profiles)
	}
	personal, work := pl.Profiles[0], pl.Profiles[1]
	if personal.Keep != 10 || len(personal.Drop) != 0 || len(personal.Kept) != 3 {
		t.Errorf("personal %+v", personal)
	}
	if work.Keep != 3 || !reflect.DeepEqual(idsOf(work.Drop), oldIDs[:1]) || !reflect.DeepEqual(idsOf(work.Kept), oldIDs[1:]) {
		t.Errorf("work %+v", work)
	}
	d := work.Drop[0]
	if d.Size != int64(len(oldIDs[0])) || !d.Created.Equal(time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("drop info %+v", d)
	}
	if got := pl.Now.Sub(d.Created); got != 32*24*time.Hour+9*time.Hour {
		t.Errorf("age %v", got)
	}
	if pl.DropCount() != 1 || pl.DropSize() != int64(len(oldIDs[0])) {
		t.Errorf("totals %d %d", pl.DropCount(), pl.DropSize())
	}
	if len(pl.Orphans) != 1 || pl.Orphans[0].Name != "gone" || pl.Orphans[0].Count != 2 || !pl.Orphans[0].Valid {
		t.Errorf("orphans %+v", pl.Orphans)
	}
}

func TestPlanPruneKeepOverridesEachProfile(t *testing.T) {
	x := newT(t)
	x.planFixture()
	x.withBackups("work", "{keep: 3}")
	pl, err := PlanPrune(x.env, x.cfg, PruneOptions{Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	if pl.Profiles[0].Keep != 1 || pl.Profiles[1].Keep != 1 || pl.DropCount() != 5 {
		t.Errorf("%+v count=%d", pl.Profiles, pl.DropCount())
	}
}

func TestPlanPruneIgnoresAutoPrune(t *testing.T) {
	x := newT(t)
	x.planFixture()
	x.withBackups("work", "{auto_prune: false, keep: 2}")
	pl, err := PlanPrune(x.env, x.cfg, PruneOptions{Profiles: []string{"work"}})
	if err != nil || pl.DropCount() != 2 || len(pl.Profiles) != 1 {
		t.Errorf("%v %+v", err, pl)
	}
}

func TestPlanPruneNamedProfilesAreTheOnlyOnesPlanned(t *testing.T) {
	x := newT(t)
	x.planFixture()
	pl, err := PlanPrune(x.env, x.cfg, PruneOptions{Profiles: []string{"work", "work"}, Keep: 1})
	if err != nil || len(pl.Profiles) != 1 || pl.Profiles[0].Name != "work" || pl.DropCount() != 3 {
		t.Errorf("%v %+v", err, pl)
	}
}

func TestPlanPruneOrphansAreDeletedOnlyWhenNamed(t *testing.T) {
	x := newT(t)
	x.planFixture()
	wr(t, lastSyncPath(x.env, "gone"), `{"status":"ok","backup_id":"`+oldIDs[0]+`"}`)
	pl, err := PlanPrune(x.env, x.cfg, PruneOptions{Profiles: []string{"gone"}, Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Profiles) != 1 || pl.Profiles[0].Name != "gone" || pl.Profiles[0].InConfig || len(pl.Orphans) != 0 {
		t.Fatalf("%+v orphans=%+v", pl.Profiles, pl.Orphans)
	}
	g := pl.Profiles[0]
	if g.Keep != 1 || !reflect.DeepEqual(idsOf(g.Kept), oldIDs[:2]) || !reflect.DeepEqual(g.Protected, []string{oldIDs[0]}) || g.DropCount() != 0 {
		t.Errorf("%+v", g)
	}
	pl, err = PlanPrune(x.env, x.cfg, PruneOptions{Profiles: []string{"gone"}})
	if err != nil || pl.Profiles[0].Keep != 10 {
		t.Errorf("default keep for an orphan: %v %+v", err, pl.Profiles)
	}
}

func TestPlanPruneRejectsUnknownAndUnsafeNames(t *testing.T) {
	x := newT(t)
	x.planFixture()
	for _, n := range []string{"nobody", "../gone", "a/b", ""} {
		if _, err := PlanPrune(x.env, x.cfg, PruneOptions{Profiles: []string{n}}); err == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestPlanPruneReportsIgnoredEntriesAndUnsafeOrphanFolders(t *testing.T) {
	x := newT(t)
	x.seedBackups("work", oldIDs[0])
	wr(t, filepath.Join(x.state, "backups", "work", "notes.txt"), "x")
	if err := os.MkdirAll(filepath.Join(x.state, "backups", "bad name"), 0o700); err != nil {
		t.Fatal(err)
	}
	pl, err := PlanPrune(x.env, x.cfg, PruneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := pl.Profiles[1].Ignored; !reflect.DeepEqual(got, []string{"notes.txt"}) {
		t.Errorf("ignored=%v", got)
	}
	if len(pl.Orphans) != 1 || pl.Orphans[0].Name != "bad name" || pl.Orphans[0].Valid {
		t.Errorf("orphans=%+v", pl.Orphans)
	}
}

func TestPlanPruneNeedsProfiles(t *testing.T) {
	x := newT(t)
	x.cfg.Profiles = nil
	if _, err := PlanPrune(x.env, x.cfg, PruneOptions{}); err == nil {
		t.Error("no error")
	}
}

func TestPlanPruneSizeErrorIsKeptNotFatal(t *testing.T) {
	x := newT(t)
	x.seedBackups("work", oldIDs[:2]...)
	oldSize := backupSize
	t.Cleanup(func() { backupSize = oldSize })
	backupSize = func(string, string, string) (int64, error) { return 0, errors.New("unreadable") }
	pl, err := PlanPrune(x.env, x.cfg, PruneOptions{Profiles: []string{"work"}, Keep: 1})
	if err != nil || pl.Profiles[0].Drop[0].SizeErr == nil || pl.DropSize() != 0 {
		t.Errorf("%v %+v", err, pl.Profiles)
	}
}

func TestExecutePruneDeletesThePlannedBackupsAndReportsFailures(t *testing.T) {
	x := newT(t)
	x.planFixture()
	pl, err := PlanPrune(x.env, x.cfg, PruneOptions{Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	old := deleteBackup
	t.Cleanup(func() { deleteBackup = old })
	deleteBackup = func(state, profile, id string) error {
		if profile == "work" && id == oldIDs[1] {
			return errors.New("busy")
		}
		return old(state, profile, id)
	}
	out := ExecutePrune(x.env, pl)
	if len(out) != 2 || out[0].Name != "personal" || out[0].Removed != 2 || out[1].Name != "work" || out[1].Removed != 2 {
		t.Fatalf("%+v", out)
	}
	if want := fmt.Sprintf("could not remove backup %s of work: busy", oldIDs[1]); len(out[1].Warnings) != 1 || !strings.Contains(out[1].Warnings[0], want) {
		t.Errorf("warnings=%v", out[1].Warnings)
	}
	if out[1].Freed != int64(len(oldIDs[0])+len(oldIDs[2])) {
		t.Errorf("freed=%d", out[1].Freed)
	}
	if got := x.ids("work"); !reflect.DeepEqual(got, []string{oldIDs[1], oldIDs[3]}) {
		t.Errorf("work ids=%v", got)
	}
	if got := x.ids("gone"); len(got) != 2 {
		t.Errorf("an orphan was touched: %v", got)
	}
}
