//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package cli

import "golang.org/x/sys/unix"

const getTermios, setTermios = unix.TIOCGETA, unix.TIOCSETA

// flushQueue drops the input the terminal holds unread.
func flushQueue(fd int) error {
	const reading = 1 // FREAD
	return unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, reading)
}
