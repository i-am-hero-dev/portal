package model

import (
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/taskkey"
)

// MaxPRHolds and MaxPRChecks bound what is kept per pull request.
const (
	MaxPRHolds  = 20
	MaxPRChecks = 100
)

// closes keeps when p was closed, after its state was something else until at.
func (p *PR) closes(was string, at time.Time) {
	switch {
	case p.State != PRClosed:
		p.ClosedAt = time.Time{}
	case was != PRClosed:
		p.ClosedAt = at
	}
}

// ClosedBefore: p is closed, and was so at t. A record from before ClosedAt has only the
// time of its last event, which cannot be earlier than the close.
func (p *PR) ClosedBefore(t time.Time) bool {
	at := p.ClosedAt
	if at.IsZero() {
		at = p.At
	}
	return p.State == PRClosed && !at.IsZero() && at.Before(t)
}

// follow keeps what an event about the pull request does not tell again. was is
// the pull request before the event.
func (p *PR) follow(was *PR) {
	p.Work = was.Work
	p.OldHeads = was.OldHeads
	// All are kept, about 50 bytes each: a "back" at a head that was forgotten
	// would hold the release, and only the record says which pull request it was of.
	if was.HeadSHA != "" && was.HeadSHA != p.HeadSHA && !slices.Contains(was.OldHeads, was.HeadSHA) {
		p.OldHeads = append(slices.Clone(was.OldHeads), was.HeadSHA)
	}
	p.HeadChanges, p.HeadTold, p.HeadAt = was.HeadChanges, was.HeadTold, was.HeadAt
	p.ClosedAt = was.ClosedAt
	p.closes(was.State, p.At)
	if was.HeadSHA != "" && was.HeadSHA != p.HeadSHA {
		p.HeadChanges, p.HeadAt = p.HeadChanges+1, p.At
	}
	p.LabelFor = was.LabelFor
	p.Looks, p.Looked = was.Looks, was.Looked
	if p.State != was.State || p.Base != was.Base || p.HeadSHA != was.HeadSHA && slices.Contains(was.OldHeads, p.HeadSHA) {
		p.Looks++
	}
	if len(p.Commits) == 0 {
		p.Commits = was.Commits
	}
	p.Holds, p.Build, p.Checks, p.Gate = was.Holds, was.Build, nil, nil
	if p.State == PROpen && p.HeadSHA == was.HeadSHA {
		p.Checks, p.Gate = was.Checks, was.Gate
	}
	p.CI, p.CIDue = nil, nil
	if p.HeadSHA == was.HeadSHA {
		p.CI, p.CIDue = was.CI, was.CIDue
	}
}

// checkSkipped is the conclusion of a run whose job did not run.
const checkSkipped = "skipped"

// PRCheck is how a check run of a trusted app at the head ended.
type PRCheck struct {
	Name       string    `bson:"name"`
	Conclusion string    `bson:"conclusion"`
	URL        string    `bson:"url,omitempty"`
	At         time.Time `bson:"at"`
}

// SetCheck keeps the newest run of each name, and reports whether c is one. A skipped
// run says nothing of the commit and replaces no other: GitHub makes one for each label
// that does not start the check.
func (p *PR) SetCheck(c PRCheck) bool {
	i := slices.IndexFunc(p.Checks, func(have PRCheck) bool { return have.Name == c.Name })
	switch {
	case i < 0 && len(p.Checks) >= MaxPRChecks:
		return false
	case i < 0:
		p.Checks = append(p.Checks, c)
	case c.Conclusion == checkSkipped && p.Checks[i].Conclusion != checkSkipped:
		return false
	case p.Checks[i].Conclusion == checkSkipped && c.Conclusion != checkSkipped:
		p.Checks[i] = c
	case c.At.Before(p.Checks[i].At) || p.Checks[i] == c:
		return false
	default:
		p.Checks[i] = c
	}
	return true
}

// PRHold keeps iamhero from merging a pull request until somebody clears it.
type PRHold struct {
	ID     bson.ObjectID `bson:"id"`
	Reason string        `bson:"reason"`
	ByID   string        `bson:"byID"`
	ByName string        `bson:"byName,omitempty"`
	ByType actor.Type    `bson:"byType,omitempty"`
	At     time.Time     `bson:"at"`

	ClearedAt     *time.Time `bson:"clearedAt,omitempty"`
	ClearedByID   string     `bson:"clearedByID,omitempty"`
	ClearedByName string     `bson:"clearedByName,omitempty"`
}

// HoldPrefix starts the reason of an auto-merge entry that a hold stopped.
const HoldPrefix = "on hold: "

// Hold is the hold in force, nil without one. There is one at a time.
func (p *PR) Hold() *PRHold {
	for i := range p.Holds {
		if p.Holds[i].ClearedAt == nil {
			return &p.Holds[i]
		}
	}
	return nil
}

// AddHold puts h in force; the oldest records of cleared ones drop.
func (p *PR) AddHold(h *PRHold) {
	p.Holds = append(slices.Clone(p.Holds), *h)
	p.Holds = p.Holds[max(0, len(p.Holds)-MaxPRHolds):]
}

// TakeHolds takes over what other, the holds of the same pull request on another
// record, knows more: a hold that is not here, and that one was cleared. The order
// of two such calls does not matter. It reports whether anything changed.
func (p *PR) TakeHolds(other []PRHold) bool {
	holds, changed := slices.Clone(p.Holds), false
	for i := range other {
		at := slices.IndexFunc(holds, func(h PRHold) bool { return h.ID == other[i].ID })
		switch {
		case at < 0:
			holds, changed = append(holds, other[i]), true
		case holds[at].ClearedAt == nil && other[i].ClearedAt != nil:
			holds[at], changed = other[i], true
		}
	}
	if !changed {
		return false
	}
	slices.SortStableFunc(holds, func(a, b PRHold) int { return a.At.Compare(b.At) })
	p.Holds = holds[max(0, len(holds)-MaxPRHolds):]
	return true
}

// Others are the known commits of the pull request without its head: earlier
// heads, and for a merged one what GitHub listed.
func (p *PR) Others() []string {
	var out []string
	seen := map[string]bool{p.HeadSHA: true}
	for _, sha := range slices.Concat(p.OldHeads, p.Commits) {
		if !seen[sha] {
			seen[sha], out = true, append(out, sha)
		}
	}
	return out
}

// AgentTask is the key of the task whose agents push this branch, false for a
// branch of another name. iamhero merges only such a pull request.
func (p *PR) AgentTask() (key string, ok bool) {
	key = strings.TrimPrefix(p.Branch, taskkey.Branch(""))
	return key, key != p.Branch && taskkey.Valid(key)
}

// OfTask reports whether the pull request comes from the branch of the task. One that
// iamhero opened for a session always does. From a branch that only has the key in its
// name, such as that of a revert, a pull request is the task's by its commits alone.
func (p *PR) OfTask(key string) bool {
	return key != "" && p.Branch == taskkey.Branch(key)
}
