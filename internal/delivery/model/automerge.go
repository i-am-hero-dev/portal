package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Outcomes of the auto-merge gate for one PR head sha (HERO-171).
const (
	// AutoMergeMerging: the merge call is about to be (or was) sent. It is
	// written first so a retry after a crash can tell "we merged it" from
	// "somebody else did".
	AutoMergeMerging = "merging"
	// AutoMergeMerged: the PR was squash-merged by the App.
	AutoMergeMerged = "merged"
	// AutoMergeNotMerged: a condition was not met (Reason says which).
	AutoMergeNotMerged = "not_merged"
	// AutoMergeWaiting: the tier gates wait for another PR of the task (Reason
	// says which repo) or for the read of the tier file; the PR is judged again
	// when that one is settled or that read is done.
	AutoMergeWaiting = "waiting"
	// AutoMergeConflict: the PR conflicts with its base branch.
	AutoMergeConflict = "conflict"
	// AutoMergeCheckFailed: a check on the head failed; never merged.
	AutoMergeCheckFailed = "check_failed"
)

// OwnerMergesWait begins the reason of a head that has its ok and its checks and needs
// the permission of the owner too. The rest names files of the pull request.
const OwnerMergesWait = "it waits for the owner to merge it"

// SessionMerges begins the reason of a head that may be merged now, with its ok and its
// checks, and that iamhero does not merge by itself. The rest says why.
const SessionMerges = "a session merges it now"

// AutoMergeActor is the actor of what the gate does to a task.
const AutoMergeActor = "auto-merge"

// MaxAutoMerges bounds the entries kept per task (newest kept).
const MaxAutoMerges = 20

// AutoMerge is the gate's result for one (repo, PR, head sha).
type AutoMerge struct {
	Repo    string    `bson:"repo"`
	Number  int       `bson:"number"`
	SHA     string    `bson:"sha"`
	Outcome string    `bson:"outcome"`
	Reason  string    `bson:"reason,omitempty"`
	Checks  int       `bson:"checks,omitempty"` // checks that passed, for a merge
	At      time.Time `bson:"at"`
	// Attempt names one try to merge, of a "merging" entry: two looks may start
	// in the same millisecond, so the time does not tell them apart.
	Attempt bson.ObjectID `bson:"attempt,omitempty"`
	// Under is what this entry was written over, oldest first. Below a "merging" entry:
	// other attempts at the same head, each taken back only by itself, and the verdict
	// from before them. Below a verdict: the merge call without an answer, see Sent.
	Under []AutoMerge `bson:"attempts,omitempty"`
	// Telling names the look that tells the task this verdict now: no merge of the
	// head starts and no other verdict is told meanwhile. It is taken away when the
	// task was told, and means nothing once it is as old as mergeCall.
	Telling bson.ObjectID `bson:"telling,omitempty"`
	// Untold: the look that recorded the verdict failed before the task was told of it.
	Untold bool `bson:"untold,omitempty"`
	// Fix is what the task is told to do about the verdict, Blocker that its comment is of
	// that type: for a look that tells what another one left untold.
	Fix     string `bson:"fix,omitempty"`
	Blocker bool   `bson:"blocker,omitempty"`
	// Since is when this verdict was first given of the head: other checks of it have
	// it judged again, and the same words are no news then. Zero in older entries.
	Since time.Time `bson:"since,omitempty"`
}

// SaidAt is when the verdict was new.
func (a *AutoMerge) SaidAt() time.Time {
	if a.Since.IsZero() {
		return a.At
	}
	return a.Since
}

// mergeCall is longer than one try of the merge call takes. A later try asks for
// a hold again and writes the entry anew.
const mergeCall = 2 * time.Minute

// Merging: this one attempt may be going on now, see MergeGoingOn for the whole entry.
// An older one is of a call that GitHub did not answer.
func (a *AutoMerge) Merging(now time.Time) bool {
	return a.Outcome == AutoMergeMerging && now.Before(a.At.Add(mergeCall))
}

// MergeGoingOn: an attempt of the entry, on top or under it, may be going on now.
func (a *AutoMerge) MergeGoingOn(now time.Time) bool {
	return a.Merging(now) || slices.ContainsFunc(a.Under, func(e AutoMerge) bool { return e.Merging(now) })
}

// busy: a look is merging the head, or telling the task about it.
func (a *AutoMerge) busy(now time.Time) bool { return a.MergeGoingOn(now) || a.telling(now) }

// Busy: a look may be merging the head or telling the task about it.
func (d *Delivery) Busy(repo string, number int, sha string, now time.Time) bool {
	have := d.FindAutoMerge(repo, number, sha)
	return have != nil && have.busy(now) || d.unansweredHeld(repo, number, now)
}

// stack is a copy of every entry of (repo, number, sha), the newest last.
func (d *Delivery) stack(repo string, number int, sha string) []AutoMerge {
	have := d.FindAutoMerge(repo, number, sha)
	if have == nil {
		return nil
	}
	return have.flat()
}

// flat is a copy of the entry and all under it, the newest last.
func (a *AutoMerge) flat() []AutoMerge {
	top := *a
	top.Under = nil
	return append(slices.Clone(a.Under), top)
}

// CopyAutoMerge is FindAutoMerge of a copy, which no later change of the record reaches.
func (d *Delivery) CopyAutoMerge(repo string, number int, sha string) *AutoMerge {
	have := d.FindAutoMerge(repo, number, sha)
	if have == nil {
		return nil
	}
	c := *have
	c.Under = slices.Clone(have.Under)
	return &c
}

// FindAutoMerge returns the entry for (repo, number, sha), or nil.
func (d *Delivery) FindAutoMerge(repo string, number int, sha string) *AutoMerge {
	for i := range d.AutoMerges {
		a := &d.AutoMerges[i]
		if a.Repo == repo && a.Number == number && a.SHA == sha {
			return a
		}
	}
	return nil
}

// SetAutoMerge records or replaces the entry of (repo, number, sha) in any state: only the
// transitions and the setup of tests call it. Past
// MaxAutoMerges the oldest entries drop, but none that a look is busy with and none with
// a merge call without an answer: a later look may still find that it merged.
func (d *Delivery) SetAutoMerge(a *AutoMerge) {
	if have := d.FindAutoMerge(a.Repo, a.Number, a.SHA); have != nil {
		*have = *a
		return
	}
	for d.counted(a.At) >= MaxAutoMerges {
		i := d.oldestIdle(a.At)
		if i < 0 {
			break // the next entry after these looks makes room
		}
		d.AutoMerges = slices.Delete(d.AutoMerges, i, i+1)
	}
	d.AutoMerges = append(d.AutoMerges, *a)
}

func (d *Delivery) hasRoom(now time.Time) bool {
	return d.counted(now) < MaxAutoMerges || d.oldestIdle(now) >= 0
}

// counted is how many entries count for MaxAutoMerges. One that is only kept for its call
// without an answer does not: nobody may ever learn how that ended, and no other head
// waits for it.
func (d *Delivery) counted(now time.Time) int {
	n := 0
	for i := range d.AutoMerges {
		if e := &d.AutoMerges[i]; e.busy(now) || e.sent() == nil {
			n++
		}
	}
	return n
}

// oldestIdle is the entry to drop first, -1 when there is none.
func (d *Delivery) oldestIdle(now time.Time) int {
	return slices.IndexFunc(d.AutoMerges, func(e AutoMerge) bool { return !e.busy(now) && e.sent() == nil })
}
