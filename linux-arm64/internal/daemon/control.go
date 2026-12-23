package daemon

import (
	"errors"
	"net"
	"syscall"
)

// peerCredListener only accepts Unix connections whose peer uid matches the
// daemon process uid (SO_PEERCRED).
type peerCredListener struct {
	net.Listener
	uid uint32
}

func (l *peerCredListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uc, ok := conn.(*net.UnixConn)
		if !ok {
			_ = conn.Close()
			continue
		}
		if err := checkPeerUID(uc, l.uid); err != nil {
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}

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
