package model

// SessionRow is one session as the tenant-wide sessions list shows it: the
// stored session plus its liveness state computed at read time.
type SessionRow struct {
	Session
	// State is active, paused or idle (SessionState at the time of reading).
	State LivenessState
}
