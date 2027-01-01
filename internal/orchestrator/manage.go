package orchestrator

import (
	"time"

	"iamhero.dev/internal/orchestrator/model"
)

// Saving says how settings are stored.
type Saving struct {
	// TellAgain are the notices the owner may get once more today.
	TellAgain []model.Notice
	// At is when their limits were set.
	At time.Time
	// Paused stores the pause too.
	Paused bool
	// Change is kept with them; nil: nothing changed.
	Change *model.Change
}

// Patch is a change of some settings by the project manager's key; nil = as it is.
type Patch struct {
	On, Paused           *bool
	Goal                 *string
	Executors, Heartbeat *int
	DailyUSD, ReviewUSD  *float64 // only a lower one
	Uses                 []SessionUse
	Session              string // the session of the caller, for the log
}

// SessionUse is what a session is for: model.UseTasks, model.UseReviews, or ""
// for one that is not to be used.
type SessionUse struct{ ID, Use string }
