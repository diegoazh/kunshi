//go:build !windows

package runlock

import (
	"errors"
	"os"
	"syscall"
)

// linkKind names what the lock file must not be, for the error message.
const linkKind = "symlink"

// openLockFile opens (creating it) the lock file without following a symlink:
// O_NOFOLLOW closes the gap between the early Lstat check and the open.
func openLockFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if errors.Is(err, syscall.ELOOP) {
		return nil, errLink
	}
	return f, err
}
