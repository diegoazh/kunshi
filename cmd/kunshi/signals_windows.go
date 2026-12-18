//go:build windows

package main

import (
	"os"
	"syscall"
)

// shutdownSignals are the signals that cancel a run so it rolls back and
// cleans up. Go maps console close, logoff and shutdown events to SIGTERM.
func shutdownSignals() []os.Signal { return []os.Signal{os.Interrupt, syscall.SIGTERM} }
