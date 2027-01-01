package reaction

import (
	"slices"
	"strings"
	"time"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// byLine sorts the pushes by pull request and by the default branch of each repo.
func byLine(pushes []Push) [][]Push {
	var out [][]Push
	for _, x := range pushes {
		if i := slices.IndexFunc(out, func(l []Push) bool { return l[0].sameLine(&x) }); i >= 0 {
			out[i] = append(out[i], x)
		} else {
			out = append(out, []Push{x})
		}
	}
	return out
}

func (x *Push) sameLine(o *Push) bool { return x.PR == o.PR && strings.EqualFold(x.Repo, o.Repo) }

// handedOver: the last commit of the pull request that the pushes are about counts as a
// hand-over; else it may answer last, the newest verdict. This is read from what is stored,
// at each look anew: a signal can come late, and then the pull request has a newer commit
// than the one it tells of. So the pushes get the time of the last commit.
func handedOver(t *taskmodel.Task, rec *deliverymodel.Delivery, last *taskmodel.Comment, pushes []Push) bool {
	if pr := rec.FindPR(pushes[0].Repo, pushes[0].PR); pr != nil && !pr.HeadAt.IsZero() {
		for i := range pushes {
			pushes[i].At = pr.HeadAt
		}
	}
	var back time.Time
	if last != nil && last.Review.Verdict == taskmodel.ReviewBack {
		back = last.CreatedAt
	}
	return t.WorkStatus() == taskmodel.StatusReview ||
		slices.ContainsFunc(pushes, func(x Push) bool { return pushedInReview(t, x.At, back) })
}

// pushedInReview: the task was in review at that time. After a back it is so only when it
// was moved to review again: the verdict is stored a moment before the move that it makes.
func pushedInReview(t *taskmodel.Task, at, back time.Time) bool {
	var last *taskmodel.StatusChange
	for i := range t.StatusHistory {
		c := &t.StatusHistory[i]
		if !c.ChangedAt.After(at) && (last == nil || !c.ChangedAt.Before(last.ChangedAt)) {
			last = c
		}
	}
	if last == nil || last.To != taskmodel.StatusReview {
		return false
	}
	return back.IsZero() || !at.After(back) || last.ChangedAt.After(back)
}
