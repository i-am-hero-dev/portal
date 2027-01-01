package model

// MessageBlock says why this session takes no message now; "" when it does.
func (r *Run) MessageBlock(offline bool) string {
	switch {
	case r.Pipeline == CodexPipeline:
		return "Codex sessions do not take messages from here yet."
	case r.CancelRequested || r.TaskStop:
		return "The session is stopping."
	case !IsLive(r.State) || r.State == RunExited:
		return "The session is not running."
	case offline || r.State == RunOffline:
		return "The runner is offline."
	case r.KeeperIssue != "":
		return "The session lost its agent."
	case r.State != RunRunning || !r.KeeperSession:
		return "The session is not running."
	}
	return ""
}

// RetryBlock says why this session cannot be continued by a retry now; ""
// when it can.
func (r *Run) RetryBlock(offline bool) string {
	switch {
	case r.KeeperIssue == "":
		return "There is nothing to retry."
	case !IsLive(r.State) || r.State == RunExited:
		return "This session cannot be continued. Start a new run from the task."
	case r.CancelRequested || r.TaskStop:
		return "The session is stopping."
	case r.KeeperIssue == KeeperExpired:
		return "It cannot be continued. Stop the run on the task page and start a new one."
	case r.KeeperIssue != KeeperLost && r.KeeperIssue != KeeperBlocked:
		return "This session cannot be continued. Start a new run from the task."
	case offline || r.State == RunOffline:
		return "The runner is offline. Retry works when it is back."
	case r.State != RunRunning || r.Pipeline == CodexPipeline:
		return "This session cannot be continued from here."
	}
	return ""
}
