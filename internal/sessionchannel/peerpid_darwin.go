//go:build darwin

package sessionchannel

import (
	"net"

	"golang.org/x/sys/unix"
)

// PeerPID returns the pid of the process on the other end of a unix
// connection. macOS names it LOCAL_PEERPID; the kernel fills it in, so the
// peer cannot claim another pid.
func PeerPID(conn net.Conn) (int, error) {
	return peerFromRaw(conn, func(fd int) (int, error) {
		return unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	})
}
