//go:build linux

package sessionchannel

import (
	"net"

	"golang.org/x/sys/unix"
)

// PeerPID returns the pid of the process on the other end of a unix
// connection, from SO_PEERCRED: the kernel fills it in, so the peer cannot
// claim another pid.
func PeerPID(conn net.Conn) (int, error) {
	return peerFromRaw(conn, func(fd int) (int, error) {
		cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err != nil {
			return 0, err
		}
		return int(cred.Pid), nil
	})
}
