package runnercli

import (
	"os/exec"
	"runtime"

	"iamhero.dev/internal/runner/model"
)

// Modes are the run modes this machine can do, told to the hub with every
// hello so it leases nothing else (HERO-199): test always, hands-on with
// herdr-app and hc (herdr-core) installed, auto with Apple container (macOS only). A Linux runner
// without them takes test runs only.
func Modes() []string {
	out := []string{model.ModeTest}
	_, app := exec.LookPath("herdr-app")
	_, hc := exec.LookPath("hc")
	if app == nil && hc == nil {
		out = append(out, model.ModeHandsOn)
	}
	if _, err := exec.LookPath("container"); err == nil && runtime.GOOS == "darwin" {
		out = append(out, model.ModeAuto)
	}
	return out
}
