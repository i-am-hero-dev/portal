package task

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// PastQuery asks for the findings of earlier reviews on some files.
type PastQuery struct {
	ProjectID bson.ObjectID
	NotTask   bson.ObjectID // its own findings are left out
	Repo      string        // owner/name; a verdict whose repo nobody knew is left out
	Files     []string      // from the root of the repo, as git names them
	Limit     int
}

// PastPoint is a finding of an earlier review of another task.
type PastPoint struct {
	TaskKey string
	SHA     string // the commit that was reviewed, "" when not known
	At      time.Time
	Point   model.ReviewPoint
}
