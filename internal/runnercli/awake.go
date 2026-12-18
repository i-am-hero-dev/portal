package runnercli

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"

	"go.uber.org/zap"
)

// stayAwake keeps the machine from idle sleep while a run works and returns
// what lets it sleep again. A Mac with a short sleep timer went into deep
// idle in the middle of a run: the runner stopped its heartbeat, and the hub
// failed the run as "the runner stopped answering". caffeinate -i holds an
// idle-sleep assertion only (the display may still turn off); -w ties it to
// the runner's process, so a crashed runner never leaves the Mac awake for
// good. Other systems (the Linux runners are servers) need nothing.
func stayAwake(log *zap.Logger) func() {
	if runtime.GOOS != "darwin" {
		return func() {}
	}
	// #nosec G204 -- fixed binary, the argument is our own pid.
	cmd := exec.Command("/usr/bin/caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		log.Warn("keep the machine awake for the run", zap.Error(err))
		return func() {}
	}
	return func() {
		if err := cmd.Process.Kill(); err != nil {
			log.Debug("stop caffeinate", zap.Error(err))
		}
		if err := cmd.Wait(); err != nil {
			log.Debug("caffeinate exited", zap.Error(err))
		}
	}
}
