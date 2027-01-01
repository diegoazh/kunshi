//go:build darwin || linux

package cli

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// pty is a new pseudo-terminal pair.
func pty(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo-terminals:", err)
	}
	t.Cleanup(func() { master.Close() })
	name, err := unlockPTY(int(master.Fd()))
	if err != nil {
		t.Skip("no pseudo-terminals:", err)
	}
	slave, err = os.OpenFile(name, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { slave.Close() })
	return master, slave
}

func TestRawModeHandsOverEachKeyAndPutsTheTerminalBack(t *testing.T) {
	master, slave := pty(t)
	raw := rawMode(slave, slave)
	if raw == nil {
		t.Fatal("a terminal")
	}
	before, err := unix.IoctlGetTermios(int(slave.Fd()), getTermios)
	if err != nil {
		t.Fatal(err)
	}
	restore, err := raw()
	if err != nil {
		t.Fatal(err)
	}
	// Ctrl-C and Enter arrive as typed, without waiting for a whole line.
	for _, key := range []byte{3, '\r', 'q'} {
		if _, err := master.Write([]byte{key}); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, 8)
		n, err := slave.Read(got)
		if err != nil || n != 1 || got[0] != key {
			t.Errorf("key %d: %q %v", key, got[:n], err)
		}
	}
	restore()
	after, err := unix.IoctlGetTermios(int(slave.Fd()), getTermios)
	if err != nil || after.Lflag != before.Lflag || after.Iflag != before.Iflag {
		t.Errorf("not restored: %+v %v", after, err)
	}
}

func TestRawModeNeedsATerminalOnBothSides(t *testing.T) {
	_, slave := pty(t)
	file, err := os.CreateTemp(t.TempDir(), "f")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if rawMode(file, slave) != nil || rawMode(slave, file) != nil {
		t.Error("not a terminal")
	}
	raw := rawMode(slave, slave)
	slave.Close()
	if _, err := raw(); err == nil {
		t.Error("a closed terminal")
	}
}

func TestFlushDropsWhatWasTypedAhead(t *testing.T) {
	master, slave := pty(t)
	restore, err := rawMode(slave, slave)()
	if err != nil {
		t.Fatal(err)
	}
	defer restore()
	if _, err := master.Write([]byte("\r\r\r")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // let the keys reach the input queue
	flushInput(slave)()
	if _, err := master.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 8)
	if n, err := slave.Read(got); err != nil || string(got[:n]) != "q" {
		t.Errorf("%q %v", got[:n], err)
	}
}

func TestScreenSizeIsAskedToTheTerminal(t *testing.T) {
	_, slave := pty(t)
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 40, Row: 12}); err != nil {
		t.Fatal(err)
	}
	if cols, rows := screenSize(slave)(); cols != 40 || rows != 12 {
		t.Errorf("%d x %d", cols, rows)
	}
	slave.Close()
	if cols, rows := screenSize(slave)(); cols != 0 || rows != 0 {
		t.Errorf("closed: %d x %d", cols, rows)
	}
}
