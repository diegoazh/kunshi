package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func always(error) bool { return true }

func TestRenameRetryRecoversAfterTransientFailures(t *testing.T) {
	calls, slept := 0, time.Duration(0)
	err := renameRetry(func() error {
		calls++
		if calls <= 3 {
			return errAccessDenied
		}
		return nil
	}, always, func(d time.Duration) { slept += d }, time.Second)
	if err != nil || calls != 4 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	if want := 2*time.Millisecond + 4*time.Millisecond + 8*time.Millisecond; slept != want {
		t.Errorf("slept %v, want %v", slept, want)
	}
}

func TestRenameRetryGivesUpAtTheBudgetWithTheLastError(t *testing.T) {
	calls, slept := 0, time.Duration(0)
	err := renameRetry(func() error {
		calls++
		return fmt.Errorf("try %d: %w", calls, errSharingViolation)
	}, always, func(d time.Duration) { slept += d }, 500*time.Millisecond)
	if !errors.Is(err, errSharingViolation) {
		t.Fatalf("err=%v", err)
	}
	if slept != 500*time.Millisecond {
		t.Errorf("slept %v, want exactly the budget", slept)
	}
	if want := fmt.Sprintf("try %d: ", calls); err.Error()[:len(want)] != want {
		t.Errorf("not the last error: %v (calls=%d)", err, calls)
	}
}

func TestRenameRetryDoesNotRetryOtherErrorsOrSuccess(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		name string
		err  error
	}{{"success", nil}, {"other error", boom}} {
		calls := 0
		err := renameRetry(func() error { calls++; return tc.err }, func(error) bool { return false },
			func(time.Duration) { t.Error("slept") }, time.Second)
		if err != tc.err || calls != 1 {
			t.Errorf("%s: err=%v calls=%d", tc.name, err, calls)
		}
	}
}

func TestTransientRenameOnlyOnWindows(t *testing.T) {
	for _, e := range []error{errAccessDenied, errSharingViolation, fmt.Errorf("x: %w", &os.LinkError{Err: errAccessDenied})} {
		if got := transientRename(e); got != (runtime.GOOS == "windows") {
			t.Errorf("%v: %v", e, got)
		}
	}
	if transientRename(errors.New("other")) || transientRename(nil) {
		t.Error("an unrelated error is not transient")
	}
}

func TestRenameMovesAndReportsFailure(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	if err := os.WriteFile(a, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b); err != nil {
		t.Error(err)
	}
	if err := Rename(a, b); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err=%v", err)
	}
}

func TestWriteFileAtomicRenamesThroughTheRetryingRename(t *testing.T) {
	var from, to []string
	old := osRename
	osRename = func(oldpath, newpath string) error {
		from, to = append(from, oldpath), append(to, newpath)
		return old(oldpath, newpath)
	}
	defer func() { osRename = old }()

	path := filepath.Join(t.TempDir(), "file")
	if err := WriteFileAtomic(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(to) != 1 || to[0] != path {
		t.Fatalf("renames to %q, want exactly one to %q: WriteFileAtomic must go through Rename", to, path)
	}
	if filepath.Dir(from[0]) != filepath.Dir(path) {
		t.Errorf("renamed from %q, not a temp file beside %q", from[0], path)
	}
}
