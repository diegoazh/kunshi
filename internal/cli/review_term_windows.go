package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// rawMode returns what makes the console hand over each key as typed, arrows
// as the same escape sequences as elsewhere, or nil when in or out is not a
// console. Ctrl-C then arrives as a byte and quits the review.
func rawMode(in, out *os.File) func() (func(), error) {
	if !isTerminal(in) || !isTerminal(out) {
		return nil
	}
	return func() (func(), error) {
		inH, outH := windows.Handle(in.Fd()), windows.Handle(out.Fd())
		var inMode, outMode uint32
		if err := windows.GetConsoleMode(inH, &inMode); err != nil {
			return nil, err
		}
		if err := windows.GetConsoleMode(outH, &outMode); err != nil {
			return nil, err
		}
		raw := inMode&^(windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT|windows.ENABLE_PROCESSED_INPUT) | windows.ENABLE_VIRTUAL_TERMINAL_INPUT
		if err := windows.SetConsoleMode(inH, raw); err != nil {
			return nil, err
		}
		if err := windows.SetConsoleMode(outH, outMode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
			_ = windows.SetConsoleMode(inH, inMode)
			return nil, err
		}
		return func() {
			_ = windows.SetConsoleMode(inH, inMode)
			_ = windows.SetConsoleMode(outH, outMode)
		}, nil
	}
}

// flushInput drops what was typed on in and not read yet.
func flushInput(in *os.File) func() {
	return func() { _ = windows.FlushConsoleInputBuffer(windows.Handle(in.Fd())) }
}

// screenSize is the size of the window out writes to; zeros when unknown.
func screenSize(out *os.File) func() (int, int) {
	return func() (int, int) {
		var info windows.ConsoleScreenBufferInfo
		if err := windows.GetConsoleScreenBufferInfo(windows.Handle(out.Fd()), &info); err != nil {
			return 0, 0
		}
		return int(info.Window.Right-info.Window.Left) + 1, int(info.Window.Bottom-info.Window.Top) + 1
	}
}
