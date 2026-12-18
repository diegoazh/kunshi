//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// ttyPath is the console input device.
const ttyPath = "CONIN$"

// isTerminal reports whether f is a console. NUL is a character device but not
// a console: only a console answers GetConsoleMode.
func isTerminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
