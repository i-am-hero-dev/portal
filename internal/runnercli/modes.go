package runnercli

import (
	"os/exec"
	"runtime"

	"iamhero.dev/internal/runner/model"
)

// Modes are the run modes this machine can do, told to the hub with every
// hello so it leases nothing else (HERO-199): test always, hands-on with
// herdr-app and hc (herdr-core) installed, auto with Docker or Apple container. A Linux runner
// without them takes test runs only.
func Modes() []string {
	out := []string{model.ModeTest}
	_, app := exec.LookPath("herdr-app")
	_, hc := exec.LookPath("hc")
	if app == nil && hc == nil {
		out = append(out, model.ModeHandsOn)
	}
	// The agent box runs in Docker (or Apple container on a Mac set to it).
	_, docker := exec.LookPath("docker")
	_, apple := exec.LookPath("container")
	if docker == nil || (apple == nil && runtime.GOOS == "darwin") {
		out = append(out, model.ModeAuto)
	}
	return out
}
