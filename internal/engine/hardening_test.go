package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/gaexec"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// settle runs a first sync of the work profile, so that a second one changes
// nothing (and would delete its backup).
func (x *tt) settle() {
	x.t.Helper()
	x.fixAppend("<!-- /gentle-ai:engram-protocol -->", "skills at ~/.claude/skills\n<!-- /gentle-ai:engram-protocol -->")
	if _, err := x.sync(SyncOptions{Profiles: []string{"work"}}); err != nil {
		x.t.Fatal(err)
	}
}

func withRunner(t *testing.T, f func(context.Context, gaexec.Options) (gaexec.Result, error)) {
	t.Helper()
	old := runGentleAI
	runGentleAI = f
	t.Cleanup(func() { runGentleAI = old })
}

// A process that gentle-ai started and left running is told in the report, the
// backup is kept although nothing looks changed, and the sync does not fail.
func TestAProcessLeftRunningByGentleAIIsReportedAndKeepsTheBackup(t *testing.T) {
	x := newT(t)
	x.settle()
	withRunner(t, func(ctx context.Context, o gaexec.Options) (gaexec.Result, error) {
		r, err := gaexec.Exec(ctx, o)
		r.Lingering = true
		return r, err
	})
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	r := x.result(rep, "work")
	out := joined(r)
	if r.Status != StatusOK || r.Err != nil {
		t.Fatalf("this is not a failure: %v %v\n%s", r.Status, r.Err, out)
	}
	if !strings.Contains(out, "a process started by gentle-ai was still running after it exited and may still write to the profile") {
		t.Errorf("report:\n%s", out)
	}
	if r.BackupID == "" || strings.Contains(out, "backup removed") {
		t.Errorf("the backup must be kept: %q\n%s", r.BackupID, out)
	}
	// Control: without the signal the same sync deletes its backup.
	withRunner(t, gaexec.Exec)
	rep, _ = x.sync(SyncOptions{Profiles: []string{"work"}})
	if r := x.result(rep, "work"); r.BackupID != "" || strings.Contains(joined(r), "was still running") {
		t.Errorf("control:\n%s", joined(r))
	}
}

// The backup that an interrupted sync took is named when the next sync
// replaces its in_progress record, or the report says that none was recorded.
func TestASyncAfterAnInterruptedOneNamesItsBackup(t *testing.T) {
	for _, tc := range []struct {
		name, record, want string
	}{
		{"with a backup", `{"time":"2026-12-01T10:00:00Z","status":"in_progress","backup_id":"20261201T100000Z"}`, "20261201T100000Z"},
		{"without a backup", `{"time":"2026-12-01T10:00:00Z","status":"in_progress"}`, "no backup was recorded"},
		{"finished before", `{"time":"2026-12-01T10:00:00Z","status":"ok","backup_id":"20261201T100000Z"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newT(t)
			wr(t, x.state+"/last-sync/work.json", tc.record)
			rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
			if err != nil {
				t.Fatal(err)
			}
			out := joined(x.result(rep, "work"))
			if tc.want == "" {
				if strings.Contains(out, "previous sync") {
					t.Errorf("nothing to say:\n%s", out)
				}
				return
			}
			if !strings.Contains(out, "previous sync of this profile did not finish") || !strings.Contains(out, tc.want) {
				t.Errorf("report lacks %q:\n%s", tc.want, out)
			}
		})
	}
	// A dry run replaces nothing, so it says nothing about it.
	x := newT(t)
	wr(t, x.state+"/last-sync/work.json", `{"status":"in_progress","backup_id":"B1"}`)
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}, DryRun: true})
	if out := joined(x.result(rep, "work")); strings.Contains(out, "previous sync") {
		t.Errorf("dry-run:\n%s", out)
	}
}

// A last-sync record that cannot be written is a warning in the result, once,
// and does not change the outcome of the sync.
func TestAFailedLastSyncWriteIsAWarning(t *testing.T) {
	x := newT(t)
	wr(t, x.state+"/last-sync", "a file where the directory should be")
	rep, err := x.sync(SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	r := x.result(rep, "work")
	if r.Status != StatusOK {
		t.Fatalf("%v\n%s", r.Status, joined(r))
	}
	if n := strings.Count(strings.Join(r.Lines, "\n"), "warning: the last-sync record of this profile could not be written"); n != 1 {
		t.Errorf("want one warning, got %d:\n%s", n, joined(r))
	}
}

// Hints about linked files explain a failed run; a run that was cancelled did
// not fail because of a link, so it gets none.
func TestLinkedFileHintsAreNotAddedWhenTheRunWasCancelled(t *testing.T) {
	x := newT(t)
	x.linkSetup()
	hint := "CLAUDE.md is a symlink to"
	x.set("FAKE_REFUSE_LINK", "1")
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	if out := joined(x.result(rep, "work")); !strings.Contains(out, hint) {
		t.Fatalf("control: a failed run explains the link:\n%s", out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	withRunner(t, func(context.Context, gaexec.Options) (gaexec.Result, error) {
		cancel()
		return gaexec.Result{}, errors.New("gentle-ai: interrupted")
	})
	x.env.Environ = nil
	for k, v := range x.environ {
		x.env.Environ = append(x.env.Environ, k+"="+v)
	}
	rep, err := Sync(ctx, x.env, x.cfg, SyncOptions{Profiles: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	if out := joined(x.result(rep, "work")); strings.Contains(out, "is a symlink to") {
		t.Errorf("a cancelled run gets no hint:\n%s", out)
	}
}

// Only a missing target of a linked instruction file reads as empty, and the
// report says so even when only the agent rules need the file; any other read
// error is an error, as for a regular file.
func TestALinkedInstructionFileIsEmptyOnlyWhenItsTargetIsMissing(t *testing.T) {
	x := newT(t)
	p, err := findProfile(x.cfg, "personal")
	if err != nil {
		t.Fatal(err)
	}
	p.PostRules.InstructionFile = nil // only the agent's native_review rule needs the file
	pa := x.env.pathsOf(p)
	rc := ruleCtx{env: x.env, p: p, pa: pa, dry: true, useSnapshot: true}
	if !p.Rules.NeedsInstruction() {
		t.Fatal("the fixture's agent rules must need the instruction file")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Remove(pa.instr))
	// a link whose target does not exist
	missing := filepath.Join(x.dir, "gone", "CLAUDE.md")
	if err := os.Symlink(missing, pa.instr); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	lines, _, err := rc.apply()
	if err != nil {
		t.Fatalf("a missing target reads as empty: %v", err)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "which does not exist: it is read as empty") {
		t.Errorf("the report must say so:\n%s", strings.Join(lines, "\n"))
	}
	// a link that cannot be read (here: it leads to a directory)
	must(os.Remove(pa.instr))
	dir := filepath.Join(x.dir, "adir")
	must(os.MkdirAll(dir, 0o755))
	testutil.DirLink(t, dir, pa.instr)
	if _, _, err := rc.apply(); err == nil || !strings.Contains(err.Error(), "CLAUDE.md") {
		t.Errorf("any other read error is an error: %v", err)
	}
}
