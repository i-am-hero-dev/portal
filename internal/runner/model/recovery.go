package model

import "time"

// Keeper issues are fixed codes. Tool arguments and local paths stay on disk.
const (
	CodexPipeline     = "codex-session@v1"
	SessionPipeline   = "claude-session@v1" // a hosted Claude session: it can ask a person
	CodexLost         = "codex_lost"
	KeeperNoticeField = "keeperNoticePending"
	KeeperExpired     = "lease_expired"
	KeeperLost        = "keeper_lost"
	KeeperBlocked     = "keeper_blocked"
	KeeperMissing     = "workspace_missing"
	KeeperFailed      = "recovery_failed"
)

// unattended: an orchestrator started the run. No person is beside it, and while
// it waits it keeps one of the few places of its project.
func (r *Run) unattended() bool { return r.Slot != "" && r.Orchestrator == nil }

// GiveUpAt is when iamhero ends a session that lost its agent or its computer,
// zero when it waits for a person as long as it takes, or is over.
func (r *Run) GiveUpAt() time.Time {
	if r.LostAt == nil || !r.givenUp() {
		return time.Time{}
	}
	return r.LostAt.Add(AnswerTime)
}

// LostUndated: iamhero ends the session, but nobody wrote down when it was lost.
// A hub from before LostAt did not.
func (r *Run) LostUndated() bool { return r.LostAt == nil && r.givenUp() }

// givenUp: the session is lost and no person is there to save it.
func (r *Run) givenUp() bool {
	lost := r.State == RunOffline || RecoveryReason(r.KeeperIssue) != ""
	return lost && IsLive(r.State) && r.State != RunExited && r.unattended()
}

// RecoveryReason describes why this session requires a person.
func RecoveryReason(issue string) string {
	switch issue {
	case KeeperExpired:
		return "The runner was out of contact for too long, so iamhero gave this session up."
	case KeeperLost:
		return "The runner lost contact with the agent in the middle of the work. The agent may have stopped or may still run. Check what took effect before the work goes on."
	case KeeperBlocked:
		return "The agent process stopped while waiting for your decision. No approval was granted."
	case KeeperMissing:
		return "The run folder is missing or inaccessible. Nothing was resumed."
	case CodexLost:
		return "The Codex app-server or its thread is unavailable. Nothing was resumed."
	case KeeperFailed:
		return "The saved session could not be restored. Nothing was resumed."
	}
	return ""
}

// RecoveryLabel is shared by run rows, the session page and notifications.
func (r *Run) RecoveryLabel() string {
	if r.KeeperIssue == "" {
		return ""
	}
	switch r.State {
	case RunFailed:
		return "failed"
	case RunOffline, RunRunning, RunPreparing, RunWaiting:
		if r.KeeperIssue == KeeperLost || r.KeeperIssue == KeeperBlocked {
			return "needs you: Retry"
		}
		return "needs you: cannot continue"
	}
	return ""
}
