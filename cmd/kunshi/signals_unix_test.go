//go:build !windows

package main

import (
	"bytes"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/fakega"
)

func TestShutdownSignalsIncludeTermAndHup(t *testing.T) {
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("this test run itself inherited SIGHUP as ignored (nohup)")
	}
	got := shutdownSignals()
	for _, want := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !slices.Contains(got, want) {
			t.Errorf("%v is not handled: %v", want, got)
		}
	}
}

// hangRun is a profile with a fake gentle-ai that hangs after writing into it.
type hangRun struct {
	d, root, tmp, state, cfg, ready string
	env                             []string
}

func newHangRun(t *testing.T) hangRun {
	t.Helper()
	d := t.TempDir()
	h := hangRun{d: d, tmp: filepath.Join(d, "tmp"), state: filepath.Join(d, "state"), cfg: filepath.Join(d, "config.yaml"), ready: filepath.Join(d, "ready")}
	home := filepath.Join(d, "home")
	h.root = filepath.Join(home, ".claude-alt")
	for p, c := range map[string]string{
		filepath.Join(h.root, "CLAUDE.md"):             "original\n",
		filepath.Join(h.root, "skills", "old", "x.md"): "old skill\n",
		filepath.Join(h.root, ".claude.json"):          `{"userID":"FAKE-SECRET"}`,
		filepath.Join(d, "instr.md"):                   "<!-- core -->\nmine\n<!-- /core -->\n",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(h.tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := fakega.Install(t, filepath.Join(d, "bin"))
	yaml := "gentle_ai: " + bin + "\nprofiles:\n  - name: alt\n    root: " + h.root + "\n    post_rules:\n      claude_md:\n        keep_blocks: [core]\n        drop_blocks: []\n        first_block: core\n"
	if err := os.WriteFile(h.cfg, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	h.env = []string{envRunMain + "=1", fakega.EnvMarker + "=1", "HOME=" + home, "USERPROFILE=" + home, "TMPDIR=" + h.tmp,
		"KUNSHI_STATE_DIR=" + h.state, "FAKE_INSTR=" + filepath.Join(d, "instr.md"), "PATH=/usr/bin:/bin"}
	return h
}

// start runs the command; hang makes the fake stop at its hang point.
func (h hangRun) start(t *testing.T, hang bool, args ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	exe, _ := os.Executable()
	cmd := exec.Command(exe, append(args, "--config", h.cfg)...)
	cmd.Env = append([]string(nil), h.env...)
	if hang {
		cmd.Env = append(cmd.Env, "FAKE_HANG="+h.ready)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd, &out
}

func (h hangRun) waitReady(t *testing.T, cmd *exec.Cmd, out *bytes.Buffer) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(h.ready); err == nil {
			return
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("the fake never reached the hang point:\n%s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func wait(t *testing.T, cmd *exec.Cmd, out *bytes.Buffer) int {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("the command did not exit:\n%s", out.String())
	}
	return cmd.ProcessState.ExitCode()
}

// TestSignalRollsBackAndCleansUp starts the real command with a fake gentle-ai
// that hangs after writing into an extra profile, sends the signal, and checks
// that the profile is restored and the temporary HOME is gone, as for Ctrl+C.
func TestSignalRollsBackAndCleansUp(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			h := newHangRun(t)
			cmd, out := h.start(t, true, "sync")
			h.waitReady(t, cmd, out)
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			if code := wait(t, cmd, out); code != 1 {
				t.Errorf("exit code %d, want 1:\n%s", code, out.String())
			}
			if b, _ := os.ReadFile(filepath.Join(h.root, "CLAUDE.md")); string(b) != "original\n" {
				t.Errorf("CLAUDE.md not restored: %q\n%s", b, out.String())
			}
			if _, err := os.Stat(filepath.Join(h.root, "skills", "gentle-skill")); err == nil {
				t.Errorf("files created by the interrupted run were not removed:\n%s", out.String())
			}
			if left, _ := filepath.Glob(filepath.Join(h.tmp, "kunshi-*")); len(left) != 0 {
				t.Errorf("temporary HOME left behind: %v", left)
			}
			if !strings.Contains(out.String(), "restored profile from backup") {
				t.Errorf("no rollback line:\n%s", out.String())
			}
		})
	}
}

// After kill -9 nothing can clean up. The temporary HOME with its copy of
// .claude.json stays, status reports the interrupted sync, and the next locked
// sync sweeps the leftover.
func TestKillNineLeavesALeftoverThatTheNextSyncSweeps(t *testing.T) {
	h := newHangRun(t)
	cmd, out := h.start(t, true, "sync")
	h.waitReady(t, cmd, out)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	wait(t, cmd, out)
	// gentle-ai (the fake) is orphaned and still sleeping; stop it so the temp dir is quiet.
	left, _ := filepath.Glob(filepath.Join(h.tmp, "kunshi-*"))
	if len(left) != 1 {
		t.Fatalf("the killed run must leave its temporary HOME: %v", left)
	}

	st, sout := h.start(t, false, "status")
	if code := wait(t, st, sout); code != 2 || !strings.Contains(sout.String(), "in progress") {
		t.Errorf("status of an interrupted sync: exit %d\n%s", code, sout.String())
	}

	sy, yout := h.start(t, false, "sync", "--verbose")
	if code := wait(t, sy, yout); code != 0 {
		t.Fatalf("sync exit %d\n%s", code, yout.String())
	}
	if !strings.Contains(yout.String(), "removed 1 leftover temporary HOME(s) from an interrupted run") {
		t.Errorf("sweep not reported:\n%s", yout.String())
	}
	if left, _ := filepath.Glob(filepath.Join(h.tmp, "kunshi-*")); len(left) != 0 {
		t.Errorf("leftover not swept: %v", left)
	}
	st, sout = h.start(t, false, "status")
	if code := wait(t, st, sout); code != 0 {
		t.Errorf("status after a good sync: exit %d\n%s", code, sout.String())
	}
}

// With SIGHUP ignored in this very process, the list leaves it out (the real
// process test below shows the effect; this one measures the branch in-process).
func TestShutdownSignalsLeaveOutAnIgnoredHup(t *testing.T) {
	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	got := shutdownSignals()
	if slices.Contains(got, os.Signal(syscall.SIGHUP)) || !slices.Contains(got, os.Signal(syscall.SIGTERM)) || !slices.Contains(got, os.Interrupt) {
		t.Errorf("shutdownSignals() = %v", got)
	}
}

// A sync started with nohup inherits SIGHUP as ignored: closing the terminal
// must not cancel it. The command is started as a real process whose SIGHUP is
// ignored (as nohup does, through the shell), a SIGHUP is sent, and the run must
// go on; SIGTERM still cancels it and rolls back.
func TestAnIgnoredSighupDoesNotCancelTheRun(t *testing.T) {
	h := newHangRun(t)
	exe, _ := os.Executable()
	cmd := exec.Command("sh", "-c", `trap '' HUP; exec "$0" "$@"`, exe, "sync", "--config", h.cfg)
	cmd.Env = append(append([]string(nil), h.env...), "FAKE_HANG="+h.ready)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h.waitReady(t, cmd, &out)
	if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	// A cancelled run rolls back at once and removes what gentle-ai created; the
	// output is not read while the process may still write to it.
	if _, err := os.Stat(filepath.Join(h.root, "skills", "gentle-skill")); err != nil {
		t.Fatalf("SIGHUP cancelled and rolled back a run that inherited it as ignored: %v", err)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := wait(t, cmd, &out); code != 1 || !strings.Contains(out.String(), "restored profile from backup") {
		t.Errorf("SIGTERM must still cancel and roll back: exit %d\n%s", code, out.String())
	}
}
