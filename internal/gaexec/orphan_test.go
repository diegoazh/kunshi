package gaexec

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// orphan runs the helper that starts a grandchild holding the output pipe; its
// pid is written to a file so the test can kill it afterwards.
func orphan(t *testing.T, mode string) (environ []string, pidFile string) {
	t.Helper()
	pidFile = filepath.Join(t.TempDir(), "pid")
	t.Cleanup(func() {
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
				}
			}
		}
	})
	return helperEnviron(mode, "HELPER_PIDFILE="+pidFile), pidFile
}

func TestRunDoesNotHangOnGrandchildHoldingThePipe(t *testing.T) {
	old := waitDelay
	waitDelay = 200 * time.Millisecond
	t.Cleanup(func() { waitDelay = old })
	environ, _ := orphan(t, "orphan")
	start := time.Now()
	out, err := Run(context.Background(), Options{Bin: helperBin(t), Home: t.TempDir(), Environ: environ})
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("Run hung %v on a grandchild holding the pipe", d)
	}
	if err != nil {
		t.Fatalf("gentle-ai exited 0; a detached grandchild is not a failure: %v", err)
	}
	if !strings.Contains(out, "started") || !strings.Contains(out, "still holding") {
		t.Errorf("out=%q", out)
	}
}

func TestRunCancelDoesNotHangOnGrandchildHoldingThePipe(t *testing.T) {
	old := waitDelay
	waitDelay = 200 * time.Millisecond
	t.Cleanup(func() { waitDelay = old })
	environ, pidFile := orphan(t, "orphanwait")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			if _, err := os.Stat(pidFile); err == nil {
				time.Sleep(100 * time.Millisecond)
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	start := time.Now()
	_, err := Run(ctx, Options{Bin: helperBin(t), Home: t.TempDir(), Environ: environ})
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("Run hung %v after cancel", d)
	}
	if err == nil {
		t.Fatal("a cancelled run must fail")
	}
}

// The note about a process that still holds gentle-ai's output is a typed
// signal, not only text in the output; a normal run does not carry it.
func TestExecSignalsAProcessLeftRunning(t *testing.T) {
	old := waitDelay
	waitDelay = 200 * time.Millisecond
	t.Cleanup(func() { waitDelay = old })
	environ, _ := orphan(t, "orphan")
	res, err := Exec(context.Background(), Options{Bin: helperBin(t), Home: t.TempDir(), Environ: environ})
	if err != nil || !res.Lingering {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	res, err = Exec(context.Background(), Options{Bin: helperBin(t), Home: t.TempDir(), Environ: helperEnviron("version")})
	if err != nil || res.Lingering {
		t.Fatalf("a run that ends cleanly leaves nothing running: res=%+v err=%v", res, err)
	}
}
