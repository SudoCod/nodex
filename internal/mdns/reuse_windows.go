//go:build windows

package mdns

import "syscall"

// reuse lets Nodex share port 5353 with Windows' own mDNS service when the
// system allows it; if not, Browse falls back to an ordinary port.
func reuse(_, _ string, c syscall.RawConn) error {
	var err error
	ctrlErr := c.Control(func(fd uintptr) {
		err = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	})
	if ctrlErr != nil {
		return ctrlErr
	}
	return err
}
