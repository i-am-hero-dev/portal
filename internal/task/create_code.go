package task

import "go.mongodb.org/mongo-driver/v2/bson"

// ByCode is what only code sets on a new task: no tool, form or API reads it from input.
type ByCode struct {
	// Finding is the key of the finding of an epic QA round that the task is for. It is
	// unique per tenant, also over deleted tasks: a finding gets one task, ever.
	Finding string
	// FindingRound is the QA round that files it.
	FindingRound *bson.ObjectID
	// FiledPoints: see model.Task.
	FiledPoints []string
	// Someday creates the task as an idea nobody committed to, not in todo.
	Someday bool
}
