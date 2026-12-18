//go:build unix

package hookcli

import (
	"os/exec"
	"syscall"
)

// detach puts the child in its own session so it survives the hook's end and
// gets no terminal signals.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
