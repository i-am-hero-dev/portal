package handlers

import (
	"errors"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/views"
)

// refused is the page after a decision that was not taken. A refusal of the
// plan keeps the code in the field: it is still valid, so the person can
// approve it again after freeing a place.
func refused(code string, err error) views.PageData {
	d := views.PageData{Error: pairError(err)}
	if runner.PlanRefusal(err) != "" {
		d.Code = code
	}
	return d
}

// pairError is the line shown for a failed lookup or decision. Other errors
// are not spelled out on the page.
func pairError(err error) string {
	switch {
	case errors.Is(err, runner.ErrPairNotFound):
		return "No machine is waiting with this code. Codes last 10 minutes: run iamhero connect again."
	case errors.Is(err, runner.ErrPairDecided):
		return "This code was already approved or denied."
	case errors.Is(err, runner.ErrRateLimited):
		return "Too many tries. Wait a few minutes."
	}
	if line := runner.PlanRefusal(err); line != "" {
		return line
	}
	return "Could not check the code. Try again."
}
