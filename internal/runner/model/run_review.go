package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ReviewPipeline reviews one commit in a fresh clone and does nothing else. The
// hub queues it by itself after a hand-over; nobody picks it for a task.
const ReviewPipeline = "check@v2"

// ReviewLane is the lane of a review run: it runs next to the live run of the
// task, whose session is often still open when the review starts, and next to a
// review of another kind or commit. Two attempts at one review share it.
func ReviewLane(kind, sha string) string { return "review-" + kind + "-" + sha[:min(12, len(sha))] }

// ReviewTime is how long one reviewer may take, the wait for a machine included.
const ReviewTime = 30 * time.Minute

// ReviewJob is what a review run looks at.
type ReviewJob struct {
	// Reaction is the record that waits for the verdict.
	Reaction bson.ObjectID `bson:"reaction" json:"-"`
	Repo     string        `bson:"repo"     json:"repo"` // owner/name
	SHA      string        `bson:"sha"      json:"sha"`  // full
	// Commits are the commits of the hand-over, the oldest first, SHA among them.
	Commits []string `bson:"commits" json:"commits"`
	Kind    string   `bson:"kind"    json:"kind"`  // check or security
	Model   string   `bson:"model"   json:"model"` // who reviews
}
