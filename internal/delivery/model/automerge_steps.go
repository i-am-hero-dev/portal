package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// The transitions of an auto-merge entry. docs/delivery-states.md has them all, and which
// state each one leads to.

// maxMerging bounds the attempts at one head that may be going on at once.
const maxMerging = 10

// StartMerging writes the "merging" entry of one attempt over what is there. It is refused
// while the pull request is on hold (ErrOnHold), when the head is merged and told
// (ErrMerged) or a merge of the pull request waits to be finished (ErrToFinish), while a look
// tells the task about any head of it (ErrBusy), when the same attempt is there (ErrStarted),
// and when too many are going on (ErrNoRoom): none of them is dropped, for its call to GitHub
// may be on its way. A hold is refused next to a merge that goes on, see HoldPR, so one that
// was accepted is never followed by a merge.
func (d *Delivery) StartMerging(a *AutoMerge) error {
	if pr := d.FindPR(a.Repo, a.Number); pr != nil && pr.Hold() != nil {
		return ErrOnHold
	}
	switch {
	case d.finished(a.Repo, a.Number, a.SHA):
		return ErrMerged
	case d.ToFinish(a.Repo, a.Number):
		return ErrToFinish
	case d.UnansweredTold(a.Repo, a.Number, a.At), d.tellingAny(a.Repo, a.Number, a.At):
		return ErrBusy
	case d.FindAutoMerge(a.Repo, a.Number, a.SHA) == nil && !d.hasRoom(a.At):
		return ErrNoRoom
	}
	stack := d.stack(a.Repo, a.Number, a.SHA)
	if !a.Attempt.IsZero() && attemptIn(stack, a.Attempt) >= 0 {
		return ErrStarted
	}
	live, unanswered := 0, -1
	for i := range stack {
		switch {
		case stack[i].Merging(a.At):
			live++
		case stack[i].Outcome == AutoMergeMerging:
			unanswered = i
		}
	}
	if live >= maxMerging {
		return ErrNoRoom
	}
	e := *a
	e.Under = nil
	for i := range stack {
		// Calls that GitHub did not answer all say the same: the newest stays.
		if stack[i].Outcome != AutoMergeMerging || stack[i].Merging(a.At) || i == unanswered {
			e.Under = append(e.Under, stack[i])
		}
	}
	d.SetAutoMerge(&e)
	return nil
}

// attemptIn is where the attempt lies in the stack, -1 when it does not.
func attemptIn(stack []AutoMerge, attempt bson.ObjectID) int {
	return slices.IndexFunc(stack, func(e AutoMerge) bool { return e.Outcome == AutoMergeMerging && e.Attempt == attempt })
}

// StopMerging takes back the entry of one attempt, wherever it lies. What the
// others wrote stays. ErrGone: the entry is not there.
func (d *Delivery) StopMerging(a *AutoMerge) error {
	stack := d.stack(a.Repo, a.Number, a.SHA)
	i := attemptIn(stack, a.Attempt)
	if i < 0 {
		return ErrGone
	}
	stack = slices.Delete(stack, i, i+1)
	last := len(stack) - 1
	if last < 0 {
		d.dropAutoMerge(a.Repo, a.Number, a.SHA)
		return nil
	}
	top := stack[last]
	if last > 0 {
		top.Under = stack[:last]
	}
	d.SetAutoMerge(&top)
	return nil
}

// Settle records a verdict that is no merge. A merge call of the head without an answer
// stays under it. It is refused when a merge of the pull request waits to be finished
// (ErrToFinish), when the head or the pull request is merged (ErrMerged), when another look
// is busy with the head, with a merge at any head or with one that got no answer (ErrBusy),
// and when there is no room for one more head (ErrNoRoom).
func (d *Delivery) Settle(a *AutoMerge) error {
	have := d.FindAutoMerge(a.Repo, a.Number, a.SHA)
	switch {
	case d.ToFinish(a.Repo, a.Number):
		return ErrToFinish
	case d.finished(a.Repo, a.Number, a.SHA), d.mergedPR(a.Repo, a.Number):
		return ErrMerged
	case d.UnansweredTold(a.Repo, a.Number, a.At), d.mergingAny(a.Repo, a.Number, a.At), have != nil && have.busy(a.At):
		return ErrBusy
	case have == nil && !d.hasRoom(a.At):
		return ErrNoRoom
	}
	since := a.At
	if have != nil && have.Outcome == a.Outcome && have.Reason == a.Reason {
		since = have.SaidAt() // read before a changes, which may be the stored entry
	}
	a.Since = since
	a.Under = d.keptUnder(a)
	d.SetAutoMerge(a)
	if a.At.After(d.UpdatedAt) {
		d.UpdatedAt = a.At // who reads what happened since a time finds the record by it
	}
	return nil
}

// Told ends the telling of a verdict that Settle recorded.
// ErrGone: another look has taken it over, or it was ended.
func (d *Delivery) Told(a *AutoMerge) error {
	have := d.FindAutoMerge(a.Repo, a.Number, a.SHA)
	if have == nil || have.Telling.IsZero() || have.Telling != a.Telling {
		return ErrGone
	}
	have.Telling = bson.ObjectID{}
	return nil
}

// NotTold is Told after a failure: the next look can see that the task does not know the
// verdict. ErrGone: another look has taken it over, or it was ended.
func (d *Delivery) NotTold(a *AutoMerge) error {
	if err := d.Told(a); err != nil {
		return err
	}
	d.FindAutoMerge(a.Repo, a.Number, a.SHA).Untold = true
	return nil
}

// LeftUntold: a look recorded the verdict and failed, or died, before the task was told.
func (a *AutoMerge) LeftUntold(now time.Time) bool {
	return a.Untold || !a.Telling.IsZero() && !a.telling(now)
}

// DropUntold takes away a verdict that was left untold. A merge call under it stays.
// ErrGone: there is none. ErrBusy: see DropWait.
func (d *Delivery) DropUntold(repo string, number int, sha string, now time.Time) error {
	have := d.FindAutoMerge(repo, number, sha)
	if have == nil || !have.LeftUntold(now) {
		return ErrGone
	}
	if d.Busy(repo, number, sha, now) {
		return ErrBusy
	}
	d.dropVerdict(have)
	return nil
}

// dropVerdict leaves only the merge call under the verdict, if there is one.
func (d *Delivery) dropVerdict(have *AutoMerge) {
	if sent := have.sent(); sent != nil {
		*have = *sent
		return
	}
	d.dropAutoMerge(have.Repo, have.Number, have.SHA)
}

// Unsettle takes back a verdict that Settle recorded and that the task was not told: before,
// the copy of the entry from then (nil: none), stands again, unless it was left untold itself. A merge call that was found not
// to have merged since stays away. ErrGone: another look has taken it over, or it was ended.
func (d *Delivery) Unsettle(a, before *AutoMerge) error {
	have := d.FindAutoMerge(a.Repo, a.Number, a.SHA)
	if have == nil || have.Telling.IsZero() || have.Telling != a.Telling {
		return ErrGone
	}
	var stack []AutoMerge
	sent := have.sent()
	if before != nil {
		stack = slices.DeleteFunc(before.flat(), func(e AutoMerge) bool { return e.LeftUntold(a.At) }) //nolint:gocritic // a few small rows
	}
	if sent == nil {
		stack = slices.DeleteFunc(stack, func(e AutoMerge) bool { return e.Outcome == AutoMergeMerging }) //nolint:gocritic // a few small rows
	} else if !slices.ContainsFunc(stack, func(e AutoMerge) bool { return e.Outcome == AutoMergeMerging }) { //nolint:gocritic // a few small rows
		stack = append([]AutoMerge{*sent}, stack...)
	}
	last := len(stack) - 1
	if last < 0 {
		d.dropAutoMerge(a.Repo, a.Number, a.SHA)
		return nil
	}
	top := stack[last]
	top.Under = nil
	if last > 0 {
		top.Under = stack[:last]
	}
	*have = top
	return nil
}

// DropWait takes away the verdict of a head that waited, so that nothing wakes it again. A
// merge call under it stays. ErrGone: it does not wait. ErrBusy: a look tells the task about
// it, or that nobody knows how a merge of the pull request ended.
func (d *Delivery) DropWait(repo string, number int, sha string, now time.Time) error {
	have := d.FindAutoMerge(repo, number, sha)
	if have == nil || have.Outcome != AutoMergeWaiting {
		return ErrGone
	}
	if d.Busy(repo, number, sha, now) {
		return ErrBusy
	}
	d.dropVerdict(have)
	return nil
}

func (d *Delivery) dropAutoMerge(repo string, number int, sha string) {
	d.AutoMerges = slices.DeleteFunc(d.AutoMerges, func(e AutoMerge) bool { return e.Repo == repo && e.Number == number && e.SHA == sha })
}
