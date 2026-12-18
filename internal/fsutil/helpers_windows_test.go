//go:build windows

package fsutil

import (
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

func exec_(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// shortPath returns the 8.3 spelling of p, or "" when there is none.
func shortPath(p string) string {
	k := syscall.NewLazyDLL("kernel32.dll").NewProc("GetShortPathNameW")
	in, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 1024)
	n, _, _ := k.Call(uintptr(unsafe.Pointer(in)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || int(n) > len(buf) {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}
