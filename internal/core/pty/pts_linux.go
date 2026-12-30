//go:build linux

package pty

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func ptsnameAndUnlock(fd uintptr) (string, error) {
	var unlock int32 = 0
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, unix.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		return "", errno
	}
	var ptyno uint32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, unix.TIOCGPTN, uintptr(unsafe.Pointer(&ptyno))); errno != 0 {
		return "", errno
	}
	return fmt.Sprintf("/dev/pts/%d", ptyno), nil
}
