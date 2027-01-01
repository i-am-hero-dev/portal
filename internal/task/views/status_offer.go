package views

import (
	"slices"

	"iamhero.dev/internal/task/model"
)

// offerDone reports whether the status editor shows the extra "Done…"
// option: a person may close a task from any status, but when done already
// is a normal next step (e.g. from review) it is listed as a plain option.
func offerDone(current string, allowed []string) bool {
	return current != model.StatusDone && !slices.Contains(allowed, model.StatusDone)
}

// offerSomeday reports whether the status menu lists "Someday" (HERO-147):
// any open task may be parked; done/cancelled are reopened first and a
// someday task is already there.
func offerSomeday(current string) bool {
	return !model.IsParked(current) && !model.IsClosed(current)
}

// somedayNeedsReason mirrors the service rule: parking started work needs a
// reason, so the menu asks for it instead of submitting straight away.
func somedayNeedsReason(current string) bool {
	return current == model.StatusInProgress || current == model.StatusReview
}
