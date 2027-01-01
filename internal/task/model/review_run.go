package model

import "go.mongodb.org/mongo-driver/v2/bson"

// ReviewRun names one question of an automatic review: its record and the run that was asked.
type ReviewRun struct {
	Record bson.ObjectID `bson:"record"`
	Run    bson.ObjectID `bson:"run"`
	// Late: the record did not wait for this answer any more when it was accepted, and nothing
	// had replaced it yet. The record's state says nothing of it: the record has to take it.
	Late bool `bson:"late,omitempty"`
	// RecordTakes: stored since a record takes its late answers. One without it was decided
	// by the hub as it stored it, and the record has no mark for it.
	RecordTakes bool `bson:"recordTakes,omitempty"`
}
