//go:build darwin || dragonfly || freebsd || netbsd || openbsd || linux

package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// rawMode returns what makes in hand over each key as typed, or nil when in or
// out is not a terminal. Signal keys arrive as bytes too, so Ctrl-C quits the
// review and leaves the terminal as it was. Output processing is untouched.
func rawMode(in, out *os.File) func() (func(), error) {
	if !isTerminal(in) || !isTerminal(out) {
		return nil
	}
	return func() (func(), error) {
		fd := int(in.Fd())
		old, err := unix.IoctlGetTermios(fd, getTermios)
		if err != nil {
			return nil, err
		}
		raw := *old
		raw.Lflag &^= unix.ICANON | unix.ECHO | unix.ISIG | unix.IEXTEN
		raw.Iflag &^= unix.IXON | unix.ICRNL
		raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
		if err := unix.IoctlSetTermios(fd, setTermios, &raw); err != nil {
			return nil, err
		}
		return func() { _ = unix.IoctlSetTermios(fd, setTermios, old) }, nil
	}
}

// flushInput drops what was typed on in and not read yet.
func flushInput(in *os.File) func() {
	return func() { _ = flushQueue(int(in.Fd())) }
}

// screenSize is the size of the terminal out writes to; zeros when unknown.
func screenSize(out *os.File) func() (int, int) {
	return func() (int, int) {
		ws, err := unix.IoctlGetWinsize(int(out.Fd()), unix.TIOCGWINSZ)
		if err != nil {
			return 0, 0
		}
		return int(ws.Col), int(ws.Row)
	}
}
