package model

import "time"

// SessionRow is one session as the tenant-wide sessions list shows it: the
// stored session plus its liveness state computed at read time.
type SessionRow struct {
	Session
	// State is active, paused or idle (SessionState at the time of reading).
	State LivenessState
	// Estimate is the watchdog's reading of the session (active, waiting for
	// you, idle, offline, probably stuck), derived from hook events only.
	Estimate Estimate
	// StuckAfter is the silence limit that applied to the session's project.
	StuckAfter time.Duration
	// Projects are the projects the session works in (ProjectsOf).
	// ProjectsKnown false means the rules were not read, which is not the
	// same as "in no project".
	Projects      []ProjectRef
	ProjectsKnown bool
	// What its key lets it be given; NoWork and NoReview are also set while KeyUnknown.
	KeyRole                      string
	NoWork, NoReview, KeyUnknown bool
}
