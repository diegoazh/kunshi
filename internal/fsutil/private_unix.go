//go:build unix

package fsutil

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// ReadableByOthers describes who besides the current user can read the
// directory, or "" when nobody can (or it does not exist or cannot be
// inspected: the caller only warns). It looks at the mode, which is what this
// tool sets (0700) and checks itself, and at the owner. It never changes the
// directory.
func ReadableByOthers(dir string) string {
	st, err := os.Stat(dir)
	if err != nil {
		return ""
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return describeUnix(st.Mode(), uint32(os.Getuid()), os.Getuid())
	}
	return describeUnix(st.Mode(), owner.Uid, os.Getuid())
}

// describeUnix is the decision: a directory owned by someone else, or with any
// group or other permission bit, can be used by other accounts.
func describeUnix(mode fs.FileMode, owner uint32, me int) string {
	var parts []string
	if int(owner) != me {
		parts = append(parts, fmt.Sprintf("its owner, uid %d, who is not you", owner))
	}
	if mode.Perm()&0o077 != 0 {
		parts = append(parts, fmt.Sprintf("group or other users (mode %04o)", mode.Perm()))
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return parts[0] + ", and " + parts[1]
}
