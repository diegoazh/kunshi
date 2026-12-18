//go:build windows

package runlock

import (
	"os"

	"golang.org/x/sys/windows"
)

// The lock covers one byte far beyond the end of the file, so the pid written
// at offset 0 stays readable by a second process that is refused the lock.
const lockOffsetHigh = 1 << 8

func overlapped() *windows.Overlapped { return &windows.Overlapped{OffsetHigh: lockOffsetHigh} }

func tryLock(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, overlapped())
}

func unlock(f *os.File) { _ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, overlapped()) }
