package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/engine"
)

const hostile = "\x1b]0;pwned\x07\x1b[2J\u202e\u009b"

// noRawControls fails when output holds a character a terminal would act on.
func noRawControls(t *testing.T, what, s string) {
	t.Helper()
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0x202e || r == 0x2028 {
			t.Errorf("%s holds the control character %U:\n%q", what, r, s)
			return
		}
	}
}

func TestExternalTextIsNeutralisedInSyncAndStatusOutput(t *testing.T) {
	x := newFx(t)
	x.environ["FAKE_FAIL_MSG"] = "boom " + hostile
	code, out, errw := x.run("sync", "--config", x.cfg)
	if code != 1 || !strings.Contains(out, `boom \x1b]0;pwned\x07\x1b[2J\u202e\u009b`) {
		t.Fatalf("sync: code=%d\n%q\n%q", code, out, errw)
	}
	noRawControls(t, "sync stdout", out)
	noRawControls(t, "sync stderr", errw)
	if !strings.Contains(out, "\n== personal ==\n") || !strings.Contains(out, "\n  FAILED:") {
		t.Errorf("our own line breaks must survive:\n%q", out)
	}
	code, out, errw = x.run("status", "--config", x.cfg)
	if code != 2 || !strings.Contains(out, `\x1b]0;pwned`) {
		t.Fatalf("status: code=%d\n%q\n%q", code, out, errw)
	}
	noRawControls(t, "status stdout", out)
}

func TestLinkTargetsAndPathsAreNeutralisedInSyncAndRestoreOutput(t *testing.T) {
	x := newFx(t)
	shared := filepath.Join(x.dir, "dot\x1b]0;pwned\x07files", "skills")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Skipf("a file name with control characters cannot be created here: %v", err)
	}
	if err := os.Symlink(shared, x.home+"/.claude/skills"); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	code, out, errw := x.run("sync", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, `dot\x1b]0;pwned\x07files`) {
		t.Fatalf("sync: %d\n%q\n%q", code, out, errw)
	}
	noRawControls(t, "sync stdout", out)
	// Put a regular file where the link was, so restore creates the link again.
	if err := os.Remove(x.home + "/.claude/skills"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x.home+"/.claude/skills", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errw = x.run("restore", "--profile", "personal", "--backup", "20261203T190000Z", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "created symlink") || !strings.Contains(out, `dot\x1b]0;pwned\x07files`) {
		t.Fatalf("restore: %d\n%q\n%q", code, out, errw)
	}
	noRawControls(t, "restore stdout", out)
}

func TestErrorTextOnStderrIsNeutralised(t *testing.T) {
	x := newFx(t)
	code, out, errw := x.run("sync", "--config", filepath.Join(x.dir, "no"+hostile+".yaml"))
	if code != 1 {
		t.Fatalf("code=%d %q %q", code, out, errw)
	}
	noRawControls(t, "stderr", errw)
	if !strings.Contains(errw, `\x1b]0;pwned`) && !strings.Contains(errw, `\x1b`) {
		t.Errorf("the escape must stay visible: %q", errw)
	}
}

func TestOrdinaryPathsPrintUnchanged(t *testing.T) {
	x := newFx(t)
	code, out, _ := x.run("sync", "--config", x.cfg)
	if code != 0 || !strings.Contains(out, "backup 20261203T190000Z") {
		t.Fatalf("%d\n%s", code, out)
	}
	code, out, _ = x.run("status", "--config", x.cfg)
	if want := "== personal (" + x.home + "/.claude) =="; code != 0 || !strings.Contains(out, want) {
		t.Errorf("a normal path must print unchanged (%q):\n%s", want, out)
	}
}

// An interruption between profiles: the second one is reported as skipped
// and the exit code stays non-zero.
func TestSkippedProfilesAfterAnInterruptionAreReportedAndExitNonZero(t *testing.T) {
	x := newFx(t)
	if err := os.MkdirAll(x.home+"/.claude-other", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x.home+"/.claude-other/CLAUDE.md", []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _ := os.ReadFile(x.cfg)
	cfg = append(cfg, []byte("  - name: other\n    root: "+x.home+"/.claude-other\n    post_rules:\n      claude_md:\n        keep_blocks: [core]\n        drop_blocks: [gentle-ai:persona]\n        first_block: core\n")...)
	if err := os.WriteFile(x.cfg, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(x.dir, "ready")
	x.environ["FAKE_HANG"] = ready
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for i := 0; i < 2000; i++ {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	rt := Runtime{Env: engine.Env{Home: x.home, StateDir: x.dir + "/state", TempDir: x.dir}}
	for k, v := range x.environ {
		rt.Env.Environ = append(rt.Env.Environ, k+"="+v)
	}
	var out, errw bytes.Buffer
	code := Run(ctx, []string{"sync", "--config", x.cfg}, rt, &out, &errw)
	if code != ExitError {
		t.Fatalf("code=%d\n%s\n%s", code, out.String(), errw.String())
	}
	for _, w := range []string{"== other ==", "skipped because the run was interrupted", "status: skipped", "summary: personal failed, other skipped"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("output lacks %q:\n%s", w, out.String())
		}
	}
	if _, err := os.Stat(x.dir + "/state/backups/other"); err == nil {
		t.Error("a skipped profile takes no backup")
	}
}

func TestSyncExitCodeTreatsSkippedAsAnError(t *testing.T) {
	ok := engine.ProfileResult{Status: engine.StatusOK}
	review := engine.ProfileResult{Status: engine.StatusNeedsReview, NeedsReview: []string{"x"}}
	skipped := engine.ProfileResult{Status: engine.StatusSkipped}
	failed := engine.ProfileResult{Status: engine.StatusFailed}
	for name, tc := range map[string]struct {
		in   []engine.ProfileResult
		want int
	}{
		"all ok":                     {[]engine.ProfileResult{ok, ok}, ExitOK},
		"needs review":               {[]engine.ProfileResult{ok, review}, ExitNeedsReview},
		"skipped alone":              {[]engine.ProfileResult{ok, skipped}, ExitError},
		"skipped after needs_review": {[]engine.ProfileResult{review, skipped}, ExitError},
		"needs_review after failure": {[]engine.ProfileResult{failed, review}, ExitError},
	} {
		if got := syncExitCode(tc.in); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}
