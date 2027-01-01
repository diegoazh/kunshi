package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	_ "github.com/diegoazh/kunshi/internal/agents/all"
	"github.com/diegoazh/kunshi/internal/engine"
	"github.com/diegoazh/kunshi/internal/fakega"
	"github.com/diegoazh/kunshi/internal/runlock"
)

func TestMain(m *testing.M) {
	fakega.MaybeRun()
	os.Exit(m.Run())
}

const claudeMD = "<!-- core -->\nmine\n<!-- /core -->\n<!-- gentle-ai:persona -->\np\n<!-- /gentle-ai:persona -->\n"

type fx struct {
	t              *testing.T
	dir, home, cfg string
	environ        map[string]string
	stdin          string    // what the user types
	stdinReader    io.Reader // when set, stdin comes from here instead
	tty            bool      // whether stdin is a terminal
	onPath         string    // what LookPath finds for gentle-ai ("" for nothing)
	raw            *rawState // when set, stdout is a terminal that can read keys
	flush          func()    // drops what was typed before a question
}

type rawState struct{ entered, restored int }

func newFx(t *testing.T) *fx {
	t.Helper()
	d := t.TempDir()
	x := &fx{t: t, dir: d, home: d + "/home", environ: map[string]string{}}
	put := func(p, c string, mode os.FileMode) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), mode); err != nil {
			t.Fatal(err)
		}
	}
	bin := fakega.Install(t, d+"/bin")
	put(d+"/claude.md", claudeMD, 0o644)
	put(x.home+"/.claude/CLAUDE.md", "old\n", 0o644)
	x.cfg = d + "/config.yaml"
	put(x.cfg, `gentle_ai: `+bin+`
profiles:
  - name: personal
    root: `+x.home+`/.claude
    default: true
    post_rules:
      claude_md:
        keep_blocks: [core]
        drop_blocks: [gentle-ai:persona]
        first_block: core
`, 0o644)
	x.environ[fakega.EnvMarker] = "1"
	x.environ["FAKE_INSTR"] = d + "/claude.md"
	x.environ["PATH"] = os.Getenv("PATH")
	return x
}

func (x *fx) run(args ...string) (int, string, string) {
	x.t.Helper()
	rt := Runtime{Env: engine.Env{Home: x.home, StateDir: x.dir + "/state", TempDir: x.dir, Now: func() time.Time { return time.Date(2026, 12, 3, 19, 0, 0, 0, time.UTC) }}}
	for k, v := range x.environ {
		rt.Env.Environ = append(rt.Env.Environ, k+"="+v)
	}
	rt.Stdin = strings.NewReader(x.stdin)
	if x.stdinReader != nil {
		rt.Stdin = x.stdinReader
	}
	rt.StdinIsTerminal = func() bool { return x.tty }
	if state := x.raw; state != nil {
		rt.RawMode = func() (func(), error) {
			state.entered++
			return func() { state.restored++ }, nil
		}
	}
	rt.FlushInput = x.flush
	rt.LookPath = func(name string) (string, error) {
		if x.onPath == "" {
			return "", exec.ErrNotFound
		}
		return x.onPath, nil
	}
	var out, errw bytes.Buffer
	code := Run(context.Background(), args, rt, &out, &errw)
	return code, out.String(), errw.String()
}

func (x *fx) md() string {
	b, _ := os.ReadFile(x.home + "/.claude/CLAUDE.md")
	return string(b)
}

func TestHelpDocumentsCommandsAndExitCodes(t *testing.T) {
	x := newFx(t)
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		code, out, _ := x.run(args...)
		if code != 0 {
			t.Errorf("%v: code %d", args, code)
		}
		for _, w := range []string{"sync [--profile NAME ...] [--dry-run] [--config PATH]", "status [--profile NAME ...]", "restore --profile NAME --backup ID", "accept --profile NAME", "0  ok", "1  error", "2  status only"} {
			if !strings.Contains(out, w) {
				t.Errorf("%v: help lacks %q", args, w)
			}
		}
	}
}

func TestUsageErrors(t *testing.T) {
	x := newFx(t)
	for _, args := range [][]string{{}, {"bogus"}, {"sync", "--nope"}, {"sync", "extra"}, {"restore", "--profile", "personal"}, {"restore", "--backup", "x"}, {"accept"}, {"accept", "--profile", "a", "--profile", "b"}} {
		code, _, errw := x.run(args...)
		if code != 1 || errw == "" {
			t.Errorf("%v: code=%d stderr=%q", args, code, errw)
		}
	}
	if code, out, _ := x.run("sync", "--help"); code != 0 || !strings.Contains(out, "--dry-run") {
		t.Errorf("sync --help: %d %q", code, out)
	}
}

func TestSyncOKExitZeroAndReport(t *testing.T) {
	x := newFx(t)
	code, out, errw := x.run("sync", "--verbose", "--config", x.cfg)
	if code != 0 {
		t.Fatalf("code=%d\n%s\n%s", code, out, errw)
	}
	for _, w := range []string{"gentle-ai 9.9.9", "personal", "instruction_file: rewrote", "summary: personal ok"} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
	if strings.Contains(x.md(), "persona") {
		t.Error("not filtered")
	}
}

// withMarkers gives the profile a CLAUDE.md the filter can run on without a
// real sync (a dry-run writes nothing, so the fake gentle-ai adds nothing).
func (x *fx) withMarkers() {
	x.t.Helper()
	if err := os.WriteFile(x.home+"/.claude/CLAUDE.md", []byte(claudeMD), 0o644); err != nil {
		x.t.Fatal(err)
	}
}

func TestSyncDefaultConfigPathIsUnderHome(t *testing.T) {
	x := newFx(t)
	x.withMarkers()
	data, _ := os.ReadFile(x.cfg)
	os.MkdirAll(x.home+"/.config/kunshi", 0o755)
	os.WriteFile(x.home+"/.config/kunshi/config.yaml", data, 0o644)
	if code, out, errw := x.run("sync", "--dry-run"); code != 0 {
		t.Fatalf("code=%d\n%s\n%s", code, out, errw)
	}
}

func TestSyncNoticesAreOptionalAndAcceptStopsThem(t *testing.T) {
	x := newFx(t)
	os.WriteFile(x.dir+"/claude.md", []byte(claudeMD+"<!-- gentle-ai:new -->\nn\n<!-- /gentle-ai:new -->\n"), 0o644)
	code, out, _ := x.run("sync", "--config", x.cfg)
	if code != 0 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	for _, w := range []string{"personal: ok\n", "\n1 thing to review: kunshi review\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
	for _, w := range []string{"backup ", "verify: ok", "summary:", "== personal ==", "gentle-ai:new"} {
		if strings.Contains(out, w) {
			t.Errorf("short output must not show %q:\n%s", w, out)
		}
	}
	code, out, _ = x.run("status", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, " to review: kunshi review") {
		t.Errorf("status: code=%d\n%s", code, out)
	}
	code, out, errw := x.run("accept", "--profile", "personal", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "accepted: instruction_file keep_blocks += gentle-ai:new") {
		t.Fatalf("accept: code=%d\n%s\n%s", code, out, errw)
	}
	if code, out, _ := x.run("sync", "--config", x.cfg); code != 0 || strings.Contains(out, "to review") {
		t.Fatalf("after accept: code=%d\n%s", code, out)
	}
}

func TestSyncVerboseShowsEveryStep(t *testing.T) {
	x := newFx(t)
	code, out, _ := x.run("sync", "--verbose", "--config", x.cfg)
	for _, w := range []string{"== personal ==", "  backup ", "verify: ok", "status: ok", "summary: personal ok"} {
		if code != 0 || !strings.Contains(out, w) {
			t.Errorf("code=%d, output lacks %q:\n%s", code, w, out)
		}
	}
}

func TestSyncFailureExitOne(t *testing.T) {
	x := newFx(t)
	x.environ["FAKE_PARTIAL"] = "1"
	code, out, _ := x.run("sync", "--config", x.cfg)
	if code != 1 || !strings.Contains(out, "FAILED") || !strings.Contains(out, "boom") || !strings.Contains(out, "restored profile") {
		t.Fatalf("code=%d\n%s", code, out)
	}
	if x.md() != "old\n" {
		t.Error("not restored")
	}
}

func TestSyncPrecheckErrorsExitOne(t *testing.T) {
	x := newFx(t)
	if code, _, errw := x.run("sync", "--config", x.dir+"/missing.yaml"); code != 1 || !strings.Contains(errw, "config") {
		t.Errorf("missing config: %d %q", code, errw)
	}
	if code, _, errw := x.run("sync", "--config", x.cfg, "--profile", "nope"); code != 1 || !strings.Contains(errw, `"nope"`) {
		t.Errorf("unknown profile: %d %q", code, errw)
	}
	os.WriteFile(x.cfg, []byte("bogus: true\n"), 0o644)
	if code, _, errw := x.run("status", "--config", x.cfg); code != 1 || errw == "" {
		t.Errorf("invalid config: %d %q", code, errw)
	}
}

func TestStatusAndRestore(t *testing.T) {
	x := newFx(t)
	x.run("sync", "--config", x.cfg)
	code, out, errw := x.run("status", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "last sync") || !strings.Contains(out, "gentle-ai 9.9.9") || !strings.Contains(out, "no drift") || !strings.Contains(out, "20261203T190000Z") {
		t.Fatalf("status: code=%d\n%s\n%s", code, out, errw)
	}
	code, out, errw = x.run("restore", "--profile", "personal", "--backup", "20261203T190000Z", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "restored") || x.md() != "old\n" {
		t.Fatalf("restore: code=%d md=%q\n%s\n%s", code, x.md(), out, errw)
	}
	if code, _, errw := x.run("restore", "--profile", "personal", "--backup", "nope", "--config", x.cfg); code != 1 || errw == "" {
		t.Errorf("bad backup id: %d %q", code, errw)
	}
	// Drift is reported and exits 2.
	os.WriteFile(x.home+"/.claude/CLAUDE.md", []byte(claudeMD), 0o644)
	if code, out, _ := x.run("status", "--config", x.cfg); code != 2 || !strings.Contains(out, `drift: CLAUDE.md has the instructions "persona" again`) {
		t.Errorf("drift: %d\n%s", code, out)
	}
}

func TestDefaultRuntimeUsesHomeAndXDGState(t *testing.T) {
	h, x, st := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("KUNSHI_STATE_DIR", "")
	rt, err := DefaultRuntime()
	if err != nil || rt.Env.Home != h || rt.Env.StateDir != filepath.Join(h, ".local", "state", "kunshi") {
		t.Fatalf("rt=%+v err=%v", rt.Env, err)
	}
	t.Setenv("XDG_STATE_HOME", x)
	if rt, _ := DefaultRuntime(); rt.Env.StateDir != filepath.Join(x, "kunshi") {
		t.Errorf("state=%s", rt.Env.StateDir)
	}
	t.Setenv("KUNSHI_STATE_DIR", st)
	if rt, _ := DefaultRuntime(); rt.Env.StateDir != st {
		t.Errorf("state=%s", rt.Env.StateDir)
	}
	if len(rt.Env.Environ) == 0 {
		t.Error("environ must be captured")
	}
}

func TestDefaultRuntimeRejectsRelativeStateDirectories(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	for _, tc := range []struct{ name, state, xdg string }{
		{"state dir", "rel/state", ""},
		{"state dir dot", ".", ""},
		{"xdg", "", "rel/xdg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KUNSHI_STATE_DIR", tc.state)
			t.Setenv("XDG_STATE_HOME", tc.xdg)
			_, err := DefaultRuntime()
			want := "KUNSHI_STATE_DIR"
			if tc.xdg != "" {
				want = "XDG_STATE_HOME"
			}
			if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "absolute") {
				t.Errorf("err=%v", err)
			}
		})
	}
}

func TestAcceptErrorsExitOne(t *testing.T) {
	x := newFx(t)
	if code, _, errw := x.run("accept", "--profile", "nope", "--config", x.cfg); code != 1 || !strings.Contains(errw, `"nope"`) {
		t.Errorf("unknown profile: %d %q", code, errw)
	}
}

func TestConcurrentRunFailsFastWithLockMessage(t *testing.T) {
	x := newFx(t)
	x.withMarkers()
	l, err := runlock.Acquire(x.dir + "/state")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	for _, args := range [][]string{{"sync"}, {"accept", "--profile", "personal"}, {"restore", "--profile", "personal", "--backup", "x"}} {
		code, _, errw := x.run(append(args, "--config", x.cfg)...)
		if code != 1 || !strings.Contains(errw, "kunshi is already running") {
			t.Errorf("%v: %d %q", args, code, errw)
		}
	}
	if code, _, _ := x.run("sync", "--dry-run", "--config", x.cfg); code != 0 {
		t.Errorf("dry-run writes nothing and needs no lock: %d", code)
	}
	if code, _, _ := x.run("status", "--config", x.cfg); code == 1 {
		t.Errorf("status is read-only and needs no lock: %d", code)
	}
}

func TestSyncReportsSweptLeftovers(t *testing.T) {
	x := newFx(t)
	left := filepath.Join(x.dir, "kunshi-killed")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(left, ".kunshi-owner"), []byte(x.dir+"/state\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errw := x.run("sync", "--verbose", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "removed 1 leftover temporary HOME(s) from an interrupted run") {
		t.Fatalf("code=%d\n%s\n%s", code, out, errw)
	}
	if _, err := os.Lstat(left); err == nil {
		t.Error("leftover not removed")
	}
}

func TestRestoreReportsLinksAndSaysLinkedContentIsNeverRestored(t *testing.T) {
	x := newFx(t)
	shared := filepath.Join(x.dir, "dotfiles", "skills")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, x.home+"/.claude/skills"); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if code, out, errw := x.run("sync", "--config", x.cfg); code != 0 || !strings.Contains(out, "never restored automatically") {
		t.Fatalf("sync: %d\n%s\n%s", code, out, errw)
	}
	code, out, errw := x.run("restore", "--profile", "personal", "--backup", "20261203T190000Z", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "1 symlink(s) already had the right target and were left alone") || !strings.Contains(out, filepath.FromSlash(x.home+"/.claude/skills")+" -> "+shared) || !strings.Contains(out, "never restored automatically") {
		t.Fatalf("restore: %d\n%s\n%s", code, out, errw)
	}
	if st, err := os.Lstat(x.home + "/.claude/skills"); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("the link must stay a link")
	}
}

func TestStatusNeverPrintsAnEmptyBackupIDAndExitsTwoForAFailedLastSync(t *testing.T) {
	x := newFx(t)
	x.run("sync", "--config", x.cfg)
	x.run("sync", "--config", x.cfg) // unchanged: its backup is removed
	code, out, _ := x.run("status", "--config", x.cfg)
	if code != 0 || strings.Contains(out, "backup \n") || strings.HasSuffix(strings.Split(out, "\n")[1], "backup ") || !strings.Contains(out, "no backup kept (nothing changed)") {
		t.Fatalf("%d\n%s", code, out)
	}
	// A failed last sync is "needs attention": the documented exit code 2.
	os.WriteFile(x.dir+"/state/last-sync/personal.json", []byte(`{"time":"2026-12-03T19:00:00Z","gentle_ai_version":"v","status":"failed","backup_id":"","error":"gentle-ai: boom"}`), 0o600)
	code, out, _ = x.run("status", "--config", x.cfg)
	if code != 2 || !strings.Contains(out, "last sync failed") || !strings.Contains(out, "boom") {
		t.Errorf("%d\n%s", code, out)
	}
	os.WriteFile(x.dir+"/state/last-sync/personal.json", []byte(`{"time":"2026-12-03T19:00:00Z","gentle_ai_version":"v","status":"in_progress","backup_id":"b1"}`), 0o600)
	code, out, _ = x.run("status", "--config", x.cfg)
	if code != 2 || !strings.Contains(out, "in progress") {
		t.Errorf("%d\n%s", code, out)
	}
}

// An incomplete restore still tells what it did: the counts and the links it
// created go to stdout, the error to stderr, and the exit code is 1.
func TestIncompleteRestorePrintsWhatItDidAndFailsWithExitOne(t *testing.T) {
	x := newFx(t)
	shared := filepath.Join(x.dir, "dotfiles", "skills")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, x.home+"/.claude/skills"); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if code, out, errw := x.run("sync", "--config", x.cfg); code != 0 {
		t.Fatalf("sync: %d\n%s\n%s", code, out, errw)
	}
	// The link is gone (restore must create it again) and a directory sits
	// where CLAUDE.md was (restore cannot put the file back).
	if err := os.Remove(x.home + "/.claude/skills"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(x.home + "/.claude/CLAUDE.md"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(x.home+"/.claude/CLAUDE.md", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x.home+"/.claude/CLAUDE.md/inner.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errw := x.run("restore", "--profile", "personal", "--backup", "20261203T190000Z", "--config", x.cfg)
	if code != ExitError {
		t.Fatalf("an incomplete restore exits 1: %d\n%s\n%s", code, out, errw)
	}
	for _, w := range []string{"restored ", "file(s)", "created symlink " + filepath.FromSlash(x.home+"/.claude/skills") + " -> " + shared} {
		if !strings.Contains(out, w) {
			t.Errorf("stdout lacks %q:\n%s", w, out)
		}
	}
	for _, w := range []string{"restore: the restore is incomplete", "1 of ", "CLAUDE.md", "is at"} {
		if !strings.Contains(errw, w) {
			t.Errorf("stderr lacks %q:\n%s", w, errw)
		}
	}
	// The text states the failure and where the backup is, and nothing else.
	want := regexp.MustCompile(`^restore: the restore is incomplete: 1 of \d+ entries could not be restored; backup 20261203T190000Z is at \S+ and can be restored again once the cause is gone:\n  \S+CLAUDE\.md: not restored: `)
	if !want.MatchString(errw) {
		t.Errorf("stderr is not the expected message:\n%s", errw)
	}
	for _, w := range []string{"pruned", "intact", "without error", "should not exist", "walked"} {
		if strings.Contains(errw, w) {
			t.Errorf("stderr must not say %q:\n%s", w, errw)
		}
	}
	if !strings.HasPrefix(out, "restore incomplete; so far restored ") {
		t.Errorf("stdout starts with the counts of what was done:\n%s", out)
	}
	if strings.Contains(out, "the restore is incomplete:") {
		t.Errorf("the error belongs on stderr only:\n%s", out)
	}
}

func TestCommandHelpPrintsOptionsOnceOnStdout(t *testing.T) {
	x := newFx(t)
	for _, cmd := range []string{"sync", "status", "restore", "accept"} {
		for _, flagName := range []string{"-h", "--help"} {
			code, out, errw := x.run(cmd, flagName)
			if code != 0 || errw != "" {
				t.Errorf("%s %s: code=%d stderr=%q", cmd, flagName, code, errw)
			}
			if n := strings.Count(out, "-config"); n != 1 {
				t.Errorf("%s %s: -config listed %d times:\n%s", cmd, flagName, n, out)
			}
		}
	}
}

func TestCommandParseErrorShowsMessageAndOptionsOnceOnStderr(t *testing.T) {
	x := newFx(t)
	code, out, errw := x.run("sync", "--nope")
	if code != 1 || out != "" {
		t.Errorf("code=%d stdout=%q", code, out)
	}
	if !strings.Contains(errw, "sync: flag provided but not defined: -nope") || strings.Count(errw, "-config") != 1 {
		t.Errorf("stderr:\n%s", errw)
	}
}
