package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// sent is the newest merge call in the entry whose end the record does not know, nil when
// there is none. It may lie below a verdict that was given without reading the pull request.
func (a *AutoMerge) sent() *AutoMerge {
	if a.Outcome == AutoMergeMerging {
		return a
	}
	if a.Outcome == AutoMergeMerged {
		return nil
	}
	for i := len(a.Under) - 1; i >= 0; i-- {
		if a.Under[i].Outcome == AutoMergeMerging {
			return &a.Under[i]
		}
	}
	return nil
}

// Sent is the merge call of iamhero for the head that may have merged it, nil when there
// is none: a look that finds the head merged knows by it that the merge was ours.
func (d *Delivery) Sent(repo string, number int, sha string) *AutoMerge {
	have := d.FindAutoMerge(repo, number, sha)
	if have == nil {
		return nil
	}
	return have.sent()
}

// keptUnder is what stays below the verdict a: the merge call of its head without an answer.
func (d *Delivery) keptUnder(a *AutoMerge) []AutoMerge {
	sent := d.Sent(a.Repo, a.Number, a.SHA)
	if sent == nil {
		return nil
	}
	kept := *sent
	kept.Under = nil
	return []AutoMerge{kept}
}

// NotMergedAt: a look that began at seen found the pull request not merged. The calls that
// were over by then did not merge it, at any head, and whoever merges it later is somebody
// else: they go, also while the task is told about them. It reports whether any went.
func (d *Delivery) NotMergedAt(repo string, number int, seen time.Time) bool {
	ended := func(e AutoMerge) bool {
		return e.Outcome == AutoMergeMerging && !seen.Before(e.At.Add(mergeCall))
	}
	went := false
	for i := len(d.AutoMerges) - 1; i >= 0; i-- {
		e := &d.AutoMerges[i]
		if e.Repo != repo || e.Number != number {
			continue
		}
		stack := d.stack(repo, number, e.SHA)
		left := slices.DeleteFunc(slices.Clone(stack), ended)
		if len(left) == len(stack) {
			continue
		}
		went = true
		if len(left) == 0 {
			d.AutoMerges = slices.Delete(d.AutoMerges, i, i+1)
			continue
		}
		last := len(left) - 1
		*e = left[last]
		e.Under = left[:last:last]
	}
	return went
}

// telling: a look tells the task about the head now.
func (a *AutoMerge) telling(now time.Time) bool {
	return !a.Telling.IsZero() && now.Before(a.At.Add(mergeCall))
}

// tellingAny: a look tells the task about some head of the pull request now. What it says
// of an old head, "not merged", would come after the news of the merge.
func (d *Delivery) tellingAny(repo string, number int, now time.Time) bool {
	return slices.ContainsFunc(d.AutoMerges, func(e AutoMerge) bool { return e.Repo == repo && e.Number == number && e.telling(now) })
}

// mergingAny: a merge call of some head of the pull request may be going on now.
func (d *Delivery) mergingAny(repo string, number int, now time.Time) bool {
	return slices.ContainsFunc(d.AutoMerges, func(e AutoMerge) bool { return e.Repo == repo && e.Number == number && e.MergeGoingOn(now) })
}

// SaysOther: Settle refused a because the head is merged, or because another look tells
// the task something else about it now. Then a is not needed any more.
func (d *Delivery) SaysOther(a *AutoMerge) bool {
	have := d.FindAutoMerge(a.Repo, a.Number, a.SHA)
	if have == nil || d.UnansweredTold(a.Repo, a.Number, a.At) {
		return false
	}
	return have.Outcome == AutoMergeMerged || have.telling(a.At) && (have.Outcome != a.Outcome || have.Reason != a.Reason)
}

// UnansweredHold is on a pull request while a look tells the task that a merge call got no
// answer and nobody knows how it ended. It lies beside the entries of AutoMerges, which
// other looks replace, take back or forget while it goes on.
type UnansweredHold struct {
	Repo   string        `bson:"repo"`
	Number int           `bson:"number"`
	By     bson.ObjectID `bson:"by"`
	Since  time.Time     `bson:"since"` // it means nothing once it is as old as mergeCall
}

// HoldUnanswered takes the pull request for the look by. The hold counts for every head: no
// merge starts, no other verdict is told and no merge is announced until LeaveUnanswered
// ends it. It is refused when the pull request is merged (ErrMerged) or a merge of it waits
// to be finished (ErrToFinish), a look is busy with any head of it (ErrBusy), or no call is
// without an answer (ErrGone).
func (d *Delivery) HoldUnanswered(repo string, number int, by bson.ObjectID, now time.Time) error {
	switch {
	case d.mergedPR(repo, number):
		return ErrMerged
	case d.ToFinish(repo, number):
		return ErrToFinish
	case d.UnansweredTold(repo, number, now):
		return ErrBusy
	}
	sent := false
	for i := range d.AutoMerges {
		e := &d.AutoMerges[i]
		if e.Repo != repo || e.Number != number {
			continue
		}
		if e.Outcome == AutoMergeMerged {
			return ErrMerged
		}
		if e.busy(now) {
			return ErrBusy
		}
		sent = sent || e.sent() != nil
	}
	if !sent {
		return ErrGone
	}
	d.Unanswered = slices.DeleteFunc(d.Unanswered, func(h UnansweredHold) bool { return h.Repo == repo && h.Number == number }) // too old
	d.Unanswered = append(d.Unanswered, UnansweredHold{Repo: repo, Number: number, By: by, Since: now})
	return nil
}

// LeaveUnanswered ends the hold of the look by. ErrGone: another look has taken it over, or
// it was ended.
func (d *Delivery) LeaveUnanswered(by bson.ObjectID) error {
	n := len(d.Unanswered)
	d.Unanswered = slices.DeleteFunc(d.Unanswered, func(h UnansweredHold) bool { return h.By == by })
	if len(d.Unanswered) == n {
		return ErrGone
	}
	return nil
}

// UnansweredTold: a hold of HoldUnanswered is on the pull request now, or a look finishes
// a merge of it.
func (d *Delivery) UnansweredTold(repo string, number int, now time.Time) bool {
	return d.unansweredHeld(repo, number, now) || d.finishing(repo, number, now)
}

func (d *Delivery) unansweredHeld(repo string, number int, now time.Time) bool {
	return slices.ContainsFunc(d.Unanswered, func(h UnansweredHold) bool {
		return h.Repo == repo && h.Number == number && now.Before(h.Since.Add(mergeCall))
	})
}

// mergedPR: GitHub said that the pull request is merged.
func (d *Delivery) mergedPR(repo string, number int) bool {
	pr := d.FindPR(repo, number)
	return pr != nil && pr.State == PRMerged
}
