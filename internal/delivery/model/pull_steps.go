package model

import (
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// The transitions of a pull request that no event of GitHub makes; those are in heads.go
// and apply.go, and BeginFinish. docs/delivery-states.md has them all.

// HoldPR puts h in force on an open pull request (ErrNotOpen) that iamhero merges as the
// work of this task (ErrNotOurs). ErrOnHold: there is one. ErrMerging: a merge of it, of any
// commit, may be going on, for the merge may know a newer head than this record, or it is
// merged, and maybe its event did not come yet.
func (d *Delivery) HoldPR(repo string, number int, h *PRHold) error {
	pr := d.FindPR(repo, number)
	if pr == nil {
		return ErrNotOpen
	}
	if key, ok := pr.AgentTask(); !ok || key != d.TaskKey {
		return ErrNotOurs
	}
	if pr.State != PROpen {
		return ErrNotOpen
	}
	if pr.Hold() != nil {
		return ErrOnHold
	}
	if d.ToFinish(strings.ToLower(repo), number) {
		return ErrMerging
	}
	for i := range d.AutoMerges {
		e := &d.AutoMerges[i]
		if e.Number == number && strings.EqualFold(e.Repo, repo) && (e.MergeGoingOn(h.At) || e.SHA == pr.HeadSHA && e.Outcome == AutoMergeMerged) {
			return ErrMerging
		}
	}
	pr.AddHold(h)
	return nil
}

// Clearing says who ends a hold. OfAgent: only one that an agent set.
type Clearing struct {
	ByID, ByName string
	OfAgent      bool
	At           time.Time
}

// ClearHold ends the hold with this id. ErrGone: there is none. ErrCleared: it is over.
// ErrHeldByPerson: c may end only the hold of an agent.
func (d *Delivery) ClearHold(id bson.ObjectID, c *Clearing) error {
	p, h := d.FindHold(id)
	switch {
	case h == nil:
		return ErrGone
	case h.ClearedAt != nil:
		return ErrCleared
	case c.OfAgent && h.ByType != actor.TypeAgent:
		return ErrHeldByPerson
	}
	p.Holds = slices.Clone(p.Holds)
	_, h = d.FindHold(id)
	at := c.At
	h.ClearedAt, h.ClearedByID, h.ClearedByName = &at, c.ByID, c.ByName
	return nil
}

// FindHold is the hold with this id, in force or cleared, and its pull request.
func (d *Delivery) FindHold(id bson.ObjectID) (*PR, *PRHold) {
	for i := range d.PRs {
		for j := range d.PRs[i].Holds {
			if d.PRs[i].Holds[j].ID == id {
				return &d.PRs[i], &d.PRs[i].Holds[j]
			}
		}
	}
	return nil, nil
}

// CopyHolds takes over what the record of another task knows more of the holds of a pull
// request, see TakeHolds. It reports whether anything changed.
func (d *Delivery) CopyHolds(repo string, number int, holds []PRHold) bool {
	pr := d.FindPR(repo, number)
	return pr != nil && pr.TakeHolds(holds)
}

// CheckEnded keeps how a check ended with each open pull request whose head it ran at, see
// SetCheck. It reports whether anything changed.
func (d *Delivery) CheckEnded(repo, sha string, c PRCheck) bool {
	changed := false
	for i := range d.PRs {
		if p := &d.PRs[i]; p.State == PROpen && p.HeadSHA == sha && strings.EqualFold(p.Repo, repo) {
			changed = p.SetCheck(c) || changed
		}
	}
	return changed
}

// ListCommits keeps the commits that GitHub lists for a pull request at head. ErrOvertaken:
// the record has another head. ErrUnchanged: it has them.
func (d *Delivery) ListCommits(repo string, number int, head string, shas []string) error {
	p := d.FindPR(repo, number)
	switch {
	case p == nil || p.HeadSHA != head:
		return ErrOvertaken
	case slices.Equal(p.Commits, shas):
		return ErrUnchanged
	}
	p.Commits = shas
	return nil
}

// HeadsTold records up to which count, by the number of the pull request, the reviews were
// told of a new head and the auto-merge has looked. A count never gets smaller. It reports
// whether one grew.
func (d *Delivery) HeadsTold(repo string, told, looked map[int]int) bool {
	changed := false
	for _, p := range d.UnmergedIn(repo) {
		changed = grow(&p.HeadTold, told[p.Number]) || changed
		changed = grow(&p.Looked, looked[p.Number]) || changed
	}
	return changed
}

// LabelOff is HeadsTold for the label of the checks that was taken off.
func (d *Delivery) LabelOff(repo string, due map[int]int) bool {
	changed := false
	for _, p := range d.UnmergedIn(repo) {
		changed = grow(&p.LabelFor, due[p.Number]) || changed
	}
	return changed
}

func grow(count *int, to int) bool {
	if to <= *count {
		return false
	}
	*count = to
	return true
}
