package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// States of a round.
const (
	StateWalking = "walking" // its run waits or works
	StatePassed  = "passed"  // no defect and no gap is open
	StateFound   = "found"   // at least one is
	StateNotRun  = "not_run" // it could not be done; Reason says why. Never a pass
	StateStale   = "stale"   // it is about a contract or a build that is not the one any more; Reason says which. Nothing is kept
)

// Round is one QA walk of an epic, at one commit, against one contract.
type Round struct {
	ID        bson.ObjectID `bson:"_id"`
	TenantID  string        `bson:"tenantID"`
	OwnerID   string        `bson:"ownerID,omitempty"` // whose machine walks
	ProjectID bson.ObjectID `bson:"projectID"`
	EpicID    bson.ObjectID `bson:"epicID"`
	EpicKey   string        `bson:"epicKey"`
	Number    int           `bson:"number"` // 1, 2… within the epic
	State     string        `bson:"state"`
	Reason    string        `bson:"reason,omitempty"`

	Contract Contract `bson:"contract"`
	Repo     string   `bson:"repo,omitempty"` // owner/name
	SHA      string   `bson:"sha,omitempty"`  // the commit of the default branch that the app is built at
	Roles    []Role   `bson:"roles,omitempty"`
	Walker   string   `bson:"walker,omitempty"` // the model

	// RunID is chosen before the round is stored, so that a repeated start finds the run.
	RunID bson.ObjectID `bson:"runID"`

	// After is the number of the checked round that this one follows, 0 for the first.
	After int `bson:"after,omitempty"`
	// Open are the defects and gaps that the round before left open, a gap with the
	// decision of the owner when there is one.
	Open []Finding `bson:"open,omitempty"`

	// Walked is what the walker did as each role.
	Walked []Walked `bson:"walked,omitempty"`
	// Posted: the walker itself said how the round ended.
	Posted bool `bson:"posted,omitempty"`
	// Built is the commit that the app was built at when that was not SHA. Such a round is
	// stale, and walking the same input again would not help.
	Built    string    `bson:"built,omitempty"`
	Findings []Finding `bson:"findings,omitempty"` // new ones
	Rechecks []Recheck `bson:"rechecks,omitempty"` // one for each of Open
	// Filings has one record for each defect, gap and beyond of a passed or found round,
	// written with its end. A round from before they existed has none and is not filed.
	Filings []Filing `bson:"filings,omitempty"`
	// MarkOwed: a found round whose epic is not looked at for a mark yet, see service.Marks.
	MarkOwed bool `bson:"markOwed,omitempty"`
	// FilingTriedAt is when a filing of the round last began. The scan starts the rounds
	// tried longest ago first, so rounds that keep failing cannot keep a newer one waiting.
	FilingTriedAt *time.Time `bson:"filingTriedAt,omitempty"`

	CreatedAt time.Time  `bson:"createdAt"`
	EndedAt   *time.Time `bson:"endedAt,omitempty"`
}

// Checked reports whether the app was walked and the result counts.
func (r *Round) Checked() bool { return r.State == StatePassed || r.State == StateFound }

// Settles reports whether the round is the answer for its contract at its commit, whatever
// it is: the same input asks for no other one. A round whose contract was replaced is none,
// also when the contract is changed back.
func (r *Round) Settles() bool { return r.State != StateStale || r.Built != "" }

// Again reports whether the round only looks at what an earlier one left open.
func (r *Round) Again() bool { return r.After > 0 }

// StillOpen are the defects and gaps that are open after the round.
func (r *Round) StillOpen() []Finding {
	closed := map[string]bool{}
	for _, c := range r.Rechecks {
		closed[c.Key] = c.State == RecheckClosed
	}
	var out []Finding
	for i := range r.Open {
		if !closed[r.Open[i].Key] {
			out = append(out, r.Open[i])
		}
	}
	for i := range r.Findings {
		if k := r.Findings[i].Kind; k == KindDefect || k == KindGap {
			out = append(out, r.Findings[i])
		}
	}
	return out
}

// End says how a walking round ended: everything that is written with it.
type End struct {
	State    string
	Reason   string
	Posted   bool
	Built    string
	Walked   []Walked
	Findings []Finding
	Rechecks []Recheck
	// Carried: see Filing.Carried.
	Carried []Filing
}
