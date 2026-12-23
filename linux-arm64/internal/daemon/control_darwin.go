//go:build darwin

package daemon

import (
	"errors"
	"net"
	"syscall"
	"unsafe"
)

const (
	solLocal      = 0
	localPeercred = 1
)

type darwinXucred struct {
	Version uint32
	Uid     uint32
	Ngroups int16
	_       int16
	Groups  [16]uint32
}

func checkPeerUID(conn *net.UnixConn, want uint32) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var cred darwinXucred
	var sockErr error
	err = raw.Control(func(fd uintptr) {
		siz := uint32(unsafe.Sizeof(cred))
		_, _, errno := syscall.Syscall6(
			syscall.SYS_GETSOCKOPT,
			fd,
			uintptr(solLocal),
			uintptr(localPeercred),
			uintptr(unsafe.Pointer(&cred)),
			uintptr(unsafe.Pointer(&siz)),
			0,
		)
		if errno != 0 {
			sockErr = errno
		}
	})
	if err != nil {
		return err
	}
	if sockErr != nil {
		return sockErr
	}
	if cred.Uid != want {
		return errors.New("peer uid mismatch")
	}
	return nil
}
