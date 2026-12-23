package daemon

import (
	"net"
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
