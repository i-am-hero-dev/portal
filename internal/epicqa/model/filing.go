package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// States of a filing record.
const (
	FilingPending   = "pending"   // the finding waits for its task or question
	FilingFiled     = "filed"     // it has one: TaskID, or EpicID and QuestionID
	FilingCancelled = "cancelled" // it can never get one; Reason says why
)

// Filing is what became of one accepted finding of a round: the task or question that
// iamhero made for it. It is apart from the state of the round: filing never changes it.
type Filing struct {
	Key   string `bson:"key"`
	Kind  string `bson:"kind"`
	State string `bson:"state"`
	// Carried: an open finding of an earlier round that this one says is still open.
	Carried bool `bson:"carried,omitempty"`
	// Owed: a reopen of its task may have things to follow that are not done. It is set
	// before the move and holds no round back. Sent are the Effect values done.
	Owed bool     `bson:"owed,omitempty"`
	Sent []string `bson:"sent,omitempty"`
	// TaskID is the task of a defect or beyond; EpicID and QuestionID the question of a gap.
	TaskID     *bson.ObjectID `bson:"taskID,omitempty"`
	EpicID     *bson.ObjectID `bson:"epicID,omitempty"`
	QuestionID string         `bson:"questionID,omitempty"`
	Reason     string         `bson:"reason,omitempty"`
	At         *time.Time     `bson:"at,omitempty"`
}

// What follows a QA reopen, each done and acknowledged on its own.
const (
	EffectParent  = "parent"  // a done parent is open again
	EffectComment = "comment" // the round's evidence is on the task
	EffectAudit   = "audit"
	EffectEvent   = "event"  // the live pages hear of it
	EffectNotice  = "notice" // the holder hears of it
)

// Record is a filing record with the number and the id of its round.
type Record struct {
	Round   int
	RoundID bson.ObjectID
	Filing
}

// Filed reports whether a finding of the kind gets a task or question: noise does not.
func Filed(kind string) bool { return kind == KindDefect || kind == KindGap || kind == KindBeyond }

// FilingsOf are the pending records of the findings of a round that ended as passed or
// found, none for another state.
func FilingsOf(state string, findings []Finding) []Filing {
	if state != StatePassed && state != StateFound {
		return nil
	}
	var out []Filing
	for i := range findings {
		if Filed(findings[i].Kind) {
			out = append(out, Filing{Key: findings[i].Key, Kind: findings[i].Kind, State: FilingPending})
		}
	}
	return out
}

// Pending are the records that wait.
func (r *Round) Pending() []Filing {
	var out []Filing
	for i := range r.Filings {
		if r.Filings[i].State == FilingPending {
			out = append(out, r.Filings[i])
		}
	}
	return out
}

// Found reports whether the round itself found the key.
func (r *Round) Found(key string) bool {
	return slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.Key == key })
}

// Finding is what the round files under the key, nil when there is nothing: its own
// finding, or an open one it looked at again, with the evidence of this look.
func (r *Round) Finding(key string) *Finding {
	for i := range r.Findings {
		if r.Findings[i].Key == key {
			return &r.Findings[i]
		}
	}
	open := r.open(key)
	if open == nil {
		return nil
	}
	f := *open
	for _, c := range r.Rechecks {
		if c.Key == key {
			f.Evidence = c.Evidence
		}
	}
	return &f
}

// Filings are the pending records that the end of a round writes.
func (e *End) Filings() []Filing {
	out := FilingsOf(e.State, e.Findings)
	if e.State == StateFound {
		out = append(out, e.Carried...)
	}
	return out
}

// carried are the records of the open findings that the rechecks do not close.
func carried(open []Finding, rechecks []Recheck) []Filing {
	closed := map[string]bool{}
	for _, c := range rechecks {
		closed[c.Key] = c.State == RecheckClosed
	}
	var out []Filing
	for i := range open {
		if !closed[open[i].Key] {
			out = append(out, Filing{Key: open[i].Key, Kind: open[i].Kind, State: FilingPending, Carried: true})
		}
	}
	return out
}
