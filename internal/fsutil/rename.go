package fsutil

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
)

// Windows refuses to rename over a file while any handle to it is open
// without FILE_SHARE_DELETE (Go's own opens never share delete), and
// antivirus and indexers open files briefly too. The refusal clears by
// itself, so a rename that hits it is retried, as cmd/go does.
const (
	errAccessDenied     syscall.Errno = 5  // ERROR_ACCESS_DENIED
	errSharingViolation syscall.Errno = 32 // ERROR_SHARING_VIOLATION
)

const (
	renameBudget = time.Second          // most time spent waiting in all
	renameFirst  = 2 * time.Millisecond // first wait; each one doubles
	renameMax    = 100 * time.Millisecond
)

// transientRename reports whether err is a Windows refusal that may clear by
// itself. It is always false on other systems, where these numbers mean
// something else.
func transientRename(err error) bool {
	return runtime.GOOS == "windows" &&
		(errors.Is(err, errAccessDenied) || errors.Is(err, errSharingViolation))
}

// osRename is the rename Rename retries; tests swap it to see which callers
// go through Rename.
var osRename = os.Rename

// Rename is os.Rename that, on Windows, waits and tries again (for about a
// second in all) while the rename is refused because another process has the
// destination open. Any other error, and any error elsewhere, is returned at
// once.
func Rename(oldpath, newpath string) error {
	return renameRetry(func() error { return osRename(oldpath, newpath) }, transientRename, time.Sleep, renameBudget)
}

// renameRetry calls rename until it succeeds, fails with an error transient
// does not accept, or the waits between tries add up to budget; then the last
// error is returned. The time spent waiting is counted from the waits
// themselves, never read from a clock.
func renameRetry(rename func() error, transient func(error) bool, sleep func(time.Duration), budget time.Duration) error {
	var spent time.Duration
	wait := renameFirst
	for {
		err := rename()
		if err == nil || !transient(err) || spent >= budget {
			return err
		}
		wait = min(wait, budget-spent)
		sleep(wait)
		spent += wait
		wait = min(wait*2, renameMax)
	}
}
