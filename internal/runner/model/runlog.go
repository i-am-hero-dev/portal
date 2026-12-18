package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Run log limits (HERO-167). The log is a tail, not an archive: the agent's
// own session file and the task's comments hold the history.
const (
	// LogKeepRunes is how many characters (Unicode code points) of a run's
	// output the hub keeps: the last 32 K of them. Counted in characters
	// because MongoDB cuts strings by code point; a byte cut could split a
	// UTF-8 character. At most 4 bytes each, so the document stays under
	// 128 KB.
	LogKeepRunes = 32 << 10
	// LogTTL is how long a run's log lives after its last chunk. Runs
	// themselves never expire, so the log carries its own TTL (a TTL index
	// on ExpiresAt).
	LogTTL = 14 * 24 * time.Hour
)

// RunLog is the tail of one run's output, kept in "agent_run_logs", one
// document per run (its _id is the run's id). The text is untrusted agent
// output: views must escape it.
type RunLog struct {
	// ID is the run's id.
	ID       bson.ObjectID `bson:"_id"      json:"-"`
	TenantID string        `bson:"tenantID" json:"-"`
	TaskID   bson.ObjectID `bson:"taskID"   json:"-"`
	// Text is the last LogKeepRunes characters received.
	Text string `bson:"text" json:"-"`
	// Total counts every character ever received, so a view can say
	// "earlier output not shown" when it is larger than the text.
	Total     int64     `bson:"total"     json:"-"`
	UpdatedAt time.Time `bson:"updatedAt" json:"-"`
	// ExpiresAt is when the TTL index removes the document.
	ExpiresAt time.Time `bson:"expiresAt" json:"-"`
}
