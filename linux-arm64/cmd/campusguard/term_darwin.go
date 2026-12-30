//go:build darwin

package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

func readHiddenPassword(prompt string) string {
	fmt.Fprint(os.Stderr, prompt)
	fd := os.Stdin.Fd()
	var old syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCGETA), uintptr(unsafe.Pointer(&old))); errno != 0 {
		r := bufio.NewReader(os.Stdin)
		line, _ := r.ReadString('\n')
		return strings.TrimRight(line, "\r\n")
	}
	nt := old
	nt.Lflag &^= syscall.ECHO
	nt.Lflag |= syscall.ICANON | syscall.ISIG
	nt.Iflag |= syscall.ICRNL
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCSETA), uintptr(unsafe.Pointer(&nt)))
	r := bufio.NewReader(os.Stdin)
	line, _ := r.ReadString('\n')
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCSETA), uintptr(unsafe.Pointer(&old)))
	fmt.Fprintln(os.Stderr)
	return strings.TrimRight(line, "\r\n")
}
