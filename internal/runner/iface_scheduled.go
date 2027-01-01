package runner

import "go.mongodb.org/mongo-driver/v2/bson"

// ScheduledStartInput is a scheduled message that found no live session and
// starts one.
type ScheduledStartInput struct {
	// ID is the message's id and becomes the run's id, so one message can
	// never start two runs.
	ID bson.ObjectID
	// Machine is the computer's label as its sessions report it.
	Machine string
	Folder  string
	// Prompt is the session's whole first prompt.
	Prompt string
	// Person scheduled the message.
	Person string
}
