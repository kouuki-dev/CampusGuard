//go:build darwin

package network

import (
	"fmt"
	"net"
	"syscall"
)

// IP_BOUND_IF is the Darwin socket option that binds a socket to an interface.
const ipBoundIf = 25

func bindDialControl(iface string, v4 net.IP) func(network, address string, c syscall.RawConn) error {
	if iface == "" {
		return nil
	}
	return func(network, address string, c syscall.RawConn) error {
		ifc, err := net.InterfaceByName(iface)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrBind, err)
		}
		var bindErr error
		if err := c.Control(func(fd uintptr) {
			if e := syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, ipBoundIf, ifc.Index); e != nil {
				if v4 != nil {
					// Fall back to LocalAddr source-IP binding.
					return
				}
				bindErr = fmt.Errorf("%w: IP_BOUND_IF %s: %v", ErrBind, iface, e)
			}
		}); err != nil {
			return fmt.Errorf("%w: %v", ErrBind, err)
		}
		return bindErr
	}
}
