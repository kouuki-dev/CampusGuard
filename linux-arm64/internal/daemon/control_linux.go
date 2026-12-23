//go:build linux

package daemon

import (
	"errors"
	"net"
	"syscall"
)

func checkPeerUID(conn *net.UnixConn, want uint32) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var ucred *syscall.Ucred
	var sockErr error
	err = raw.Control(func(fd uintptr) {
		ucred, sockErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil {
		return err
	}
	if sockErr != nil {
		return sockErr
	}
	if ucred == nil || ucred.Uid != want {
		return errors.New("peer uid mismatch")
	}
	return nil
}
