package cli

import (
	"bytes"
	"unsafe"

	"golang.org/x/sys/unix"
)

func unlockPTY(fd int) (string, error) {
	var name [128]byte
	for _, call := range []struct {
		req uintptr
		arg uintptr
	}{{unix.TIOCPTYGRANT, 0}, {unix.TIOCPTYUNLK, 0}, {unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))}} {
		if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), call.req, call.arg); errno != 0 {
			return "", errno
		}
	}
	name0, _, _ := bytes.Cut(name[:], []byte{0})
	return string(name0), nil
}
