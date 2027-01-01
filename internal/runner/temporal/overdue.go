package temporal

import (
	"fmt"
	"time"

	"iamhero.dev/internal/runner/model"
)

// Overdue returns why a live run is past its deadline, or "".
func Overdue(r *model.Run, now time.Time) string {
	switch r.State {
	case model.RunQueued:
		waited := now.Sub(r.QueuedSince())
		if r.Review != nil { // a busy machine takes it later; its reviewer's time is the limit
			if waited > model.ReviewTime {
				return fmt.Sprintf("no runner took it within %d minutes", int(model.ReviewTime.Minutes()))
			}
			return ""
		}
		if r.CommitReview != nil {
			if waited > model.CommitReviewWait {
				return fmt.Sprintf("its machine did not take it within %d minutes", int(model.CommitReviewWait.Minutes()))
			}
			return ""
		}
		if r.ReviewsEpic() {
			if waited > model.EpicReviewWait {
				return fmt.Sprintf("its machine did not take it within %d hours", int(model.EpicReviewWait.Hours()))
			}
			return ""
		}
		if waited > LeaseTimeout {
			return "no runner took it within 10 minutes"
		}
	case model.RunPreparing, model.RunRunning, model.RunWaiting:
		if r.LastBeatAt == nil || now.Sub(*r.LastBeatAt) > BeatTimeout {
			return "the runner stopped answering (no heartbeat for 90 s)"
		}
	case model.RunExited:
		limit := CleanupTimeout
		if r.Orchestrator != nil {
			limit = model.OrchestratorCleanup
		}
		// From the last word of the runner: a Stop changes the run too, and
		// must not give it more time.
		heard := r.UpdatedAt
		if r.LastBeatAt != nil {
			heard = *r.LastBeatAt
		}
		if now.Sub(heard) > limit {
			late := fmt.Sprintf("the runner did not report cleanup within %d minutes", int(limit.Minutes()))
			// Why it ended badly stays: it can ask the owner to do something.
			if r.Reason != "" && r.ExitCode != nil && *r.ExitCode != 0 {
				return r.Reason + "; " + late
			}
			return late
		}
	}
	return ""
}
