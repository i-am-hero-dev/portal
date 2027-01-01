package automerge

import (
	"slices"
	"time"
)

const (
	conclusionCancelled = "cancelled"
	// cancelWait is why a head is not judged right after a check was cancelled: the
	// newer run that made GitHub cancel it is listed some seconds later. No event says
	// that none comes, so the workflow looks again (with the budget of mergeWait).
	cancelWait = "a check was cancelled, and its newer run may still start"
	// cancelGrace is how long that run is waited for, and replaceSlack how much
	// earlier than the end of the cancelled one it may start: the times are of
	// different machines.
	cancelGrace  = 45 * time.Second
	replaceSlack = 10 * time.Second
)

// withoutReplaced leaves out the cancelled checks that a newer run replaced: one of
// the same name and app that started when the cancelled one was over. Two workflows can
// have a check of the same name: see sameWorkflow. A failed one is never replaced here.
func (f *Facts) withoutReplaced(pr *PRState, checks []Check) []Check {
	return slices.DeleteFunc(slices.Clone(checks), func(c Check) bool { //nolint:gocritic // at most MaxChecks small rows
		return c.cancelled() && !c.CompletedAt.IsZero() && slices.ContainsFunc(checks, func(n Check) bool { //nolint:gocritic // as above
			return n.Name == c.Name && n.AppID == c.AppID && f.sameWorkflow(pr, &c, &n) && !n.cancelledBy(&c) && n.startedAfter(&c)
		})
	})
}

func (c *Check) cancelled() bool {
	return c.Status == "completed" && c.Conclusion == conclusionCancelled
}

// cancelledBy: c is the check o itself, or was cancelled before it.
func (c *Check) cancelledBy(o *Check) bool {
	return c.cancelled() && !c.CompletedAt.After(o.CompletedAt)
}

// startedAfter: c started when o was over, or waits for its start.
func (c *Check) startedAfter(o *Check) bool {
	return c.StartedAt.IsZero() && c.Status != "completed" || !c.StartedAt.Before(o.CompletedAt.Add(-replaceSlack))
}

// justCancelled: a check was cancelled so lately that its newer run may be missing.
func justCancelled(checks []Check, now time.Time) bool {
	return slices.ContainsFunc(checks, func(c Check) bool {
		return c.cancelled() && !c.CompletedAt.IsZero() && now.Before(c.CompletedAt.Add(cancelGrace))
	}) //nolint:gocritic // as above
}
