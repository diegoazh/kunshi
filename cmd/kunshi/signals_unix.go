//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// shutdownSignals are the signals that cancel a run so it rolls back and
// cleans up: Ctrl+C, a plain `kill` (SIGTERM) and a closed terminal (SIGHUP).
// SIGHUP is left out when the process inherited it as ignored (nohup, or a
// shell that ignores it): the user asked for the run to survive its terminal,
// and registering the signal would cancel it anyway.
func shutdownSignals() []os.Signal {
	sigs := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		sigs = append(sigs, syscall.SIGHUP)
	}
	return sigs
}
