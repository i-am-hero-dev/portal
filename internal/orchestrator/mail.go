package orchestrator

import "go.mongodb.org/mongo-driver/v2/bson"

// MaxLetter bounds a message to an orchestrator, in bytes as it is sent to the run (quoted
// twice): each has to fit whole there, because a cut instruction can mean something else.
const MaxLetter = 2000

// Letter is what somebody writes to the orchestrator of a project.
type Letter struct {
	ProjectID bson.ObjectID
	// FromSession is the session that wrote, "" when it did not say.
	FromSession string
	Text        string
}

// Posted is a letter that the orchestrator reads with its next run.
type Posted struct {
	ID bson.ObjectID
	// Paused: no run starts until the owner resumes.
	Paused bool
}
