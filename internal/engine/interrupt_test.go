package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// syncUntilInterrupted runs a sync of every profile and cancels it once the
// fake gentle-ai of the first profile has written into the root and hangs.
func (x *tt) syncUntilInterrupted() *SyncReport {
	x.t.Helper()
	ready := filepath.Join(x.dir, "ready")
	x.set("FAKE_HANG", ready)
	x.env.Environ = nil
	for k, v := range x.environ {
		x.env.Environ = append(x.env.Environ, k+"="+v)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(ready); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	rep, err := Sync(ctx, x.env, x.cfg, SyncOptions{})
	if err != nil {
		x.t.Fatal(err)
	}
	return rep
}

// After an interruption the profiles that had not started must not run at all:
// no backup, no temporary HOME, no per-profile gentle-ai home, and the record
// of their previous sync stays as it was.
func TestInterruptionSkipsProfilesThatHaveNotStarted(t *testing.T) {
	x := newT(t)
	previous := `{"time":"2026-12-01T10:00:00Z","gentle_ai_version":"gentle-ai 9.9.9","status":"ok","backup_id":"20261201T100000Z"}`
	wr(t, x.state+"/last-sync/work.json", previous)
	rep := x.syncUntilInterrupted()

	if len(rep.Results) != 2 {
		t.Fatalf("every selected profile is reported: %+v", rep.Results)
	}
	if r := x.result(rep, "personal"); r.Status != StatusFailed {
		t.Errorf("the running profile fails and is rolled back: %v\n%s", r.Status, joined(r))
	}
	w := x.result(rep, "work")
	if w.Status != StatusSkipped || w.Err != nil || w.BackupID != "" {
		t.Fatalf("work must be skipped: %+v", w)
	}
	if out := joined(w); !strings.Contains(out, "skipped because the run was interrupted") {
		t.Errorf("report:\n%s", out)
	}
	if exists(x.state + "/backups/work") {
		t.Error("a skipped profile takes no backup")
	}
	if exists(x.state + "/gentle-ai-home/work") {
		t.Error("a skipped profile gets no gentle-ai home")
	}
	if got := rd(t, x.state+"/last-sync/work.json"); got != previous {
		t.Errorf("the previous last-sync record changed:\n%s", got)
	}
	if left, _ := filepath.Glob(filepath.Join(x.tmp, "kunshi-*")); len(left) != 0 {
		t.Errorf("a temporary HOME exists: %v", left)
	}
	if rd(t, x.workRoot+"/CLAUDE.md") != "old .claude-alt\n" {
		t.Error("the skipped profile's files are untouched")
	}
}
