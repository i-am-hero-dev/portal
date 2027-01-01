package model

// LastReportField is Run.LastReport in a stored run.
const LastReportField = "lastReport"

// StateRank orders the states a runner reports: preparing, then running or
// waiting (they swap freely while the work goes on), then exited, then
// cleaned. Any other state (queued, failed, cancelled) has no rank: -1.
func StateRank(state string) int {
	switch state {
	case RunPreparing:
		return 0
	case RunRunning, RunWaiting:
		return 1
	case RunExited:
		return 2
	case RunCleaned:
		return 3
	}
	return -1
}

// AgentDone reports whether the agent of a run in this state works no more.
func AgentDone(state string) bool {
	return state == RunFailed || state == RunExited || state == RunCleaned
}
