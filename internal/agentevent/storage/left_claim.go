package storage

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// leftClaim is the claim that a release took a session row off last, and when.
type leftClaim struct {
	TaskID *bson.ObjectID `bson:"taskID"`
	BindID *bson.ObjectID `bson:"bindID"`
	At     time.Time      `bson:"at"`
}

type leftSession struct {
	model.Session `bson:",inline"`
	Left          *leftClaim `bson:"left"`
}

// of reports that the record is of the claim b and not of another one, also of the same task.
func (l *leftClaim) of(b *model.Binding) bool {
	if l == nil || l.TaskID == nil || *l.TaskID != b.TaskID {
		return false
	}
	if l.BindID == nil {
		return b.ID.IsZero()
	}
	return *l.BindID == b.ID
}
