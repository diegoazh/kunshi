//go:build unix

package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// ttyPath is the process's controlling terminal, when there is one.
const ttyPath = "/dev/tty"

// isTerminal reports whether f is a terminal. A character device is not
// enough (/dev/null is one): only a terminal answers the window-size ioctl.
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	return err == nil
}
