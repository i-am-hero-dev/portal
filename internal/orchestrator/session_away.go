package orchestrator

import (
	"time"

	"iamhero.dev/internal/orchestrator/model"
)

// GoneShown is how long a gone session stays in the lists people and agents read.
const GoneShown = 24 * time.Hour

// goneForgotten is how long a gone session keeps its place in a full list of choices.
const goneForgotten = 7 * 24 * time.Hour

// Forgotten reports whether a full list may drop it for a new session.
func (s Session) Forgotten(now time.Time) bool {
	return s.Ended || !s.GoneSince.IsZero() && now.Sub(s.GoneSince) >= goneForgotten
}

// Away reports whether the session is not there to be given anything.
func (s Session) Away() bool { return s.Ended || !s.GoneSince.IsZero() }

// Expired reports whether it left those lists; a stored choice of it stays.
func (s Session) Expired(now time.Time) bool {
	return !s.GoneSince.IsZero() && now.Sub(s.GoneSince) >= GoneShown
}

// Refuses reports whether its key is known not to allow this use.
func (s Session) Refuses(use string) bool {
	return !s.KeyUnknown && (use == model.UseTasks && s.NoWork || use == model.UseReviews && s.NoReview)
}

// Unused reports whether its key is known to allow no use.
func (s Session) Unused() bool { return s.Refuses(model.UseTasks) && s.Refuses(model.UseReviews) }
