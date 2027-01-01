// Package runlock keeps two kunshi runs from touching the same
// profiles at once.
//
// The lock is an advisory OS file lock on <state>/run.lock (flock on Unix,
// LockFileEx on Windows, in lock_unix.go and lock_windows.go). The OS releases
// it when the holder exits or crashes, so a leftover run.lock file is never a
// stale lock: no cleanup or pid probing is needed, and a second run fails at once.
package runlock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

// Lock is a held run lock.
type Lock struct{ f *os.File }

// Acquire takes the lock without waiting.
func Acquire(stateDir string) (*Lock, error) {
	if err := fsutil.MkdirAllPrivate(stateDir); err != nil {
		return nil, err
	}
	path := filepath.Join(stateDir, "run.lock")
	// Never open the lock through a link: the open would create or write a
	// file somewhere else (the pid line, a truncation).
	if isSymlink(path) {
		return nil, linkError(path)
	}
	f, err := openLockFile(path)
	if err != nil {
		if errors.Is(err, errLink) {
			return nil, linkError(path)
		}
		return nil, err
	}
	if err := tryLock(f); err != nil {
		holder, _ := os.ReadFile(path)
		f.Close()
		return nil, fmt.Errorf("kunshi is already running (pid %s), for example a review waiting for your answers: finish or quit it, then try again (lock file %s)", strings.TrimSpace(string(holder)), path)
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return &Lock{f: f}, nil
}

// errLink is returned by openLockFile when the path is a link.
var errLink = errors.New("the lock file is a link")

func linkError(path string) error {
	return fmt.Errorf("%s is a %s; refusing to use it as the run lock (remove it)", path, linkKind)
}

// isSymlink is the early, readable check; the no-follow open (openLockFile)
// is the guard against a link created in between. A variable so a test can skip the
// early check and exercise the guard.
var isSymlink = func(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && fsutil.IsReparsePoint(st)
}

// Release drops the lock; it is safe to call twice.
func (l *Lock) Release() {
	if l == nil || l.f == nil {
		return
	}
	unlock(l.f)
	l.f.Close()
	l.f = nil
}
