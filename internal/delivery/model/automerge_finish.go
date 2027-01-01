package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MergeFinish is a merge of ours that went through and is not finished: the task was not
// moved or told yet. It lies beside the entries of AutoMerges, because other looks may
// replace, drop or take back those while it goes on.
type MergeFinish struct {
	Repo   string `bson:"repo"`
	Number int    `bson:"number"`
	SHA    string `bson:"sha"`
	Checks int    `bson:"checks,omitempty"` // checks that passed
	// MergeSHA is the commit of the merge, "" while no look was told it.
	MergeSHA string `bson:"mergeSHA,omitempty"`
	// By names the look that finishes it now, since Since. It means nothing once it is as
	// old as mergeCall, which is longer than one try of a look takes.
	By    bson.ObjectID `bson:"by,omitempty"`
	Since time.Time     `bson:"since,omitempty"`
}

// FindFinish is the merge of the head that waits to be finished, nil without one.
func (d *Delivery) FindFinish(repo string, number int, sha string) *MergeFinish {
	for i := range d.Finishes {
		if f := &d.Finishes[i]; f.Repo == repo && f.Number == number && f.SHA == sha {
			return f
		}
	}
	return nil
}

// keepFinish stores that the merge f waits to be finished, and its commit when that is not
// known yet. No look gets it by that. It reports whether the record did not know that.
func (d *Delivery) keepFinish(f *MergeFinish) (stored bool) {
	have := d.FindFinish(f.Repo, f.Number, f.SHA)
	if have == nil {
		d.Finishes = append(d.Finishes, MergeFinish{Repo: f.Repo, Number: f.Number, SHA: f.SHA, Checks: f.Checks, MergeSHA: f.MergeSHA})
		return true
	}
	if have.MergeSHA != "" || f.MergeSHA == "" {
		return false
	}
	have.MergeSHA = f.MergeSHA
	return true
}

// BeginFinish gives the merge f to the look f.By, which moves and tells the task, and records
// the pull request as merged: what the record knows of it stays, p is for one that it does
// not know. The commit may be from a look that had to wait. ErrMerged: it is finished.
// ErrBusy: another look finishes a merge of the pull request, tells the task that nobody
// knows how the merge ended, or tells it another verdict on any head.
func (d *Delivery) BeginFinish(f *MergeFinish, p *PR, now time.Time) error {
	switch {
	case d.finished(f.Repo, f.Number, f.SHA):
		return ErrMerged
	case d.UnansweredTold(f.Repo, f.Number, now), d.tellingAny(f.Repo, f.Number, now):
		return ErrBusy
	}
	d.keepFinish(f)
	mine := d.FindFinish(f.Repo, f.Number, f.SHA)
	mine.By, mine.Since = f.By, now
	merged := *p
	if have := d.FindPR(f.Repo, f.Number); have != nil {
		if have.State == PRMerged && mine.MergeSHA == "" {
			return nil // the event names the commit, or did
		}
		merged = *have
	}
	merged.Repo, merged.Number = f.Repo, f.Number
	merged.State, merged.MergeSHA, merged.HeadSHA, merged.At = PRMerged, mine.MergeSHA, f.SHA, now
	d.MergePR(&merged)
	d.UpdatedAt = now
	return nil
}

// MergeSeen keeps what a look that does not finish the merge f knows of it: that it waits to
// be finished, and its commit. Of one that is finished only the commit is kept, when nobody
// told it yet. It reports whether anything changed.
func (d *Delivery) MergeSeen(seen *MergeFinish) bool {
	own := *seen // it may be the stored one, which goes
	f := &own
	if d.finished(f.Repo, f.Number, f.SHA) {
		dropped := d.dropFinish(f.Repo, f.Number, f.SHA)
		return d.nameMerge(f, f.MergeSHA) || dropped
	}
	stored := d.keepFinish(f)
	return d.nameMerge(f, d.FindFinish(f.Repo, f.Number, f.SHA).MergeSHA) || stored
}

// KeepMerge is MergeSeen for a merge that is ours by the record alone, which also knows its
// checks. ErrGone: it is not. ErrUnchanged: nothing of it is new.
func (d *Delivery) KeepMerge(f *MergeFinish) error {
	checks, ours := d.OurMerge(f.Repo, f.Number, f.SHA)
	if !ours && !d.finished(f.Repo, f.Number, f.SHA) {
		return ErrGone
	}
	seen := *f
	seen.Checks = checks
	if !d.MergeSeen(&seen) {
		return ErrUnchanged
	}
	return nil
}

// OurMerge: a merge of this head is one that auto-merge sent and nobody finished yet. checks
// is how many had passed.
func (d *Delivery) OurMerge(repo string, number int, sha string) (checks int, yes bool) {
	if f := d.FindFinish(repo, number, sha); f != nil {
		return f.Checks, true
	}
	if e := d.Sent(repo, number, sha); e != nil {
		return e.Checks, true
	}
	return 0, false
}

// nameMerge adds the commit of the merge to a pull request that is recorded as merged
// without one.
func (d *Delivery) nameMerge(f *MergeFinish, commit string) bool {
	have := d.FindPR(f.Repo, f.Number)
	if commit == "" || have == nil || have.State != PRMerged || have.MergeSHA != "" {
		return false
	}
	pr := *have
	pr.MergeSHA = commit
	return d.MergePR(&pr)
}

// TellMerged records that the task was told of the merge a, which the look by finished.
// ErrMerged: another look did. ErrGone: no merge of the head waits. ErrOvertaken: another
// look has it now.
func (d *Delivery) TellMerged(a *AutoMerge, by bson.ObjectID) error {
	f := d.FindFinish(a.Repo, a.Number, a.SHA)
	switch {
	case d.finished(a.Repo, a.Number, a.SHA):
		return ErrMerged
	case f == nil:
		return ErrGone
	case f.By != by:
		return ErrOvertaken
	}
	d.dropFinish(a.Repo, a.Number, a.SHA)
	d.SetAutoMerge(a)
	return nil
}

// LeaveFinish lets the merge go that the look by could not finish: the next one may.
// ErrGone: it has none.
func (d *Delivery) LeaveFinish(by bson.ObjectID) error {
	for i := range d.Finishes {
		if d.Finishes[i].By == by {
			d.Finishes[i].By, d.Finishes[i].Since = bson.ObjectID{}, time.Time{}
			return nil
		}
	}
	return ErrGone
}

func (d *Delivery) dropFinish(repo string, number int, sha string) bool {
	n := len(d.Finishes)
	d.Finishes = slices.DeleteFunc(d.Finishes, func(f MergeFinish) bool { return f.Repo == repo && f.Number == number && f.SHA == sha })
	return len(d.Finishes) < n
}

// finished: iamhero merged the head, and the task was told.
func (d *Delivery) finished(repo string, number int, sha string) bool {
	e := d.FindAutoMerge(repo, number, sha)
	return e != nil && e.Outcome == AutoMergeMerged
}

// ToFinish: a merge of the pull request waits to be finished. So it is merged, and no
// attempt and no other verdict on it is recorded any more.
func (d *Delivery) ToFinish(repo string, number int) bool { return d.FinishOf(repo, number) != nil }

// FinishOf is the merge of the pull request that waits to be finished, at any head, nil
// without one.
func (d *Delivery) FinishOf(repo string, number int) *MergeFinish {
	for i := range d.Finishes {
		if f := &d.Finishes[i]; f.Repo == repo && f.Number == number {
			return f
		}
	}
	return nil
}

// finishing: a look finishes a merge of the pull request now.
func (d *Delivery) finishing(repo string, number int, now time.Time) bool {
	return slices.ContainsFunc(d.Finishes, func(f MergeFinish) bool {
		return f.Repo == repo && f.Number == number && !f.By.IsZero() && now.Before(f.Since.Add(mergeCall))
	})
}
