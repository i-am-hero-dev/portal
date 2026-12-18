package views

import (
	"strings"

	"iamhero.dev/internal/runner/model"
)

// TakeOverable is the newest finished auto run whose agent session can be
// continued by hand (it had a repo, so its clone folder stays), or nil.
// A later hands-on run of the task means it was taken over already.
func (d *RunsData) TakeOverable() *model.Run {
	for _, r := range d.Runs {
		if model.IsLive(r.State) {
			return nil
		}
		// A hands-on run that never got a session (it could not start, e.g.
		// herdr was not running) took nothing over: the agent run stays
		// takeable (HERO-224 prod check).
		if r.Mode == model.ModeHandsOn && r.SessionID == "" {
			continue
		}
		if r.Mode == model.ModeHandsOn {
			return nil
		}
		if r.Mode == model.ModeAuto && r.SessionID != "" && len(r.Repos) > 0 {
			return r
		}
	}
	return nil
}

// liveTakeOverable: a live agent run the owner may take over now (HERO-224):
// it has a session and a repo folder, is past the start (queued/preparing:
// nothing to take over yet) and not already stopping. Pressing it stops the agent; the hub queues the take-over when
// the runner reports the run cleaned.
func liveTakeOverable(r *model.Run) bool {
	return r.Mode == model.ModeAuto && r.SessionID != "" && len(r.Repos) > 0 && r.RunnerID != nil &&
		!r.CancelRequested && (r.State == model.RunRunning || r.State == model.RunWaiting)
}

// shownState is the state the runs line shows for a finished run: a run the
// runner could not start (herdr not open, a bad recipe…) ends "cleaned" on
// the runner's side, but for the owner it failed, so it reads "failed".
func shownState(r *model.Run) string {
	if r.State == model.RunCleaned && strings.HasPrefix(r.Reason, "could not start") {
		return model.RunFailed
	}
	// A run whose agent or verify ended non-zero (verify stopped improving,
	// the agent failed) is not a green "cleaned" (HERO-285 review).
	if (r.State == model.RunCleaned || r.State == model.RunExited) && r.ExitCode != nil && *r.ExitCode != 0 {
		return model.RunFailed
	}
	return r.State
}
