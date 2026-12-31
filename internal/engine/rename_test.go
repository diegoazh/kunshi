package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/testutil"
)

type rfx struct {
	t              *testing.T
	env            Env
	cfg            string
	healthy, other string // backup ids: one healthy, one with a corrupt manifest
}

// newRename is a profile "work" with every kind of history, and "personal".
func newRename(t *testing.T) *rfx {
	t.Helper()
	d := t.TempDir()
	home := filepath.Join(d, "home")
	x := &rfx{t: t, env: Env{Home: home, StateDir: filepath.Join(d, "state")}, cfg: filepath.Join(d, "config.yaml")}
	wr(t, x.cfg, fmt.Sprintf("gentle_ai: '%s'\nprofiles:\n  - name: personal\n    root: '%s'\n  - name: work\n    root: '%s'\n", filepath.Join(d, "ga"), filepath.Join(home, "p"), filepath.Join(home, "w")))
	wr(t, filepath.Join(home, "w", "f"), "x")
	mk := func(at int64) string {
		m, err := backup.Create(x.env.StateDir, "work", time.Unix(at, 0), []backup.Target{{Path: filepath.Join(home, "w", "f")}}, "v")
		if err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	x.healthy, x.other = mk(0), mk(60)
	wr(t, x.path("backups", "work", x.other, "manifest.json"), "{corrupt")
	wr(t, x.path("last-sync", "work.json"), `{"status":"ok","backup_id":"`+x.healthy+`"}`)
	wr(t, x.path("gentle-ai-home", "work", "state.json"), "{}")
	wr(t, x.path("upstream", "work", "native-source.md"), "up")
	return x
}

func (x *rfx) path(parts ...string) string {
	return filepath.Join(append([]string{x.env.StateDir}, parts...)...)
}

// snap is every file under the state directory and the config, except the
// run lock.
func (x *rfx) snap() string {
	x.t.Helper()
	var out []string
	err := filepath.WalkDir(x.env.StateDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(x.env.StateDir, p)
		switch {
		case d.Type().IsRegular():
			out = append(out, rel+"="+rd(x.t, p))
		case d.Type()&fs.ModeSymlink != 0:
			out = append(out, rel+" link")
		default:
			out = append(out, rel+"/")
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		x.t.Fatal(err)
	}
	return strings.Join(out, "\n") + "\n" + rd(x.t, x.cfg)
}

// done is what the whole state must look like after work -> job.
func (x *rfx) done(before, from, to string) string {
	x.t.Helper()
	sep := string(filepath.Separator)
	r := strings.NewReplacer(
		sep+from+sep, sep+to+sep,
		sep+from+"/", sep+to+"/",
		sep+from+".json", sep+to+".json",
		"backups"+sep+from+"/", "backups"+sep+to+"/",
		`"profile": "`+from+`"`, `"profile": "`+to+`"`,
		"name: "+from+"\n", "name: "+to+"\n",
	)
	lines := strings.Split(r.Replace(before), "\n")
	return strings.Join(lines, "\n")
}

func sorted(s string) string {
	l := strings.Split(s, "\n")
	slices.Sort(l)
	return strings.Join(l, "\n")
}

func (x *rfx) assertRenamed(before, from, to string) {
	x.t.Helper()
	if got, want := sorted(x.snap()), sorted(x.done(before, from, to)); got != want {
		x.t.Errorf("state after rename:\n%s\nwant:\n%s", got, want)
	}
}

// rename does what the command does: recover first, then rename.
func (x *rfx) rename(from, to string) (RenameResult, error) {
	if _, err := x.recover(); err != nil {
		return RenameResult{}, err
	}
	return RenameProfile(x.env, x.cfg, from, to)
}

func (x *rfx) recover() (string, error) { return RecoverRename(x.env, x.cfg) }

const (
	undone  = "a rename of work to job was interrupted; it was undone"
	settled = "a rename of work to job was interrupted after it took effect; its record was removed"
)

func (x *rfx) pending() bool { return exists(x.path("pending-rename.json")) }

func setHook(t *testing.T, f func(string) error) {
	t.Helper()
	old := RenameHook
	RenameHook = f
	t.Cleanup(func() { RenameHook = old })
}

// failOnce fails the first time the rename reaches the step at.
func failOnce(t *testing.T, at string) {
	t.Helper()
	failed := false
	setHook(t, func(s string) error {
		if s == at && !failed {
			failed = true
			return errors.New("boom")
		}
		return nil
	})
}

// steps is the labels a successful work -> job passes through.
func steps(t *testing.T) []string {
	t.Helper()
	x := newRename(t)
	var got []string
	setHook(t, func(s string) error { got = append(got, s); return nil })
	if _, err := x.rename("work", "job"); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRenameMovesEveryKindOfHistory(t *testing.T) {
	x := newRename(t)
	before := x.snap()
	res, err := x.rename("work", "job")
	if err != nil {
		t.Fatal(err)
	}
	x.assertRenamed(before, "work", "job")
	if !slices.Equal(res.Backups, []string{x.healthy}) || !slices.Equal(res.Unreadable, []string{x.other}) || !res.LastSync || !res.GentleAIHome || !res.Upstream {
		t.Errorf("result %+v", res)
	}
	if x.pending() {
		t.Error("the record stayed")
	}
	if _, err := backup.Load(x.env.StateDir, "job", x.healthy); err != nil {
		t.Error(err)
	}
}

func TestRenameAProfileThatNeverSynced(t *testing.T) {
	x := newRename(t)
	res, err := x.rename("personal", "home")
	if err != nil || len(res.Backups) != 0 || res.LastSync || res.GentleAIHome || res.Upstream {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if c, err := config.Load(x.cfg, x.env.Home); err != nil || c.Profiles[0].Name != "home" {
		t.Errorf("err=%v", err)
	}
}

func TestRenameCaseOnly(t *testing.T) {
	x := newRename(t)
	before := x.snap()
	res, err := x.rename("work", "Work")
	if err != nil || len(res.Backups) != 1 || !res.LastSync || !res.Upstream {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	x.assertRenamed(before, "work", "Work")
}

func TestRenameRefusalsChangeNothing(t *testing.T) {
	for _, c := range []struct {
		name, from, to, want string
		prepare              func(x *rfx)
	}{
		{"unknown", "nope", "job", `unknown profile "nope"`, nil},
		{"invalid", "work", "../x", "invalid profile name", nil},
		{"duplicate", "work", "personal", "already exists", nil},
		{"same", "work", "work", "same", nil},
		{"invalid config", "work", "job", "gentle_ai is required", func(x *rfx) { wr(x.t, x.cfg, "profiles:\n  - name: work\n    root: /w\n") }},
		{"leftover backups", "work", "job", "backups", func(x *rfx) { wr(x.t, x.path("backups", "job", "keep"), "") }},
		{"leftover empty backups", "work", "job", "backups", func(x *rfx) { _ = os.MkdirAll(x.path("backups", "job"), 0o700) }},
		{"leftover last-sync", "work", "job", "last-sync", func(x *rfx) { wr(x.t, x.path("last-sync", "job.json"), "{}") }},
		{"leftover gentle-ai home", "work", "job", "gentle-ai-home", func(x *rfx) { wr(x.t, x.path("gentle-ai-home", "job", "s"), "") }},
		{"leftover upstream, nothing under old", "personal", "job", "upstream", func(x *rfx) { wr(x.t, x.path("upstream", "job", "s"), "") }},
		{"state file where a folder belongs", "work", "job", "not a directory", func(x *rfx) {
			removeAll(x.t, x.path("upstream", "work"))
			wr(x.t, x.path("upstream", "work"), "")
		}},
		{"folder where the record belongs", "work", "job", "not a regular file", func(x *rfx) {
			removeAll(x.t, x.path("last-sync", "work.json"))
			wr(x.t, x.path("last-sync", "work.json", "x"), "")
		}},
		{"parent is a file", "work", "job", "not a directory", func(x *rfx) {
			removeAll(x.t, x.path("upstream"))
			wr(x.t, x.path("upstream"), "")
		}},
		{"linked folder", "work", "job", "link", func(x *rfx) {
			removeAll(x.t, x.path("upstream", "work"))
			testutil.DirLink(x.t, x.t.TempDir(), x.path("upstream", "work"))
		}},
		{"linked parent", "work", "job", "link", func(x *rfx) {
			removeAll(x.t, x.path("gentle-ai-home"))
			testutil.DirLink(x.t, x.t.TempDir(), x.path("gentle-ai-home"))
		}},
		{"linked backup", "work", "job", "link", func(x *rfx) {
			testutil.DirLink(x.t, x.t.TempDir(), x.path("backups", "work", "linked"))
		}},
		{"linked manifest", "work", "job", "link", func(x *rfx) {
			testutil.NeedSymlinks(x.t)
			p := x.path("backups", "work", x.healthy, "manifest.json")
			out := filepath.Join(x.t.TempDir(), "m")
			wr(x.t, out, rd(x.t, p))
			removeAll(x.t, p)
			if err := os.Symlink(out, p); err != nil {
				x.t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := newRename(t)
			if c.prepare != nil {
				c.prepare(x)
			}
			before := x.snap()
			_, err := x.rename(c.from, c.to)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err=%v, want %q", err, c.want)
			}
			if after := x.snap(); after != before {
				t.Errorf("changed:\n%s", after)
			}
			if x.pending() {
				t.Error("a record was left")
			}
		})
	}
}

func TestRenameFailureAtEachStepIsUndone(t *testing.T) {
	labels := steps(t)
	if len(labels) < 7 {
		t.Fatalf("steps: %v", labels)
	}
	for _, at := range labels {
		t.Run(at, func(t *testing.T) {
			x := newRename(t)
			before := x.snap()
			failOnce(t, at)
			_, err := x.rename("work", "job")
			if err == nil || !strings.Contains(err.Error(), "boom") {
				t.Fatalf("err=%v", err)
			}
			// The last step only removes the record of a finished rename.
			if at == "record" {
				if !x.pending() || !strings.Contains(err.Error(), "profile work is now job") {
					t.Fatalf("err=%v", err)
				}
				if line, err := x.recover(); line != settled || err != nil {
					t.Fatalf("%q %v", line, err)
				}
				x.assertRenamed(before, "work", "job")
				return
			}
			if after := x.snap(); after != before || x.pending() {
				t.Errorf("err=%v; not undone:\n%s", err, after)
			}
			if at != "start" && !strings.Contains(err.Error(), "everything is back under work") {
				t.Errorf("err=%v", err)
			}
		})
	}
}

func TestAnInterruptedRenameIsUndoneByTheNextRun(t *testing.T) {
	for _, names := range [][2]string{{"work", "job"}, {"work", "Work"}} {
		for _, at := range steps(t) {
			t.Run(names[1]+" "+at, func(t *testing.T) {
				x := newRename(t)
				before := x.snap()
				from, to := names[0], names[1]
				x.interruptRename(from, to, at)
				line, err := x.recover()
				if err != nil || x.pending() {
					t.Fatalf("err=%v", err)
				}
				switch at {
				case "start": // nothing had been written
					if line != "" || x.snap() != before {
						t.Errorf("line=%q", line)
					}
				case "record": // the config already had the new name
					if !strings.Contains(line, "took effect") {
						t.Errorf("line=%q", line)
					}
					x.assertRenamed(before, from, to)
					return
				default:
					if line != "a rename of "+from+" to "+to+" was interrupted; it was undone" || x.snap() != before {
						t.Errorf("line=%q state:\n%s", line, x.snap())
					}
				}
				res, err := x.rename(from, to)
				if err != nil || len(res.Backups) != 1 || len(res.Unreadable) != 1 || !res.LastSync || !res.GentleAIHome || !res.Upstream {
					t.Fatalf("res=%+v err=%v", res, err)
				}
				x.assertRenamed(before, from, to)
			})
		}
	}
}

func TestAKillDuringRecoveryIsRecoveredByTheNextRun(t *testing.T) {
	healthy := newRename(t).healthy
	for _, at := range []string{"move backups", "move last-sync", "move gentle-ai-home", "move upstream", "manifest " + healthy} {
		t.Run(at, func(t *testing.T) {
			x := newRename(t)
			before := x.snap()
			x.interrupt("config")
			killAt(t, at, func() { _, _ = x.recover() })
			if !x.pending() {
				t.Fatal("no record")
			}
			if line, err := x.recover(); line != undone || err != nil {
				t.Fatalf("%q %v", line, err)
			}
			if x.snap() != before || x.pending() {
				t.Error("not undone:\n" + x.snap())
			}
		})
	}
}

// killAt runs f and ends it just before the step at, as a kill would.
func killAt(t *testing.T, at string, f func()) {
	t.Helper()
	old := RenameHook
	RenameHook = func(s string) error {
		if s == at {
			panic("killed")
		}
		return nil
	}
	defer func() {
		RenameHook = old
		if recover() == nil {
			t.Fatal("not interrupted")
		}
	}()
	f()
}

// interrupt leaves work -> job half done, just before the step at.
func (x *rfx) interrupt(at string) {
	x.t.Helper()
	x.interruptRename("work", "job", at)
}

func (x *rfx) interruptRename(from, to, at string) {
	x.t.Helper()
	killAt(x.t, at, func() { _, _ = x.rename(from, to) })
}

func TestRenameKeepsTheRecordWhenUndoFails(t *testing.T) {
	x := newRename(t)
	before := x.snap()
	// The config fails, and then moving the last-sync record back does too.
	back := false
	setHook(t, func(s string) error {
		back = back || s == "config"
		if s == "config" || back && s == "move last-sync" {
			return errors.New("boom " + s)
		}
		return nil
	})
	_, err := x.rename("work", "job")
	if err == nil || !strings.Contains(err.Error(), "boom config") || !strings.Contains(err.Error(), "undoing it failed too: boom move last-sync") || !strings.Contains(err.Error(), "pending-rename.json was kept") {
		t.Fatalf("err=%v", err)
	}
	if !x.pending() {
		t.Fatal("no record")
	}
	// What came before the failure is back.
	if !exists(x.path("backups", "work")) || !exists(x.path("last-sync", "job.json")) {
		t.Error("not where the failure left it")
	}
	setHook(t, func(string) error { return nil })
	if _, err := x.rename("work", "job"); err != nil {
		t.Fatal(err)
	}
	x.assertRenamed(before, "work", "job")
}

func TestRecoveryRefusesWhatItCannotDo(t *testing.T) {
	other := func(x *rfx) string {
		p := filepath.Join(x.t.TempDir(), "other.yaml")
		wr(x.t, p, rd(x.t, x.cfg))
		return p
	}
	for _, c := range []struct {
		name, at, want string
		prepare        func(x *rfx)
	}{
		{"another config", "config", "was started with --config ", func(x *rfx) { x.cfg = other(x) }},
		{"a missing config", "config", "was started with --config ", func(x *rfx) { x.cfg += ".other" }},
		{"both names configured", "config", "both", func(x *rfx) {
			wr(x.t, x.cfg, rd(x.t, x.cfg)+fmt.Sprintf("  - name: job\n    root: '%s'\n", filepath.Join(x.env.Home, "j")))
		}},
		{"neither name configured", "config", "neither", func(x *rfx) {
			wr(x.t, x.cfg, strings.Replace(rd(x.t, x.cfg), "name: work", "name: gone", 1))
		}},
		{"unreadable config", "config", "config.yaml", func(x *rfx) { removeAll(x.t, x.cfg) }},
		{"state under both names", "config", "already exists under work", func(x *rfx) { wr(x.t, x.path("backups", "work", "s"), "") }},
		{"a listed manifest changed", "config", "corrupt", func(x *rfx) {
			wr(x.t, x.path("backups", "job", x.healthy, "manifest.json"), "{")
		}},
		{"a link", "config", "link", func(x *rfx) {
			removeAll(x.t, x.path("upstream", "job"))
			testutil.DirLink(x.t, x.t.TempDir(), x.path("upstream", "job"))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := newRename(t)
			x.interrupt(c.at)
			c.prepare(x)
			line, err := x.recover()
			if line != "" || err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "rename of work to job") {
				t.Errorf("line=%q err=%v, want %q", line, err, c.want)
			}
			if c.name == "unreadable config" && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("err=%v, want a missing file", err)
			}
			if !x.pending() {
				t.Error("the record is gone")
			}
		})
	}
}

// A rename that took effect but cannot be completed keeps its record.
func TestRecoveryKeepsTheRecordWhenItCannotComplete(t *testing.T) {
	x := newRename(t)
	x.interrupt("move gentle-ai-home")
	wr(t, x.cfg, strings.Replace(rd(t, x.cfg), "name: work", "name: job", 1))
	wr(t, x.path("gentle-ai-home", "job", "s"), "foreign")
	line, err := x.recover()
	if line != "" || err == nil || !strings.Contains(err.Error(), "could not be completed") || !x.pending() {
		t.Errorf("line=%q err=%v", line, err)
	}
}

// With the recorded config gone, the error says how to get out.
func TestRecoveryWithAnotherConfigSaysHowToGetOut(t *testing.T) {
	x := newRename(t)
	x.interrupt("config")
	x.cfg += ".other"
	_, err := x.recover()
	want := "if that config is gone for good, check which name the state uses and remove " + x.path("pending-rename.json")
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err=%v", err)
	}
}

// Nothing is written over what showed up under the old name.
func TestRecoveryOverwritesNothing(t *testing.T) {
	x := newRename(t)
	x.interrupt("config")
	wr(t, x.path("last-sync", "work.json"), "foreign")
	moved := rd(t, x.path("last-sync", "job.json"))
	if _, err := x.recover(); err == nil {
		t.Fatal("no error")
	}
	if rd(t, x.path("last-sync", "work.json")) != "foreign" || rd(t, x.path("last-sync", "job.json")) != moved {
		t.Error("overwritten")
	}
}

func TestRecoveryReportsARecordItCannotRemove(t *testing.T) {
	for _, at := range []string{"config", "record"} {
		x := newRename(t)
		x.interrupt(at)
		setHook(t, func(s string) error {
			if s == "record" {
				return errors.New("boom")
			}
			return nil
		})
		if line, err := x.recover(); line != "" || err == nil || !strings.Contains(err.Error(), "boom") || !x.pending() {
			t.Errorf("%s: line=%q err=%v", at, line, err)
		}
	}
}

func (x *rfx) editRecord(f func(string) string) {
	x.t.Helper()
	p := x.path("pending-rename.json")
	old := rd(x.t, p)
	s := f(old)
	if s == old {
		x.t.Fatal("the record was not edited: " + old)
	}
	wr(x.t, p, s)
}

var configValue = regexp.MustCompile(`"config":"[^"]*"`)

func TestATamperedRecordIsNotUsed(t *testing.T) {
	bad := map[string]func(string) string{
		"not json":      func(string) string { return "{" },
		"version":       func(s string) string { return strings.Replace(s, `"version":1`, `"version":2`, 1) },
		"old name":      func(s string) string { return strings.Replace(s, `"old":"work"`, `"old":"../.."`, 1) },
		"new name":      func(s string) string { return strings.Replace(s, `"new":"job"`, `"new":"a/b"`, 1) },
		"same names":    func(s string) string { return strings.Replace(s, `"new":"job"`, `"new":"work"`, 1) },
		"config path":   func(s string) string { return strings.Replace(s, `"config":"`, `"config":"rel/`, 1) },
		"control char":  func(s string) string { return strings.Replace(s, `.yaml"`, `\n.yaml"`, 1) },
		"piece":         func(s string) string { return strings.Replace(s, `"upstream"`, `"../x"`, 1) },
		"backup id":     func(s string) string { return strings.Replace(s, `"backups":["`, `"backups":["../`, 1) },
		"unknown key":   func(s string) string { return strings.Replace(s, `{`, `{"extra":1,`, 1) },
		"second value":  func(s string) string { return s + `{}` },
		"extra brace":   func(s string) string { return s + `}` },
		"trailing text": func(s string) string { return s + ` x` },
		// Each half of the path check alone.
		"relative path": func(s string) string { return configValue.ReplaceAllString(s, `"config":"c.yaml"`) },
		"unclean path":  func(s string) string { return strings.Replace(s, `config.yaml"`, `./config.yaml"`, 1) },
	}
	for name, f := range bad {
		t.Run(name, func(t *testing.T) {
			x := newRename(t)
			x.interrupt("config")
			x.editRecord(f)
			before := x.snap()
			_, err := x.rename("work", "job")
			_, recErr := x.recover()
			for _, e := range []error{err, recErr} {
				if e == nil || !strings.Contains(e.Error(), "pending-rename.json is not a valid") {
					t.Errorf("err=%v", e)
				}
			}
			if x.snap() != before {
				t.Error("changed")
			}
		})
	}
	x := newRename(t)
	if err := os.MkdirAll(x.path("pending-rename.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := x.recover(); err == nil {
		t.Error("a directory as the record must block")
	}
}

func TestRenameReportsARecordThatCannotBeWritten(t *testing.T) {
	x := newRename(t)
	before := x.snap()
	setHook(t, func(s string) error {
		if s == "start" {
			// Something else takes the record path: the write must not replace it.
			wr(t, x.path("pending-rename.json"), "other")
		}
		return nil
	})
	if _, err := x.rename("work", "job"); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("err=%v", err)
	}
	if rd(t, x.path("pending-rename.json")) != "other" {
		t.Error("replaced")
	}
	removeAll(t, x.path("pending-rename.json"))
	if x.snap() != before {
		t.Error("changed")
	}
}

// Behaviour after a real sync: everything works under the new name.
func TestRenamedProfileKeepsStatusRestoreAndRetention(t *testing.T) {
	x := newT(t)
	cfgPath := x.writeConfig()
	rep, err := x.sync(SyncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	old := x.result(rep, "work")
	if old.BackupID == "" {
		t.Fatalf("%+v", old)
	}
	if err := backup.MarkUnfinished(x.state, "work", old.BackupID); err != nil {
		t.Fatal(err)
	}
	if _, err := RenameProfile(x.env, cfgPath, "work", "job"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath, x.home)
	if err != nil {
		t.Fatal(err)
	}
	st, err := Status(x.env, cfg, []string{"job"})
	if err != nil || st[0].LastSync == nil || st[0].LastSync.BackupID != old.BackupID || !slices.Equal(st[0].Unfinished, []string{old.BackupID}) || !slices.Contains(st[0].Backups, old.BackupID) {
		t.Fatalf("status=%+v err=%v", st, err)
	}
	pl, err := planRetention(x.env, "job", 0, nil, planOptions{Manual: true})
	if err != nil || pl.LastSync != old.BackupID || len(pl.Drop) != 0 {
		t.Errorf("retention=%+v err=%v", pl, err)
	}
	wr(t, x.workRoot+"/CLAUDE.md", "changed\n")
	if _, err := Restore(x.env, cfg, "job", old.BackupID); err != nil {
		t.Fatal(err)
	}
	if got := rd(t, x.workRoot+"/CLAUDE.md"); got != "old .claude-alt\n" {
		t.Errorf("restored %q", got)
	}
}

// caseInsensitive reports whether dir's file system takes two spellings for
// one entry.
func caseInsensitive(t *testing.T) bool {
	t.Helper()
	d := t.TempDir()
	wr(t, filepath.Join(d, "a"), "")
	return exists(filepath.Join(d, "A"))
}

// A config name edited by hand in case only leaves the history spelled the
// other way; renaming to that spelling still moves the manifests over.
func TestRenameToTheSpellingAlreadyOnDisk(t *testing.T) {
	if !caseInsensitive(t) {
		t.Skip("needs a case-insensitive file system")
	}
	x := newRename(t)
	wr(t, x.cfg, strings.Replace(rd(t, x.cfg), "name: work", "name: Work", 1))
	p := x.path("backups", "work", x.healthy, "manifest.json")
	wr(t, p, strings.Replace(rd(t, p), `"profile": "work"`, `"profile": "Work"`, 1))
	res, err := x.rename("Work", "work")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Backups, []string{x.healthy}) || !slices.Equal(res.Unreadable, []string{x.other}) || !res.LastSync {
		t.Errorf("result %+v", res)
	}
	if _, err := backup.Load(x.env.StateDir, "work", x.healthy); err != nil {
		t.Error(err)
	}
}

// A backup that already names the new spelling needs no change and no warning.
func TestRenameCaseOnlyDoesNotReportABackupThatIsFine(t *testing.T) {
	if !caseInsensitive(t) {
		t.Skip("needs a case-insensitive file system")
	}
	x := newRename(t)
	p := x.path("backups", "work", x.healthy, "manifest.json")
	wr(t, p, strings.Replace(rd(t, p), `"profile": "work"`, `"profile": "Work"`, 1))
	res, err := x.rename("work", "Work")
	if err != nil || !slices.Equal(res.Unreadable, []string{x.other}) {
		t.Errorf("result %+v err=%v", res, err)
	}
}

func TestRenameCaseOnlyRefusesARealSecondSpelling(t *testing.T) {
	if caseInsensitive(t) {
		t.Skip("needs a case-sensitive file system")
	}
	x := newRename(t)
	wr(t, x.path("upstream", "Work", "s"), "")
	before := x.snap()
	if _, err := x.rename("work", "Work"); err == nil || !strings.Contains(err.Error(), "already exists") || x.snap() != before {
		t.Errorf("err=%v", err)
	}
}

// Two profiles that differ only in case share their history where the file
// system ignores case; moving it would take it from the other one.
func TestRenameRefusesHistorySharedWithAnotherProfile(t *testing.T) {
	x := newRename(t)
	wr(t, x.cfg, rd(t, x.cfg)+fmt.Sprintf("  - name: WORK\n    root: '%s'\n", filepath.Join(x.env.Home, "u")))
	before := x.snap()
	_, err := x.rename("work", "job")
	if !caseInsensitive(t) {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "share") || x.snap() != before {
		t.Errorf("err=%v", err)
	}
}

// A real failure, not an injected one: the config cannot be replaced.
func TestRenameUndoesWhenTheConfigCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a directory that refuses new files")
	}
	x := newRename(t)
	before := x.snap()
	d := filepath.Dir(x.cfg)
	setHook(t, func(s string) error {
		if s == "config" {
			return os.Chmod(d, 0o500)
		}
		return nil
	})
	t.Cleanup(func() { _ = os.Chmod(d, 0o700) })
	// The state directory lies below d and stays writable itself.
	_, err := x.rename("work", "job")
	if err == nil || !strings.Contains(err.Error(), "everything is back under work") {
		t.Fatalf("err=%v", err)
	}
	if err := os.Chmod(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if x.snap() != before || x.pending() {
		t.Error("not undone")
	}
}

// Real failures of each kind of step, and of undoing them.
func TestRenameRealFailures(t *testing.T) {
	sabotage := func(t *testing.T, x *rfx, at string, f func()) {
		setHook(t, func(s string) error {
			if s == at {
				f()
			}
			return nil
		})
	}
	t.Run("destination appears", func(t *testing.T) {
		x := newRename(t)
		sabotage(t, x, "move upstream", func() { wr(t, x.path("upstream", "job", "s"), "") })
		_, err := x.rename("work", "job")
		// The undo leaves what it did not create.
		if err == nil || !exists(x.path("backups", "work")) || !exists(x.path("upstream", "work")) || !exists(x.path("upstream", "job", "s")) {
			t.Errorf("err=%v", err)
		}
	})
	t.Run("manifest changes under it", func(t *testing.T) {
		x := newRename(t)
		sabotage(t, x, "manifest "+x.healthy, func() { wr(t, x.path("backups", "job", x.healthy, "manifest.json"), "{") })
		if _, err := x.rename("work", "job"); err == nil || !strings.Contains(err.Error(), "corrupt") {
			t.Errorf("err=%v", err)
		}
		if !exists(x.path("backups", "work")) || !x.pending() {
			t.Error("the folders go back, and the record stays for what could not be undone")
		}
	})
	t.Run("a backup deleted by hand", func(t *testing.T) {
		x := newRename(t)
		x.interrupt("config")
		removeAll(t, x.path("backups", "job", x.healthy))
		if _, err := x.recover(); err != nil {
			t.Error(err)
		}
	})
	t.Run("state turns into a link before the undo", func(t *testing.T) {
		x := newRename(t)
		target := t.TempDir()
		setHook(t, func(s string) error {
			if s == "config" {
				removeAll(t, x.path("backups"))
				testutil.DirLink(t, target, x.path("backups"))
				return errors.New("boom")
			}
			return nil
		})
		if _, err := x.rename("work", "job"); err == nil || !strings.Contains(err.Error(), "undoing it failed too") || !strings.Contains(err.Error(), "link") {
			t.Errorf("err=%v", err)
		}
		if !x.pending() {
			t.Error("no record")
		}
	})
}

// A record file that shows up under the new name mid-run must neither be
// overwritten nor replace the original during the undo.
func TestRenameNeverOverwritesStateThatAppearsMidway(t *testing.T) {
	for _, at := range []string{"move last-sync", "config"} {
		t.Run(at, func(t *testing.T) {
			x := newRename(t)
			mine := rd(t, x.path("last-sync", "work.json"))
			setHook(t, func(s string) error {
				if s != at {
					return nil
				}
				if at == "move last-sync" {
					wr(t, x.path("last-sync", "job.json"), "foreign")
					return nil
				}
				wr(t, x.path("last-sync", "work.json"), "foreign")
				return errors.New("boom")
			})
			if _, err := x.rename("work", "job"); err == nil {
				t.Fatal("no error")
			}
			a, b := rd(t, x.path("last-sync", "work.json")), rd(t, x.path("last-sync", "job.json"))
			if !(a == mine && b == "foreign") && !(a == "foreign" && b == mine) {
				t.Errorf("a file was overwritten: work=%q job=%q", a, b)
			}
		})
	}
}

// unreadable takes the permission to read p away until the returned func.
func unreadable(t *testing.T, p string) func() {
	t.Helper()
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file that cannot be read")
	}
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	back := func() { _ = os.Chmod(p, 0o600) }
	t.Cleanup(back)
	return back
}

func TestRenameRefusesAManifestItCannotRead(t *testing.T) {
	x := newRename(t)
	before := x.snap()
	back := unreadable(t, x.path("backups", "work", x.healthy, "manifest.json"))
	_, err := x.rename("work", "job")
	back()
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("err=%v", err)
	}
	if x.snap() != before || x.pending() {
		t.Error("changed")
	}
}

// A backup without a manifest, or a file among the backups, is not a read error.
func TestRenameMovesAMissingManifestAndReportsIt(t *testing.T) {
	x := newRename(t)
	removeAll(t, x.path("backups", "work", x.other, "manifest.json"))
	wr(t, x.path("backups", "work", "note"), "n")
	res, err := x.rename("work", "job")
	if err != nil || !slices.Equal(res.Unreadable, []string{x.other}) {
		t.Errorf("res=%+v err=%v", res, err)
	}
}

// The way back cannot read it either: the folders return and the record stays.
func TestRenameGoesBackWhenAManifestCannotBeReadMidway(t *testing.T) {
	x := newRename(t)
	before := x.snap()
	reached := false
	setHook(t, func(s string) error {
		if s == "manifest "+x.healthy && !reached {
			reached = true
			unreadable(t, x.path("backups", "job", x.healthy, "manifest.json"))
		}
		return nil
	})
	_, err := x.rename("work", "job")
	if !reached {
		t.Fatal("the step was not reached")
	}
	p := x.path("backups", "work", x.healthy, "manifest.json")
	if err == nil || !strings.Contains(err.Error(), "undoing it failed too") || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("err=%v", err)
	}
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if !x.pending() || exists(x.path("backups", "job")) || exists(x.path("upstream", "job")) {
		t.Error("the folders did not return, or the record is gone")
	}
	if _, err := x.rename("work", "job"); err != nil {
		t.Fatal(err)
	}
	x.assertRenamed(before, "work", "job")
}

// The record must pass its own check, so a path it cannot hold is refused.
func TestRenameRefusesAConfigPathTheRecordCannotHold(t *testing.T) {
	for _, dir := range []string{"a\nb", "a\tb", "a\xffb"} {
		x := newRename(t)
		p := filepath.Join(t.TempDir(), dir, "config.yaml")
		if !strings.Contains(dir, "\xff") { // not every file system takes these bytes
			if runtime.GOOS == "windows" {
				continue
			}
			wr(t, p, rd(t, x.cfg))
		}
		x.cfg, p = p, x.cfg
		setHook(t, func(string) error { t.Errorf("%q: a step ran", dir); return errors.New("stop") })
		_, err := x.rename("work", "job")
		refused := err != nil && strings.Contains(err.Error(), "config path")
		// Windows turns the invalid byte into U+FFFD before any check can see
		// it, so there the refusal is that no config has that name.
		if runtime.GOOS == "windows" && strings.Contains(dir, "\xff") {
			refused = errors.Is(err, fs.ErrNotExist)
		}
		if !refused {
			t.Errorf("%q: err=%v", dir, err)
		}
		if x.pending() {
			t.Errorf("%q: a record was left", dir)
		}
	}
}

// The state directory itself may be a link; only links inside it are refused.
func TestRenameWithALinkedStateDirectory(t *testing.T) {
	x := newRename(t)
	link := filepath.Join(t.TempDir(), "state")
	testutil.DirLink(t, x.env.StateDir, link)
	x.env.StateDir = link
	if _, err := x.rename("work", "job"); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Load(link, "job", x.healthy); err != nil {
		t.Error(err)
	}
}

// Going back is renaming back: with a config in kunshi's formatting, the state
// tree and the config end exactly as they started.
func TestRenameThereAndBackChangesNothing(t *testing.T) {
	for _, other := range []string{"job", "Work"} {
		t.Run(other, func(t *testing.T) {
			x := newRename(t)
			if err := backup.MarkUnfinished(x.env.StateDir, "work", x.healthy); err != nil {
				t.Fatal(err)
			}
			wr(t, x.path("upstream", "work", "pending-blocks.json"), `{"blocks":["a"],"text":null}`)
			wr(t, x.path("gentle-ai-home", "work", "backups", "1", "manifest.json"), `{"own":true}`)
			before := x.snap()
			if _, err := x.rename("work", other); err != nil {
				t.Fatal(err)
			}
			if x.snap() == before {
				t.Fatal("nothing moved")
			}
			if _, err := x.rename(other, "work"); err != nil {
				t.Fatal(err)
			}
			if after := x.snap(); after != before {
				t.Errorf("after:\n%s\nbefore:\n%s", after, before)
			}
		})
	}
}

// A profile that differs only in case but has no history of its own on disk
// does not stand in the way of renaming another one.
func TestRenameIgnoresACaseVariantWithoutSharedHistory(t *testing.T) {
	x := newRename(t)
	wr(t, x.cfg, rd(t, x.cfg)+fmt.Sprintf("  - name: PERSONAL\n    root: '%s'\n", filepath.Join(x.env.Home, "u")))
	if _, err := x.rename("personal", "home"); err != nil {
		t.Error(err)
	}
}

// chmod changes a mode until the end of the test, or until the returned func.
func chmod(t *testing.T, p string, mode os.FileMode) func() {
	t.Helper()
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs permissions that are enforced")
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	back := func() { _ = os.Chmod(p, st.Mode().Perm()) }
	t.Cleanup(back)
	return back
}

func TestRenameRefusesHistoryItCannotLookAt(t *testing.T) {
	for name, c := range map[string]struct {
		dir  []string
		mode os.FileMode
	}{
		"a folder of backups that cannot be listed": {[]string{"backups", "work"}, 0o300},
		"a parent that cannot be searched":          {[]string{"last-sync"}, 0o600},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRename(t)
			before := x.snap()
			back := chmod(t, x.path(c.dir...), c.mode)
			_, err := x.rename("work", "job")
			back()
			if err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("err=%v", err)
			}
			if x.snap() != before || x.pending() {
				t.Error("changed")
			}
		})
	}
}

// A move that the system refuses undoes the ones before it.
func TestRenameUndoesWhenAMoveFails(t *testing.T) {
	x := newRename(t)
	before := x.snap()
	var back func()
	setHook(t, func(s string) error {
		if s == "move last-sync" && back == nil {
			back = chmod(t, x.path("last-sync"), 0o500)
		}
		return nil
	})
	_, err := x.rename("work", "job")
	if back == nil {
		t.Fatal("the step was not reached")
	}
	back()
	if err == nil || !strings.Contains(err.Error(), "everything is back under work") {
		t.Errorf("err=%v", err)
	}
	if x.snap() != before || x.pending() {
		t.Error("not undone")
	}
}

func TestRecoveryRefusesARecordItCannotRead(t *testing.T) {
	x := newRename(t)
	x.interrupt("config")
	chmod(t, x.path("pending-rename.json"), 0)
	if _, err := x.recover(); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("err=%v", err)
	}
}
