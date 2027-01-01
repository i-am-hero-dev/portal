package runnercli

import "iamhero.dev/internal/runner/model"

// testsBlocked holds new test jobs back.
func (l *Loop) testsBlocked() bool { return l.testsHeld() != "" }

// testsHeld says why this machine takes no new test jobs now, "" when it does.
func (l *Loop) testsHeld() string {
	free, err := l.Doctor.FreeGB(l.Cfg.DataDir)
	switch {
	case err == nil && free < float64(l.Cfg.MinFreeGB):
		return model.HeldByDisk
	case l.testsStuck.Load() > 0:
		return model.HeldByJob
	case l.restartDue():
		return model.HeldByRestart
	}
	return ""
}
