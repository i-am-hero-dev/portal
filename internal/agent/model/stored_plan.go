// Package model — stored_plan.go defines the StoredPlan model for persisting
// LLM-generated plans in MongoDB. Plans are stored for review before the
// user approves them and they become real tasks (Story 7-3).
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// StoredPlan wraps a GeneratedPlan with metadata for MongoDB persistence.
// Lives in the planning_plans collection, keyed by PlanningRunID.
type StoredPlan struct {
	ID            bson.ObjectID `bson:"_id,omitempty"            json:"id"`
	TenantID      string        `bson:"tenantID"                 json:"tenantID"`
	ProjectID     bson.ObjectID `bson:"projectID"                json:"projectID"`
	TaskID        bson.ObjectID `bson:"taskID"                   json:"taskID"`
	PlanningRunID bson.ObjectID `bson:"planningRunID"            json:"planningRunID"`
	Plan          GeneratedPlan `bson:"plan"                     json:"plan"`
	CreatedAt     time.Time     `bson:"createdAt"                json:"createdAt"`
	UpdatedAt     time.Time     `bson:"updatedAt"                json:"updatedAt"`
}
