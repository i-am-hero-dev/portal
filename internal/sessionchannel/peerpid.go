package sessionchannel

import (
	"fmt"
	"net"
)

// peerFromRaw runs get on the connection's socket descriptor. The
// descriptor is only valid inside Control, so the answer is taken there.
func peerFromRaw(conn net.Conn, get func(fd int) (int, error)) (int, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, fmt.Errorf("not a unix connection")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("raw conn: %w", err)
	}
	var pid int
	var gerr error
	if err := raw.Control(func(fd uintptr) { pid, gerr = get(int(fd)) }); err != nil {
		return 0, fmt.Errorf("control: %w", err)
	}
	if gerr != nil {
		return 0, fmt.Errorf("peer credentials: %w", gerr)
	}
	return pid, nil
}
