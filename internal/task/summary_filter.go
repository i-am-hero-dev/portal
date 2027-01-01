package task

import "go.mongodb.org/mongo-driver/v2/bson"

// SummaryFilter says which tasks a summary list reads.
type SummaryFilter struct {
	ProjectIDs []bson.ObjectID
	Status     string // "" = any
	// Refs are task keys (upper case) or ids; only these tasks are read. Empty
	// = every task of the projects.
	Refs []string
}
