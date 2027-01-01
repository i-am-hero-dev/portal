package model

import (
	"reflect"
	"slices"
	"strings"
	"time"

	"iamhero.dev/pkg/taskkey"
)

// The events of GitHub come in any order, twice or not at all, and most of them do
// not say what they replaced. So they only hint at the last commit of the task's own
// pull requests. What it is, is read from GitHub after each event (see
// delivery.LiveHeads) and recorded with Confirm.

// HeadEvent is what an event says about the task's own branch.
type HeadEvent struct {
	Repo string
	// Before is the last commit that a push replaced, "" when the event names none.
	Before, Head string
	// Opened: the pull request was opened with this head.
	Opened bool
	At     time.Time
}

// PushOwn records a push to the task's own branch as a hint for each of its open
// pull requests in that repo. It reports whether the record changed.
func (d *Delivery) PushOwn(e *HeadEvent) bool {
	changed := d.SetBranch(Branch{Repo: e.Repo, Name: taskkey.Branch(d.TaskKey), LastSHA: e.Head, At: e.At})
	for i := range d.Branches { // the push of what it replaced may never have been told
		if b := &d.Branches[i]; b.Repo == e.Repo && b.Name == taskkey.Branch(d.TaskKey) {
			known := b.Old // keepOld makes a new list
			b.keepOld(e.Before)
			changed = changed || !slices.Equal(b.Old, known)
		}
	}
	for _, p := range d.OwnPRsIn(e.Repo) {
		was := *p
		if slices.Contains(p.OldHeads, e.Head) {
			p.Looks++ // it was pushed again, or an old event came again and the branch is wrong now
		}
		p.setHead(p.hinted(e), e.At)
		p.keepOld(e)
		changed = changed || !reflect.DeepEqual(was, *p)
	}
	return changed
}

// FollowPR is SetPR for an event of a pull request that is not merged. The head that
// it tells of one of the task's own branch is a hint.
// It reports whether there is something to save. For one of the task's own that is not
// merged that is always so: by the time of the event a read of GitHub that is under way
// finds that it is too old, see Confirm.
func (d *Delivery) FollowPR(p *PR, e *HeadEvent) bool {
	if p.Fork || p.Branch != taskkey.Branch(d.TaskKey) {
		return d.SetPR(p)
	}
	next := *p
	if have := d.FindPR(p.Repo, p.Number); have != nil {
		next.HeadSHA = have.hinted(e)
	} else if !e.Opened {
		next.HeadChanges, next.HeadAt = 1, p.At // "opened" is late or lost, and maybe a push after the hand-over too
	}
	changed := d.SetPR(&next)
	have := d.FindPR(p.Repo, p.Number)
	known := len(have.OldHeads)
	have.keepOld(e)
	if have.State != PRMerged {
		have.At = p.At
		return true
	}
	return changed || len(have.OldHeads) != known
}

// Live is what a review and the merge of a pull request go by: as GitHub has it now,
// or as the record has it.
type Live struct {
	SHA   string // the last commit
	State string // PROpen, PRClosed or PRMerged
	Base  string // the branch it goes into, see BaseOf
}

// Live is p as recorded.
func (p *PR) Live() Live { return Live{SHA: p.HeadSHA, State: p.State, Base: p.Base} }

// BaseOf is how the branch that a pull request goes into is recorded: "" for the
// default branch of the repo, also when that is not known.
func BaseOf(branch, defaultBranch string) string {
	if defaultBranch == "" || branch == defaultBranch {
		return ""
	}
	return branch
}

// OwnPRsIn are the OwnPRs in repo.
func (d *Delivery) OwnPRsIn(repo string) []*PR {
	return slices.DeleteFunc(d.OwnPRs(), func(p *PR) bool { return !strings.EqualFold(p.Repo, repo) })
}

// UnmergedIn are the pull requests of the task's own branch in repo, the closed ones
// too: one can be open again, or be closed in the record only, when its events came in
// the wrong order.
func (d *Delivery) UnmergedIn(repo string) []*PR {
	return slices.DeleteFunc(d.unmerged(), func(p *PR) bool { return !strings.EqualFold(p.Repo, repo) })
}

// HeadRead is what GitHub said of a pull request, and what the record said when it was asked.
type HeadRead struct {
	Live Live
	// Settled: the last event was long enough ago, so GitHub is right also where the
	// record says something else.
	Settled bool

	was   string
	wasAt time.Time
}

// ReadAs is the answer live to a question about p as it is recorded now.
func (p *PR) ReadAs(live Live, settled bool) *HeadRead {
	return &HeadRead{Live: live, Settled: settled, was: p.HeadSHA, wasAt: p.At}
}

// Confirm records the last commit, the state and the base of p, one of the task's own, as
// GitHub has them. Which commit a merge made is told by its event. ErrMerged: that is
// final. ErrOvertaken: an event came since GitHub was asked, and has asked for another
// read. ErrUnsettled: it says something else than the record, too soon after an event.
// ErrUnchanged: the record says the same.
func (d *Delivery) Confirm(p *PR, r *HeadRead, at time.Time) error {
	switch {
	case p.State == PRMerged:
		return ErrMerged
	case p.HeadSHA != r.was || !p.At.Equal(r.wasAt):
		return ErrOvertaken
	case !r.Settled && r.Live != p.Live():
		return ErrUnsettled
	case !d.confirm(p, r.Live, at):
		return ErrUnchanged
	}
	if r.Settled { // the first read only moves the branch to a head that is right, often before its push is told
		p.Looks++
	}
	return nil
}

func (d *Delivery) confirm(p *PR, live Live, at time.Time) (changed bool) {
	changed = p.Live() != live
	if p.State != live.State && live.State == PROpen {
		p.HeadChanges, p.HeadAt = p.HeadChanges+1, at // a commit that came while it was closed here was told to nobody
	}
	if p.State != live.State && live.State == PRMerged {
		p.At = at // its event keeps this time
	}
	was := p.State
	p.State, p.Base = live.State, live.Base
	p.closes(was, at)
	p.setHead(live.SHA, at)
	if live.State != PROpen {
		return changed // the branch can be further on, or gone
	}
	known := false
	for i := range d.Branches {
		b := &d.Branches[i]
		if b.Name != p.Branch || !strings.EqualFold(b.Repo, p.Repo) {
			continue
		}
		if known = true; b.LastSHA != live.SHA {
			was := b.LastSHA
			b.LastSHA, b.At, changed = live.SHA, at, true
			b.keepOld(was)
		}
	}
	if !known { // no push of it was told
		d.Branches, changed = append(d.Branches, Branch{Repo: p.Repo, Name: p.Branch, LastSHA: live.SHA, At: at}), true
	}
	return changed
}

// HeadUntold reports whether nobody was told yet that the last commit of p changed. A
// change back to the commit before counts: a review may have been planned between.
func (p *PR) HeadUntold() bool { return p.HeadTold < p.HeadChanges }

// LabelDue: an open pull request may still have the label of an earlier commit.
func (p *PR) LabelDue() bool { return p.State == PROpen && p.LabelFor < p.HeadChanges }

// Unlooked reports whether the auto-merge has to look at p once more.
func (p *PR) Unlooked() bool { return p.State == PROpen && p.Looked < p.Looks }

// hinted guesses the head after e: the commit that e names, when e replaced the head
// or the commit was never seen as one that was replaced.
func (p *PR) hinted(e *HeadEvent) string {
	if p.HeadSHA == "" || p.HeadSHA == e.Before || !slices.Contains(p.OldHeads, e.Head) {
		return e.Head
	}
	return p.HeadSHA
}

func (p *PR) setHead(head string, at time.Time) {
	if p.HeadSHA == head {
		return
	}
	was := *p
	p.HeadSHA, p.At = head, at
	p.follow(&was)
}

// keepOld keeps the commits that e names, other than the head, as earlier heads.
func (p *PR) keepOld(e *HeadEvent) {
	for _, sha := range []string{e.Before, e.Head} {
		if sha != "" && sha != p.HeadSHA && !slices.Contains(p.OldHeads, sha) {
			p.OldHeads = append(slices.Clone(p.OldHeads), sha)
		}
	}
}

// LivePull is a pull request as GitHub has it: Merge is the commit that its merge made,
// "" for one that is not merged, Commits how many commits it has, and BaseSHA the commit
// its base branch is at. A list of its commits is GitHub's difference to that base, so
// two reads with the same head and count still list other commits when the base moved.
type LivePull struct {
	Live
	Merge   string
	Commits int
	BaseSHA string
}
