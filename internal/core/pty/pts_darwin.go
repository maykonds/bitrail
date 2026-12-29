//go:build darwin

package pty

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func ptsnameAndUnlock(fd uintptr) (string, error) {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, unix.TIOCPTYGRANT, 0); errno != 0 {
		return "", errno
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, unix.TIOCPTYUNLK, 0); errno != 0 {
		return "", errno
	}
	var buf [128]byte
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
		return "", errno
	}
	return unix.ByteSliceToString(buf[:]), nil
}
