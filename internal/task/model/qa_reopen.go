package model

import "go.mongodb.org/mongo-driver/v2/bson"

// QAReopen marks that an epic QA round moved the done task back to todo, so that no retry
// moves it again. It is written in the same write as the move.
type QAReopen struct {
	Round bson.ObjectID `bson:"round"`
	// Moves is Task.Round before the move.
	Moves int `bson:"moves"`
}

// QAReopenedBy is the mark of the round, nil when it did not reopen the task.
func (t *Task) QAReopenedBy(round bson.ObjectID) *QAReopen {
	for i := range t.QAReopens {
		if t.QAReopens[i].Round == round {
			return &t.QAReopens[i]
		}
	}
	return nil
}
