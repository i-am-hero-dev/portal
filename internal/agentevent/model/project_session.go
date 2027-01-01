package model

import "time"

// ProjectSession is one Claude Code session as seen from a project: the
// events a routing rule assigned to the project, grouped by session. It is
// what the project page lists (HERO-80).
type ProjectSession struct {
	SessionID string `bson:"sessionID"`
	// Machine and Branch are from the session's newest event.
	Machine string    `bson:"machine"`
	Branch  string    `bson:"branch"`
	First   time.Time `bson:"first"`
	Last    time.Time `bson:"last"`
	Events  int       `bson:"events"`
	// TaskKey is a task some of the events are linked to ("" for none).
	TaskKey string `bson:"taskKey"`
}
