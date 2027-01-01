package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Ask says that a session can take more tasks now. A session has one, its newest: its room
// is asked of one project at a time, so that two do not fill it twice.
type Ask struct {
	ProjectID bson.ObjectID `bson:"projectID"`
	SessionID string        `bson:"sessionID"`
	Slots     int           `bson:"slots"`
	At        time.Time     `bson:"at"`
}
