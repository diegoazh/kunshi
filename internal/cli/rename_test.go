package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/engine"
	"github.com/diegoazh/kunshi/internal/runlock"
)

func (x *fx) putState(rel, content string) string {
	x.t.Helper()
	p := filepath.Join(x.dir, "state", filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		x.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		x.t.Fatal(err)
	}
	return p
}

func TestProfileRenameReportsWhatMoved(t *testing.T) {
	x := newFx(t)
	x.putState("last-sync/personal.json", "{}")
	x.putState("upstream/personal/native-source.md", "u")
	x.putState("gentle-ai-home/personal/state.json", "{}")
	x.putState("backups/personal/20260101T000000Z/manifest.json", `{"version":1,"id":"20260101T000000Z","profile":"personal"}`)
	x.putState("backups/personal/20260102T000000Z/manifest.json", "{")
	code, out, errOut := x.run("profile", "rename", "personal", "main", "--config", x.cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "stdout", out,
		"renamed profile personal to main",
		"moved: 2 backups, last sync record, gentle-ai home, upstream records\n",
		"backup 20260102T000000Z has a corrupt or mismatched manifest; it moved unchanged")
	if c := x.load(x.cfg); !eq(names(c), "main") || !c.Profiles[0].Default {
		t.Errorf("profiles=%+v", c.Profiles)
	}
	if code, out, errOut := x.run("profile", "rename", "--config", x.cfg, "main", "solo"); code != ExitOK {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestProfileRenameOfANeverSyncedProfile(t *testing.T) {
	x := newFx(t)
	code, out, _ := x.run("profile", "rename", "personal", "main", "--config", x.cfg)
	if code != ExitOK || !strings.Contains(out, "no history to move") {
		t.Errorf("code=%d out=%q", code, out)
	}
}

func TestProfileRenameErrors(t *testing.T) {
	x := newFx(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "OLD and NEW are required"},
		{[]string{"personal"}, "OLD and NEW are required"},
		{[]string{"a", "b", "c"}, `unexpected argument "c"`},
		{[]string{"nope", "b"}, `unknown profile "nope"`},
		{[]string{"--bogus"}, "flag provided but not defined"},
	} {
		code, _, errOut := x.run(append([]string{"profile", "rename", "--config", x.cfg}, c.args...)...)
		if code != ExitError || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: code=%d err=%q", c.args, code, errOut)
		}
	}
	if code, _, errOut := x.run("profile", "rename", "a", "b", "--config", x.newCfg()); code != ExitError || !strings.Contains(errOut, "kunshi init") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	if code, out, _ := x.run("profile", "rename", "-h"); code != ExitOK || !strings.Contains(out, "usage of profile rename:") {
		t.Errorf("code=%d out=%q", code, out)
	}
	_, out, _ := x.run("help")
	has(t, "usage", out, "kunshi profile rename OLD NEW [--config PATH]")
	_, out, _ = x.run("profile", "help")
	has(t, "actions", out, "rename")
	l, err := runlock.Acquire(x.dir + "/state")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	before := x.read(x.cfg)
	if code, _, errOut := x.run("profile", "rename", "personal", "main", "--config", x.cfg); code != ExitError || !strings.Contains(errOut, "kunshi is already running") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	if x.read(x.cfg) != before {
		t.Error("changed")
	}
}

// pend leaves the record of an interrupted rename of personal to main.
func (x *fx) pend(pieces ...string) {
	x.t.Helper()
	data, err := json.Marshal(map[string]any{"version": 1, "old": "personal", "new": "main", "config": filepath.Clean(x.cfg), "pieces": append([]string{}, pieces...), "backups": []string{}})
	if err != nil {
		x.t.Fatal(err)
	}
	x.putState("pending-rename.json", string(data))
}

const (
	undoneLine  = "a rename of personal to main was interrupted; it was undone"
	settledLine = "a rename of personal to main was interrupted after it took effect; its record was removed"
)

// changing are commands that take the run lock and change things.
func (x *fx) changing() [][]string {
	return [][]string{
		{"sync"},
		{"restore", "--profile", "personal", "--backup", "x"},
		{"accept", "--profile", "personal"},
		{"backup", "prune", "--yes"},
		{"profile", "add", "w", "--root", x.home + "/.claude-work"},
		{"profile", "discover", "--yes"},
		{"profile", "remove", "personal"},
		{"profile", "rename", "personal", "other"},
	}
}

func (x *fx) pending() bool {
	_, err := os.Lstat(filepath.Join(x.dir, "state", "pending-rename.json"))
	return err == nil
}

func TestEveryChangingCommandRecoversFirst(t *testing.T) {
	for i := range newFx(t).changing() {
		x := newFx(t)
		x.withMarkers()
		x.install(".claude-work", "settings.json")
		x.putState("last-sync/main.json", "{}")
		x.pend("last-sync")
		args := x.changing()[i]
		_, out, errOut := x.run(append(args, "--config", x.cfg)...)
		if !strings.HasPrefix(out, undoneLine+"\n") || x.pending() || strings.Contains(errOut, "rename of") {
			t.Errorf("%v: out=%q err=%q", args, out, errOut)
		}
		if strings.Count(out, undoneLine) != 1 {
			t.Errorf("%v: %q", args, out)
		}
		if _, err := os.Lstat(filepath.Join(x.dir, "state", "last-sync", "main.json")); err == nil {
			t.Errorf("%v: the history stayed under the new name", args)
		}
	}
}

func TestReadOnlyCommandsDoNotRecover(t *testing.T) {
	x := newFx(t)
	x.withMarkers()
	x.putState("last-sync/main.json", "{}")
	x.pend("last-sync")
	for _, args := range [][]string{{"status"}, {"profile", "list"}, {"sync", "--dry-run"}, {"backup", "prune", "--dry-run"}} {
		code, out, errOut := x.run(append(args, "--config", x.cfg)...)
		if code == ExitError || strings.Contains(out+errOut, "rename") || !x.pending() {
			t.Errorf("%v: code=%d out=%q err=%q", args, code, out, errOut)
		}
	}
	if _, err := os.Lstat(filepath.Join(x.dir, "state", "last-sync", "main.json")); err != nil {
		t.Error("the state changed")
	}
}

func TestEveryChangingCommandRefusesWhenRecoveryCannot(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(x *fx)
		want    string
	}{
		"invalid record": {func(x *fx) { x.putState("pending-rename.json", "{") }, "is not a valid pending rename record"},
		"another config": {func(x *fx) {
			x.pend()
			other := filepath.Join(x.dir, "other.yaml")
			if err := os.WriteFile(other, []byte(x.read(x.cfg)), 0o600); err != nil {
				x.t.Fatal(err)
			}
			x.cfg = other
		}, "was started with --config "},
		"state under both names": {func(x *fx) {
			x.putState("last-sync/main.json", "{}")
			x.putState("last-sync/personal.json", "{}")
			x.pend("last-sync")
		}, "could not be undone"},
	} {
		x := newFx(t)
		x.withMarkers()
		x.install(".claude-work", "settings.json")
		c.prepare(x)
		before := x.read(x.cfg)
		for _, args := range x.changing() {
			code, out, errOut := x.run(append(args, "--config", x.cfg)...)
			if code != ExitError || !strings.Contains(errOut, c.want) || !x.pending() {
				t.Errorf("%s %v: code=%d out=%q err=%q", name, args, code, out, errOut)
			}
		}
		if x.read(x.cfg) != before || x.md() != claudeMD {
			t.Errorf("%s: something changed", name)
		}
	}
}

// synced is a profile with real history: a sync, plus the other records.
func synced(t *testing.T) (x *fx, backupID string) {
	t.Helper()
	x = newFx(t)
	x.withMarkers()
	if code, out, errOut := x.run("sync", "--config", x.cfg); code != ExitOK {
		t.Fatalf("%s%s", out, errOut)
	}
	x.putState("upstream/personal/native-source.md", "u")
	x.putState("gentle-ai-home/personal/state.json", "{}")
	ents, err := os.ReadDir(filepath.Join(x.dir, "state", "backups", "personal"))
	if err != nil || len(ents) != 1 {
		t.Fatal(ents, err)
	}
	return x, ents[0].Name()
}

func (x *fx) kill(at string, args ...string) {
	x.t.Helper()
	old := engine.RenameHook
	engine.RenameHook = func(s string) error {
		if s == at {
			panic("killed")
		}
		return nil
	}
	defer func() {
		engine.RenameHook = old
		if recover() == nil {
			x.t.Fatalf("%s: not interrupted", at)
		}
	}()
	x.run(append(args, "--config", x.cfg)...)
}

func TestAKilledRenameThenAnyOfSyncRestoreOrRename(t *testing.T) {
	_, id := synced(t)
	for _, at := range []string{"start", "move backups", "move last-sync", "move gentle-ai-home", "move upstream", "manifest " + id, "config", "record"} {
		for _, next := range []string{"sync", "restore", "rename"} {
			t.Run(at+" then "+next, func(t *testing.T) {
				x, id := synced(t)
				x.kill(at, "profile", "rename", "personal", "main")
				args := map[string][]string{
					"sync":    {"sync"},
					"restore": {"restore", "--profile", "personal", "--backup", id},
					"rename":  {"profile", "rename", "personal", "main"},
				}[next]
				code, out, errOut := x.run(append(args, "--config", x.cfg)...)
				name := "personal"
				switch at {
				case "start":
					if strings.Contains(out, "interrupted") {
						t.Errorf("out=%q", out)
					}
				case "record":
					name = "main"
					has(t, "stdout", out, settledLine)
				default:
					has(t, "stdout", out, undoneLine)
				}
				switch {
				case at == "record" && next != "sync": // personal is gone: the rename took effect
					if code != ExitError || !strings.Contains(errOut, `unknown profile "personal"`) {
						t.Errorf("code=%d err=%q", code, errOut)
					}
				case code != ExitOK:
					t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
				case next == "rename":
					name = "main"
				}
				if x.pending() {
					t.Error("the record stayed")
				}
				for _, p := range []string{"backups/" + name + "/" + id + "/manifest.json", "last-sync/" + name + ".json", "upstream/" + name, "gentle-ai-home/" + name} {
					if _, err := os.Lstat(filepath.Join(x.dir, "state", filepath.FromSlash(p))); err != nil {
						t.Error(err)
					}
				}
				if code, out, errOut := x.run("restore", "--profile", name, "--backup", id, "--config", x.cfg); code != ExitOK {
					t.Errorf("old backup under %s: %q %q", name, out, errOut)
				}
			})
		}
	}
}

func TestAKillDuringRecoveryThenAnotherCommand(t *testing.T) {
	x, id := synced(t)
	x.kill("config", "profile", "rename", "personal", "main")
	x.kill("move gentle-ai-home", "sync")
	x.kill("manifest "+id, "backup", "prune", "--yes")
	code, out, errOut := x.run("restore", "--profile", "personal", "--backup", id, "--config", x.cfg)
	if code != ExitOK || x.pending() {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	has(t, "stdout", out, undoneLine)
}

// Discovery does not ask questions whose answers could not be saved.
func TestDiscoveryRecoversOrRefusesBeforeItAsks(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	x.putState("pending-rename.json", "{")
	x.tty, x.stdin = true, "y\n\n"
	code, out, errOut := x.run("profile", "discover", "--config", x.cfg)
	if code != ExitError || strings.Contains(out, "[Y/n]") || !strings.Contains(errOut, "not a valid") {
		t.Errorf("code=%d out=%q err=%q", code, out, errOut)
	}
}

// afterFirstRead runs f between a command's first read of the config and its
// taking of the run lock.
func afterFirstRead(t *testing.T, f func()) {
	t.Helper()
	old := acquireRunLock
	t.Cleanup(func() { acquireRunLock = old })
	acquireRunLock = func(dir string) (*runlock.Lock, error) {
		acquireRunLock = old
		f()
		return old(dir)
	}
}

func TestARenameThatFinishesBeforeTheLockIsSeen(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"sync"}, "main: ok"},
		{[]string{"sync", "--profile", "personal"}, `unknown profile "personal"`},
		{[]string{"restore", "--profile", "personal", "--backup", "x"}, `unknown profile "personal"`},
	} {
		x := newFx(t)
		x.withMarkers()
		x.putState("last-sync/personal.json", "{}")
		afterFirstRead(t, func() {
			if code, _, errOut := x.run("profile", "rename", "personal", "main", "--config", x.cfg); code != ExitOK {
				t.Fatal(errOut)
			}
		})
		_, out, errOut := x.run(append(c.args, "--config", x.cfg)...)
		if !strings.Contains(out+errOut, c.want) {
			t.Errorf("%v: out=%q err=%q", c.args, out, errOut)
		}
		for _, rel := range []string{"backups/personal", "last-sync/personal.json", "upstream/personal"} {
			if _, err := os.Lstat(filepath.Join(x.dir, "state", rel)); err == nil {
				t.Errorf("%v: %s was recreated", c.args, rel)
			}
		}
	}
}

func TestAConfigThatBreaksBeforeTheLockIsReported(t *testing.T) {
	x := newFx(t)
	afterFirstRead(t, func() {
		if err := os.WriteFile(x.cfg, []byte("nope: 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	if code, _, errOut := x.run("sync", "--config", x.cfg); code != ExitError || !strings.HasPrefix(errOut, "config: ") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
}

// The config is read before the lock too, so what is wrong with it is said even
// while another run holds it.
func TestABadConfigIsReportedBeforeAHeldLock(t *testing.T) {
	x := newFx(t)
	invalid := filepath.Join(x.dir, "invalid.yaml")
	if err := os.WriteFile(invalid, []byte("nope: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := runlock.Acquire(x.dir + "/state")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	for _, cfg := range []string{x.newCfg(), invalid} {
		for _, args := range [][]string{{"sync"}, {"restore", "--profile", "personal", "--backup", "x"}, {"accept", "--profile", "personal"}} {
			code, _, errOut := x.run(append(args, "--config", cfg)...)
			if code != ExitError || !strings.HasPrefix(errOut, "config: ") || strings.Contains(errOut, "kunshi is already running") {
				t.Errorf("%v %s: code=%d err=%q", args, filepath.Base(cfg), code, errOut)
			}
		}
	}
}

// A config edited by hand to the new name after a kill: the rename counts as
// taken effect, so the rest of the history follows before the record goes.
func TestAnEditedConfigAfterAKillCompletesTheRename(t *testing.T) {
	x, id := synced(t)
	x.kill("move gentle-ai-home", "profile", "rename", "personal", "main")
	if err := os.WriteFile(x.cfg, []byte(strings.Replace(x.read(x.cfg), "name: personal", "name: main", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := x.run("sync", "--config", x.cfg)
	if code != ExitOK || x.pending() {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	has(t, "stdout", out, settledLine)
	for _, p := range []string{"backups/main/" + id + "/manifest.json", "last-sync/main.json", "upstream/main", "gentle-ai-home/main"} {
		if _, err := os.Lstat(filepath.Join(x.dir, "state", filepath.FromSlash(p))); err != nil {
			t.Error(err)
		}
	}
	for _, p := range []string{"backups/personal", "last-sync/personal.json", "upstream/personal", "gentle-ai-home/personal"} {
		if _, err := os.Lstat(filepath.Join(x.dir, "state", filepath.FromSlash(p))); err == nil {
			t.Errorf("%s stayed", p)
		}
	}
	if code, out, errOut := x.run("restore", "--profile", "main", "--backup", id, "--config", x.cfg); code != ExitOK {
		t.Errorf("old backup: %q %q", out, errOut)
	}
}
