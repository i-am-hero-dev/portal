package model

import (
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// QAGate is what epic QA rounds keep on an epic. Its stored sets only grow.
type QAGate struct {
	// QAMarks are the rounds that marked the epic; QAConfirmed those a person closed it over.
	QAMarks     []QAMark        `bson:"qaMarks,omitempty"     json:"-"`
	QAConfirmed []bson.ObjectID `bson:"qaConfirmed,omitempty" json:"-"`
	// PendingQAMark is added to QAMarks by a save on a revision, and by no other.
	PendingQAMark *QAMark `bson:"-" json:"-"`
	// PendingQAConfirmed is added to QAConfirmed by such a save that writes done.
	PendingQAConfirmed []bson.ObjectID `bson:"-" json:"-"`
}

// QAMark marks on an epic that an epic QA round has findings for it. It is written once per
// round, so that a close decided before it is refused and no retry moves the epic again.
type QAMark struct {
	Round bson.ObjectID `bson:"round"`
}

// QAMarkOf is the mark of the round, nil when the round did not mark the task.
func (t *Task) QAMarkOf(round bson.ObjectID) *QAMark {
	for i := range t.QAMarks {
		if t.QAMarks[i].Round == round {
			return &t.QAMarks[i]
		}
	}
	return nil
}

// QAConfirmedOver reports whether a person closed the epic over the findings of the round.
func (t *Task) QAConfirmedOver(round bson.ObjectID) bool {
	return slices.Contains(t.QAConfirmed, round)
}

// ConfirmQARounds takes the rounds a person confirmed. They are stored only by a save that
// writes done with PendingRev set, so a refused or unguarded close confirms nothing.
func (t *Task) ConfirmQARounds(rounds ...bson.ObjectID) {
	for _, round := range rounds {
		if !t.QAConfirmedOver(round) && !slices.Contains(t.PendingQAConfirmed, round) {
			t.PendingQAConfirmed = append(t.PendingQAConfirmed, round)
		}
	}
}
