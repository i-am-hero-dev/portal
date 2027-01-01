package orchestrator

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// EventQuery asks what happened in a project from Since until before Until.
type EventQuery struct {
	ProjectID    bson.ObjectID
	ProjectKey   string
	Sessions     []string // the open sessions the orchestrator may use
	Reviewers    []string // those of them that only review
	Owner        string   // of the orchestrator now: only their messages are read
	Since, Until time.Time
	// LettersSince replaces Since for the messages; zero = Since.
	LettersSince time.Time
}
