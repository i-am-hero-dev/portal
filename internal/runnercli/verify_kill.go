package runnercli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// verifyVMPrefix names every verify VM, so a stop can remove it and the
// startup sweep can find the ones a crashed runner left behind.
const verifyVMPrefix = "iamhero-verify-"

// verifyVMName is a fresh name for one verify command's VM. It holds the run
// id, by which the startup sweep knows whose it is.
func verifyVMName(run string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail on supported systems
	return verifyVMPrefix + strings.Trim(nameSafeRe.ReplaceAllString(strings.ToLower(run+"-"+hex.EncodeToString(b)), "-"), "-")
}

// killWholeGroup makes a host command's timeout or cancel kill its whole
// process group: `sh -c` runs the recipe's children (go test, a dev server)
// as separate processes, and killing only sh leaves them running with the
// output pipe open, so cmd.Run never returns. WaitDelay closes the pipes if
// a straggler still holds them. Same pattern as the run hooks.
func killWholeGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = 5 * time.Second
}

// removeBoxOnCancel makes a timeout or cancel of `docker run` (or Apple's
// `container run`) also remove the verify box. Killing the client alone
// leaves the box running (checked by hand: `container run --rm` killed
// with SIGKILL stays in `container ls`), and a verify box holds 8 GB.
func removeBoxOnCancel(cmd *exec.Cmd, bin, name string) {
	cmd.Cancel = func() error {
		err := cmd.Process.Kill()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, bin, "rm", "-f", name).Run() //nolint:gosec // docker or container, name made by the runner
		return err
	}
	cmd.WaitDelay = 5 * time.Second
}

// box is the CLI that runs a verify container.
func (v *verifier) box() string {
	if v.Runtime == SandboxApple {
		return "container"
	}
	return "docker"
}
