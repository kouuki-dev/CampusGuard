//go:build linux

package network

import (
	"errors"
	"fmt"
	"net"
	"syscall"
)

func bindDialControl(iface string, v4 net.IP) func(network, address string, c syscall.RawConn) error {
	if iface == "" {
		return nil
	}
	return func(network, address string, c syscall.RawConn) error {
		var bindErr error
		if err := c.Control(func(fd uintptr) {
			if e := syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface); e != nil {
				if errors.Is(e, syscall.EPERM) && v4 != nil {
					// Fallback to LocalAddr source binding.
					return
				}
				bindErr = fmt.Errorf("%w: SO_BINDTODEVICE %s: %v", ErrBind, iface, e)
			}
		}); err != nil {
			return fmt.Errorf("%w: %v", ErrBind, err)
		}
		return bindErr
	}
}
