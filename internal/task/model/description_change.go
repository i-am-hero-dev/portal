// Package model — description_change.go records edits of a task description.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// DescriptionChange is one edit of a task description. The previous text is
// kept whole (descriptions are capped by the task service), which makes
// "what did the agent change" answerable without diff tooling.
type DescriptionChange struct {
	ID         bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID   string        `bson:"tenantID"      json:"-"`
	TaskID     bson.ObjectID `bson:"taskID"        json:"taskID"`
	Previous   string        `bson:"previous"      json:"previous"`
	Current    string        `bson:"current"       json:"current"`
	ChangedBy  string        `bson:"changedBy"     json:"changedBy"`
	AuthorType string        `bson:"authorType"    json:"authorType"`
	AuthorName string        `bson:"authorName,omitempty" json:"authorName,omitempty"`
	ChangedAt  time.Time     `bson:"changedAt"     json:"changedAt"`
}
