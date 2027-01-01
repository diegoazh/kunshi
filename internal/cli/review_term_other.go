//go:build !(darwin || dragonfly || freebsd || netbsd || openbsd || linux || windows)

package cli

import "os"

// rawMode is not implemented here: review lists what is pending instead.
func rawMode(_, _ *os.File) func() (func(), error) { return nil }

func flushInput(*os.File) func() { return nil }

func screenSize(*os.File) func() (int, int) { return nil }
