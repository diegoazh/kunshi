package engine

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStatusAfterSyncHasNoDrift(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	sts, err := Status(x.env, x.cfg, nil)
	if err != nil || len(sts) != 2 {
		t.Fatalf("sts=%v err=%v", sts, err)
	}
	p := sts[0]
	if p.Name != "personal" || p.LastSync == nil || p.LastSync.Status != StatusOK || p.LastSync.GentleAIVersion != "gentle-ai 9.9.9" || len(p.Backups) != 1 {
		t.Errorf("p=%+v", p)
	}
	if len(p.Drift) != 0 {
		t.Errorf("drift=%v", p.Drift)
	}
	if sts[1].LastSync != nil || len(sts[1].Backups) != 0 {
		t.Errorf("work was never synced: %+v", sts[1])
	}
}

func TestStatusReportsDrift(t *testing.T) {
	x := newT(t)
	wr(t, x.personalRoot+"/CLAUDE.md", rd(t, x.fix+"/claude.md")+"\n<!-- gentle-ai:newthing -->\nx\n<!-- /gentle-ai:newthing -->\n")
	wr(t, x.personalRoot+"/.claude.json.unused", "")
	wr(t, x.home+"/.claude.json", mcpJSON)
	sts, err := Status(x.env, x.cfg, []string{"personal"})
	if err != nil || len(sts) != 1 {
		t.Fatalf("err=%v", err)
	}
	d := strings.Join(sts[0].Drift, "\n")
	for _, w := range []string{
		"CLAUDE.md has the instructions \"persona\" again, which you asked to remove; run kunshi sync",
		"settings.json: the output style is not Concise",
		"engram is set up twice: on its own and by the plugin engram@engram",
	} {
		if !strings.Contains(d, w) {
			t.Errorf("drift lacks %q:\n%s", w, d)
		}
	}
	if strings.Contains(d, "newthing") {
		t.Error("a block the config does not mention is not drift")
	}
	if strings.Contains(d, "context7") {
		t.Error("only duplicates are drift")
	}
}

func TestStatusMissingFilesAndUnknownProfile(t *testing.T) {
	x := newT(t)
	x.useConfig(strings.Replace(x.yamlText, x.nrTarget, x.dir+"/nowhere/native-review.md", 1))
	wr(t, x.workRoot+"/CLAUDE.md", "")
	sts, _ := Status(x.env, x.cfg, []string{"personal"})
	if !strings.Contains(strings.Join(sts[0].Drift, "\n"), "your review rules file does not exist yet") {
		t.Errorf("drift=%v", sts[0].Drift)
	}
	removeAll(t, x.workRoot+"/CLAUDE.md")
	sts, _ = Status(x.env, x.cfg, []string{"work"})
	if !strings.Contains(strings.Join(sts[0].Drift, "\n"), "CLAUDE.md does not exist") {
		t.Errorf("drift=%v", sts[0].Drift)
	}
	if _, err := Status(x.env, x.cfg, []string{"nope"}); err == nil {
		t.Error("unknown profile")
	}
}

func TestStatusDetectsHandEditedNativeReview(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	wr(t, x.nrTarget, "hand edited\n")
	sts, _ := Status(x.env, x.cfg, []string{"personal"})
	if !strings.Contains(strings.Join(sts[0].Drift, "\n"), "your review rules file is not what kunshi would write now") {
		t.Errorf("drift=%v", sts[0].Drift)
	}
}

func TestFailedSyncIsRecordedAndStatusReportsIt(t *testing.T) {
	x := newT(t)
	x.set("FAKE_PARTIAL", "1")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if r := x.result(rep, "work"); r.Status != StatusFailed {
		t.Fatalf("%v", r.Status)
	}
	last := x.lastSync("work")
	if last.Status != StatusFailed || !strings.Contains(last.Error, "gentle-ai") || last.BackupID == "" {
		t.Fatalf("last=%+v", last)
	}
	sts, _ := Status(x.env, x.cfg, []string{"work"})
	d := strings.Join(sts[0].Drift, "\n")
	if !strings.Contains(d, "last sync failed") || !strings.Contains(d, "gentle-ai") {
		t.Errorf("drift=%v", sts[0].Drift)
	}
	// A later good sync clears it.
	x.set("FAKE_PARTIAL", "")
	delete(x.environ, "FAKE_PARTIAL")
	x.sync(SyncOptions{Profiles: []string{"work"}})
	sts, _ = Status(x.env, x.cfg, []string{"work"})
	if strings.Contains(strings.Join(sts[0].Drift, "\n"), "last sync") {
		t.Errorf("drift=%v", sts[0].Drift)
	}
}

func TestPreflightFailureIsRecordedAsFailed(t *testing.T) {
	x := newT(t)
	removeAll(t, x.workRoot)
	x.sync(SyncOptions{Profiles: []string{"work"}})
	if last := x.lastSync("work"); last.Status != StatusFailed || last.Error == "" {
		t.Errorf("last=%+v", last)
	}
}

func TestStatusReportsAnInterruptedSync(t *testing.T) {
	x := newT(t)
	wr(t, x.state+"/last-sync/work.json", `{"time":"2026-12-03T19:00:00Z","gentle_ai_version":"gentle-ai 9.9.9","status":"in_progress","backup_id":"20261203T190000Z"}`)
	sts, _ := Status(x.env, x.cfg, []string{"work"})
	d := strings.Join(sts[0].Drift, "\n")
	for _, w := range []string{"in progress since 2026-12-03T19:00:00Z", "running now or was interrupted", "20261203T190000Z"} {
		if !strings.Contains(d, w) {
			t.Errorf("drift lacks %q:\n%s", w, d)
		}
	}
}

// A record written by the previous version has no error field and still loads.
func TestStatusLoadsOlderLastSyncRecords(t *testing.T) {
	x := newT(t)
	wr(t, x.state+"/last-sync/work.json", `{"time":"2026-12-03T19:00:00Z","gentle_ai_version":"gentle-ai 5.1.0","status":"ok","backup_id":""}`)
	sts, _ := Status(x.env, x.cfg, []string{"work"})
	if sts[0].LastSync == nil || sts[0].LastSync.Status != StatusOK || strings.Contains(strings.Join(sts[0].Drift, "\n"), "last sync") {
		t.Errorf("%+v %v", sts[0].LastSync, sts[0].Drift)
	}
}

func TestSuccessfulSyncRecordIsStillReadableByThePreviousFormat(t *testing.T) {
	x := newT(t)
	x.syncPersonal()
	var old struct {
		Time            string   `json:"time"`
		GentleAIVersion string   `json:"gentle_ai_version"`
		Status          string   `json:"status"`
		BackupID        string   `json:"backup_id"`
		NeedsReview     []string `json:"needs_review"`
	}
	if err := json.Unmarshal([]byte(rd(t, x.state+"/last-sync/personal.json")), &old); err != nil || old.Status != "ok" || old.BackupID == "" {
		t.Errorf("%+v %v", old, err)
	}
}

func TestStatusInterruptedBeforeTheBackupExisted(t *testing.T) {
	x := newT(t)
	wr(t, x.state+"/last-sync/work.json", `{"time":"2026-12-03T19:00:00Z","gentle_ai_version":"v","status":"in_progress","backup_id":""}`)
	sts, _ := Status(x.env, x.cfg, []string{"work"})
	if d := strings.Join(sts[0].Drift, "\n"); !strings.Contains(d, "(backup none)") {
		t.Errorf("drift=%v", sts[0].Drift)
	}
}
