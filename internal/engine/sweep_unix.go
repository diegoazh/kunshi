//go:build !windows

package engine

import (
	"os"
	"syscall"
)

// currentUID is a variable so a test can present another user.
var currentUID = os.Getuid

func ownerIsCurrentUser(_ string, st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == currentUID()
}
