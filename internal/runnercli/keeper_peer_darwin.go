package runnercli

import "golang.org/x/sys/unix"

func keeperPeerPID(fd int) (int, error) {
	return unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
}

func keeperManager() string { return "launchd" }
