package runlock

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecondAcquireFailsFastAndReleaseAllowsAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	l, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Acquire(dir)
	if err == nil || !strings.Contains(err.Error(), "kunshi is already running") || !strings.Contains(err.Error(), "pid") {
		t.Fatalf("err=%v", err)
	}
	l.Release()
	l.Release() // idempotent
	l2, err := Acquire(dir)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	l2.Release()
}

func TestStaleLockFileFromDeadProcessDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "run.lock"), []byte("999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Acquire(dir)
	if err != nil {
		t.Fatalf("a leftover file without a held lock is stale: %v", err)
	}
	l.Release()
}

func TestAcquireErrorWhenStateDirUnusable(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	os.WriteFile(f, nil, 0o600)
	if _, err := Acquire(filepath.Join(f, "x")); err == nil {
		t.Fatal("expected error")
	}
}

func TestAcquireRefusesSymlinkedLockFile(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, "run.lock")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	_, err := Acquire(dir)
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err=%v", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep me" {
		t.Errorf("the link target was written through: %q", b)
	}
}

func TestAcquireRefusesDanglingSymlinkedLockFile(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(t.TempDir(), "missing")
	if err := os.Symlink(missing, filepath.Join(dir, "run.lock")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Acquire(dir); err == nil {
		t.Fatal("a dangling link must be refused, not created through")
	}
	if _, err := os.Lstat(missing); err == nil {
		t.Error("the link target was created through the link")
	}
}

func TestAcquireErrorWhenRunLockIsADirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "run.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(dir); err == nil || strings.Contains(err.Error(), "symlink") {
		t.Errorf("err=%v", err)
	}
}
