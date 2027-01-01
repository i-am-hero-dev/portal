package testshell

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// own makes this process the parent of every descendant whose own parent ends.
func own([]string) error { return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) }

// Responsible is 0: on Linux the parents tell enough.
func Responsible(int) int { return 0 }

func replaceFD(from, to int) error { return syscall.Dup3(from, to, 0) }
