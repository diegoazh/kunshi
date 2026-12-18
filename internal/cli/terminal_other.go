//go:build !unix && !windows

package cli

import "os"

const ttyPath = "/dev/tty"

// isTerminal on a system without a terminal check: a character device counts.
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
