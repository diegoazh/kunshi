package gaexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

func TestEnvReplacesAndDrops(t *testing.T) {
	base := []string{"PATH=/bin", "HOME=/real", "GENTLE_AI_HOME=/x", "CLAUDE_CONFIG_DIR=/y", "XDG_CONFIG_HOME=/z", "KEEP=1"}
	got := Env(base, map[string]string{"HOME": "/tmp/h", "TMPDIR": "/tmp/t"}, "CLAUDE_CONFIG_DIR", "GENTLE_AI_HOME", "XDG_CONFIG_HOME")
	want := map[string]string{"PATH": "/bin", "HOME": "/tmp/h", "KEEP": "1", "TMPDIR": "/tmp/t"}
	if len(got) != len(want) {
		t.Fatalf("got=%v", got)
	}
	for _, kv := range got {
		k, v, _ := strings.Cut(kv, "=")
		if want[k] != v {
			t.Errorf("unexpected %s", kv)
		}
	}
}

func TestVersion(t *testing.T) {
	v, err := Version(context.Background(), helperBin(t), os.TempDir(), helperEnviron("version"))
	if err != nil || v != "gentle-ai 5.1.0" {
		t.Fatalf("v=%q err=%v", v, err)
	}
	if _, err := Version(context.Background(), helperBin(t), os.TempDir(), helperEnviron("exit3")); err == nil {
		t.Error("failing version must error")
	}
	if _, err := Version(context.Background(), filepath.Join(t.TempDir(), "missing"), os.TempDir(), nil); err == nil {
		t.Error("missing binary must error")
	}
}

func TestRunPassesArgsEnvAndDisablesSelfUpdate(t *testing.T) {
	rec := filepath.Join(t.TempDir(), "rec")
	home := t.TempDir()
	gai := filepath.Join(t.TempDir(), "gai")
	out, err := Run(context.Background(), Options{
		Bin: helperBin(t), Args: []string{"sync", "--agent", "claude-code"}, Home: home, GentleAIHome: gai,
		Environ: helperEnviron("record", "HELPER_RECORD="+rec, "CLAUDE_CONFIG_DIR=/leak"), Drop: []string{"CLAUDE_CONFIG_DIR"},
	})
	if err != nil || strings.TrimSpace(out) != "hello" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	b, _ := os.ReadFile(rec)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if lines[0] != home || lines[1] != gai || lines[2] != "1" || lines[3] != "" {
		t.Errorf("env: %v", lines)
	}
	if got, _ := fsutil.Canonical(lines[4]); got != mustEval(t, home) {
		t.Errorf("cwd=%s want %s", lines[4], home)
	}
	if strings.Join(lines[5:], " ") != "sync --agent claude-code" {
		t.Errorf("args: %v", lines[5:])
	}
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	r, err := fsutil.Canonical(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func envMap(environ []string) map[string]string {
	m := map[string]string{}
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

func TestRunEnvIsolatedHomeSetsXDGAndTempAndAppliesSetAndDrop(t *testing.T) {
	home, tmp := filepath.Join("h", "home"), filepath.Join("h", "tmp")
	got := envMap(Options{Home: home, TempDir: tmp, Isolated: true, GentleAIHome: "/gai",
		Set:     map[string]string{"CODEX_HOME": "/root", "XDG_CONFIG_HOME": "/override"},
		Drop:    []string{"CLAUDE_CONFIG_DIR"},
		Environ: []string{"XDG_CONFIG_HOME=/real/xdg", "CLAUDE_CONFIG_DIR=/leak", "GENTLE_AI_HOME=/x", "KEEP=1"}}.RunEnv())
	want := map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": "/override", "XDG_DATA_HOME": filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME": filepath.Join(home, ".local", "state"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"GENTLE_AI_HOME": "/gai", "GENTLE_AI_NO_SELF_UPDATE": "1", "CODEX_HOME": "/root", "KEEP": "1",
	}
	if runtime.GOOS == "windows" {
		want["GODEBUG"] = "winsymlink=0"
	}
	for k, v := range platformTempEnv(tmp) {
		want[k] = v
	}
	for k, v := range platformHomeEnv(home) {
		want[k] = v
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got=%v\nwant=%v", got, want)
	}
}

func TestRunEnvNonIsolatedLeavesXDGAndDropsGentleAIHome(t *testing.T) {
	got := envMap(Options{Home: "/real", Environ: []string{"XDG_CONFIG_HOME=/real/xdg", "GENTLE_AI_HOME=/x"}}.RunEnv())
	if got["XDG_CONFIG_HOME"] != "/real/xdg" || got["GENTLE_AI_HOME"] != "" || got["TMPDIR"] != "" {
		t.Errorf("got=%v", got)
	}
}

func TestLookupLastAssignmentWins(t *testing.T) {
	e := []string{"A=1", "B=2", "A=3"}
	if Lookup(e, "A") != "3" || Lookup(e, "B") != "2" || Lookup(e, "C") != "" {
		t.Error("Lookup")
	}
}

func TestPlatformHomeEnvs(t *testing.T) {
	if got := unixHomeEnv("/h"); got != nil {
		t.Errorf("unix home env: %v", got)
	}
	if got := unixTempEnv("/t"); got["TMPDIR"] != "/t" || len(got) != 1 {
		t.Errorf("unix temp env: %v", got)
	}
	w := windowsHomeEnv(`C:\Users\x\home`)
	for k, v := range map[string]string{"USERPROFILE": `C:\Users\x\home`, "HOMEDRIVE": "C:", "HOMEPATH": `\Users\x\home`,
		"APPDATA": `C:\Users\x\home\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\x\home\AppData\Local`} {
		if w[k] != v {
			t.Errorf("windows %s=%q want %q", k, w[k], v)
		}
	}
	if w := windowsHomeEnv(`\\srv\share`); w["HOMEDRIVE"] != "" || w["HOMEPATH"] != `\\srv\share` {
		t.Errorf("UNC home: %v", w)
	}
	if w := windowsHomeEnv(`C:`); w["HOMEPATH"] != `\` {
		t.Errorf("drive-only home: %v", w)
	}
	if got := windowsTempEnv(`C:\t`); got["TEMP"] != `C:\t` || got["TMP"] != `C:\t` {
		t.Errorf("windows temp env: %v", got)
	}
}

func TestRunErrorIncludesTailOfOutput(t *testing.T) {
	out, err := Run(context.Background(), Options{Bin: helperBin(t), Home: t.TempDir(), Environ: helperEnviron("lines")})
	if err == nil || !strings.Contains(err.Error(), "line 39") || strings.Contains(err.Error(), "line 3\n") || !strings.Contains(err.Error(), "exit status 7") {
		t.Fatalf("err=%v", err)
	}
	if !strings.Contains(out, "line 0") {
		t.Error("full output still returned")
	}
}

func TestRunHonoursContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Run(ctx, Options{Bin: helperBin(t), Home: t.TempDir(), Environ: helperEnviron("sleep")})
	if err == nil {
		t.Fatal("cancelled context must fail the run")
	}
	// The operating system's own wording ("signal: killed") says nothing about why.
	if !strings.Contains(err.Error(), "interrupted") || !strings.Contains(err.Error(), "cancelled") {
		t.Errorf("an interrupted run must say so: %v", err)
	}
}

func TestRunFailureThatIsNotAnInterruptionDoesNotClaimOne(t *testing.T) {
	_, err := Run(context.Background(), Options{Bin: helperBin(t), Home: t.TempDir(), Environ: helperEnviron("lines")})
	if err == nil || strings.Contains(err.Error(), "interrupted") {
		t.Errorf("err=%v", err)
	}
}

// A failure without any output ends with its cause: no empty line follows it
// (the report indents every line, so one would show as a line of blanks), and
// the error still unwraps to the cause.
func TestRunFailureWithoutOutputEndsWithItsCause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Run(ctx, Options{Bin: helperBin(t), Home: t.TempDir(), Environ: helperEnviron("sleep")})
	if err == nil || strings.TrimRight(err.Error(), " \t\r\n") != err.Error() || !errors.Is(err, context.Canceled) {
		t.Errorf("trailing blank space, or no cause, in %q", err)
	}
	_, err = Run(context.Background(), Options{Bin: helperBin(t), Home: t.TempDir(), Environ: helperEnviron("exit3")})
	var ee *exec.ExitError
	if err == nil || strings.TrimRight(err.Error(), " \t\r\n") != err.Error() || !errors.As(err, &ee) {
		t.Errorf("trailing blank space, or no cause, in %q", err)
	}
	_, err = Run(context.Background(), Options{Bin: helperBin(t), Home: t.TempDir(), Environ: helperEnviron("lines")})
	if err == nil || !strings.Contains(err.Error(), "\nline 39") {
		t.Errorf("the output is still shown after the cause: %q", err)
	}
}
