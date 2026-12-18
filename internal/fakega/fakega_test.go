package fakega

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/agents"
)

type stubDriver struct{ agents.Driver }

func (stubDriver) ID() string                                       { return "stub" }
func (stubDriver) InstructionFile() string                          { return "STUB.md" }
func (stubDriver) StockRoot(h string, _ func(string) string) string { return filepath.Join(h, ".stub") }

func init() { agents.Register(stubDriver{}) }

func TestMain(m *testing.M) {
	MaybeRun()
	os.Exit(m.Run())
}

func runFake(t *testing.T, env map[string]string, args ...string) (string, error) {
	t.Helper()
	bin := Install(t, t.TempDir())
	cmd := exec.CommandContext(context.Background(), bin, args...)
	cmd.Env = []string{EnvMarker + "=1"}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// inProc runs the fake in this process (so it is covered) with env applied.
func inProc(t *testing.T, env map[string]string, args ...string) int {
	t.Helper()
	for _, k := range []string{"FAKE_RECORD", "FAKE_RECORD_ENV", "FAKE_RECORD_VARS", "FAKE_INSTR", "FAKE_SETTINGS", "FAKE_LEAK", "FAKE_LEAKFILE", "FAKE_PATHFILES", "FAKE_UNEXPECTED", "FAKE_OUTSIDE", "FAKE_NEWTOP", "FAKE_SIBLING", "FAKE_PARTIAL", "FAKE_REFUSE_LINK", "FAKE_HANG", "FAKE_HANG_FOR"} {
		t.Setenv(k, "")
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	return run(args)
}

func TestVersionAndUnknownAgent(t *testing.T) {
	if out, err := runFake(t, nil, "version"); err != nil || !strings.Contains(out, "gentle-ai 9.9.9") {
		t.Fatalf("%q %v", out, err)
	}
	if code := inProc(t, map[string]string{"HOME": t.TempDir()}, "sync", "--agent", "nope"); code != 2 {
		t.Errorf("unknown agent exit code %d", code)
	}
	if code := inProc(t, nil, "version"); code != 0 {
		t.Errorf("version exit code %d", code)
	}
}

func TestSyncWritesIntoTheDriversStockRootAndRecords(t *testing.T) {
	d := t.TempDir()
	home := filepath.Join(d, "home")
	src := filepath.Join(d, "src.md")
	os.WriteFile(src, []byte("instruction\n"), 0o644)
	os.WriteFile(filepath.Join(d, "settings.src"), []byte("{}"), 0o644)
	env := map[string]string{
		"HOME": home, "FAKE_RECORD": filepath.Join(d, "rec"), "FAKE_RECORD_ENV": filepath.Join(d, "env"), "FAKE_RECORD_VARS": "MYVAR,",
		"MYVAR": "v", "FAKE_INSTR": src, "FAKE_SETTINGS": filepath.Join(d, "settings.src"), "FAKE_LEAK": "1", "FAKE_LEAKFILE": "leak.toml",
		"FAKE_PATHFILES": "cfg/config.toml", "FAKE_UNEXPECTED": "stray/x", "FAKE_OUTSIDE": "out.json=" + src, "FAKE_NEWTOP": "newtop", "FAKE_SIBLING": "sib",
	}
	if code := inProc(t, env, "sync", "--agent", "stub"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	root := filepath.Join(home, ".stub")
	for _, f := range []string{"STUB.md", "settings.json", "skills/gentle-skill/SKILL.md", "skills/gentle-skill/leak.md", "leak.toml", "cfg/config.toml", "newtop"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(f))); err != nil {
			t.Errorf("missing %s in the root: %v", f, err)
		}
	}
	for _, f := range []string{".config/gga/config", "stray/x", "out.json"} {
		if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(f))); err != nil {
			t.Errorf("missing %s in HOME: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "sib")); err != nil {
		t.Errorf("sibling entry must be next to the root: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(d, "env"))
	if !strings.Contains(string(b), "ROOT="+root) || !strings.Contains(string(b), "MYVAR=v") {
		t.Errorf("env record: %s", b)
	}
	rec, _ := os.ReadFile(filepath.Join(d, "rec"))
	if !strings.Contains(string(rec), "ARGS=sync --agent stub") || !strings.Contains(string(rec), "HOME="+home) {
		t.Errorf("record: %s", rec)
	}
}

func TestDryRunWritesNothingAndPartialFails(t *testing.T) {
	d := t.TempDir()
	home := filepath.Join(d, "home")
	if code := inProc(t, map[string]string{"HOME": home}, "sync", "--agent", "stub", "--dry-run"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if _, err := os.Stat(filepath.Join(home, ".stub")); err == nil {
		t.Error("dry-run must write nothing")
	}
	if code := inProc(t, map[string]string{"HOME": home, "FAKE_PARTIAL": "1"}, "sync", "--agent", "stub"); code != 1 {
		t.Errorf("partial run must fail with 1, got %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".stub", "STUB.md")); string(b) != "partial\n" {
		t.Errorf("partial output: %q", b)
	}
}

func TestMaybeRunReturnsWithoutTheMarker(t *testing.T) {
	// Reaching this line proves MaybeRun did not exit the test binary.
	MaybeRun()
}

func TestHangWritesTheReadyFileThenSleepsForTheConfiguredTime(t *testing.T) {
	home, ready := t.TempDir(), filepath.Join(t.TempDir(), "ready")
	code := inProc(t, map[string]string{"HOME": home, "FAKE_HANG": ready, "FAKE_HANG_FOR": "1ms"}, "sync", "--agent", "stub")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if b, err := os.ReadFile(ready); err != nil || string(b) != "ready\n" {
		t.Errorf("ready file: %q %v", b, err)
	}
}

func TestHangDurationDefaultsToAMinute(t *testing.T) {
	if hangDuration("") != time.Minute || hangDuration("x") != time.Minute || hangDuration("5ms") != 5*time.Millisecond {
		t.Error("hangDuration")
	}
}

// Stock gentle-ai 5.3.0 fails a real run when the instruction file is a symlink.
func TestRefuseLinkFailsARealRunOnASymlinkedInstructionFileOnly(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	root := filepath.Join(home, ".stub")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(t.TempDir(), "real.md")
	if err := os.WriteFile(real, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "STUB.md")); err != nil {
		t.Skipf("symbolic links are not available here: %v", err)
	}
	env := map[string]string{"HOME": home, "FAKE_REFUSE_LINK": "1"}
	if code := inProc(t, env, "sync", "--agent", "stub"); code != 1 {
		t.Errorf("a real run must fail, got %d", code)
	}
	if code := inProc(t, env, "sync", "--agent", "stub", "--dry-run"); code != 0 {
		t.Errorf("a dry run is left alone, got %d", code)
	}
	if b, _ := os.ReadFile(real); string(b) != "mine\n" {
		t.Errorf("the linked file must not be written: %q", b)
	}
	if code := inProc(t, map[string]string{"HOME": home}, "sync", "--agent", "stub"); code != 0 {
		t.Errorf("without the switch the fake keeps its old behaviour, got %d", code)
	}
}
