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
		if r.CanHandOff() {
			if r.Hosted.Kept {
				return r
			}
			continue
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
	if r.CanHandOff() {
		return r.RunnerID != nil && !r.CancelRequested && !r.TaskStop && (r.State == model.RunRunning || r.State == model.RunPreparing && r.KeeperIssue != "")
	}
	return r.Mode == model.ModeAuto && r.SessionID != "" && len(r.Repos) > 0 && r.RunnerID != nil &&
		!r.CancelRequested && (r.State == model.RunRunning || r.State == model.RunWaiting)
}

// shownState is the state the runs line shows for a finished run: a run the
// runner could not start (herdr not open, a bad recipe…) ends "cleaned" on
// the runner's side, but for the owner it failed, so it reads "failed".
func shownState(r *model.Run) string {
	if r.State == model.RunCleaned && strings.HasPrefix(r.Reason, model.CouldNotStart) {
		return model.RunFailed
	}
	// A run whose agent or verify ended non-zero (verify stopped improving,
	// the agent failed) is not a green "cleaned" (HERO-285 review).
	if (r.State == model.RunCleaned || r.State == model.RunExited) && r.ExitCode != nil && *r.ExitCode != 0 {
		return model.RunFailed
	}
	return r.State
}

// Refuse fills Refused for the runs person cannot continue by hand; the
// service refuses the same ones.
func (d *RunsData) Refuse(person string, active []*model.Runner) {
	d.Refused = map[string]model.Refusal{}
	for _, r := range d.Runs {
		if !r.CanHandOff() && !r.OpensHandOff() {
			continue
		}
		if no := model.HandOffRefusal(r, person, active, d.Now); no != nil {
			d.Refused[r.ID.Hex()] = *no
		}
	}
}

// liveTakeOverShown: a live run whose refusal is worth saying, also while its
// machine is away.
func liveTakeOverShown(r *model.Run) bool {
	return liveTakeOverable(r) || r.State == model.RunOffline && !r.CancelRequested
}

// endedTakeOverConfirm is the question Take over asks after a run.
func endedTakeOverConfirm(r *model.Run) string {
	return "Open the agent's session in herdr on " + r.RunnerName + "? It continues as your own claude (your login, settings and MCP servers)."
}

// takeOverWaits is what happens after Take over was pressed on a live run.
func takeOverWaits(r *model.Run) string {
	if r.CanHandOff() && !r.CancelRequested {
		return "opens in herdr on " + r.RunnerName + " when this turn ends. Stop ends the turn now; the session still opens."
	}
	return "take-over opens in herdr when the agent stops"
}

// stopConfirm is the question Stop asks.
func stopConfirm(r *model.Run) string {
	if r.TakeOverAfter {
		return "End this turn now? The session still opens in herdr on " + r.RunnerName + "."
	}
	return "Stop this run? The agent stops at the next heartbeat."
}

func liveTakeOverLabel(r *model.Run) string {
	if r.CanHandOff() && r.KeeperIssue == "" {
		return "Take over after this turn"
	}
	return "Stop and take over"
}

func liveTakeOverConfirm(r *model.Run) string {
	first := "Stop the agent and open its session in herdr on "
	if r.CanHandOff() && r.KeeperIssue == "" {
		first = "Let the agent finish this turn, then open its session in herdr on "
	}
	return first + r.RunnerName + "? It continues as your own claude (your login, settings and MCP servers)."
}
