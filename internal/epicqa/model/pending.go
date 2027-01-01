package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Pending is a task that changed and whose epic still has to be asked about: see
// storage.Pending.
type Pending struct {
	TaskID   bson.ObjectID `bson:"_id"`
	TenantID string        `bson:"tenantID"`
	// Person made the change; the round runs on their computer.
	Person    string    `bson:"person"`
	ChangedAt time.Time `bson:"changedAt"`
	// Mark is new with each mark: the drain deletes only the mark it read.
	Mark bson.ObjectID `bson:"mark"`
}
