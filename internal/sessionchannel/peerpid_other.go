//go:build !darwin && !linux

package sessionchannel

import (
	"errors"
	"net"
)

// PeerPID is not available here; a reply is then refused, never trusted on
// the frame's own claim.
func PeerPID(net.Conn) (int, error) {
	return 0, errors.New("peer pid is not supported on this OS")
}
