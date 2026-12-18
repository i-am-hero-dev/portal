// Package model — stale_detection.go provides data structures for the stale
// task detection feature. These types capture the results of a stale detection
// scan across a project's tasks.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// StaleDetectionResult holds the outcome of a stale detection scan for one project.
// Built by the StaleDetectionService after scanning all non-done statuses.
type StaleDetectionResult struct {
	TenantID    string          `json:"tenantID"`
	ProjectID   bson.ObjectID   `json:"projectID"`
	ProjectName string          `json:"projectName"`
	StaleTasks  []StaleTaskInfo `json:"staleTasks"`
	DetectedAt  time.Time       `json:"detectedAt"`
	ActionID    bson.ObjectID   `json:"actionID"`
}

// StaleTaskInfo describes a single task that was flagged as stale.
type StaleTaskInfo struct {
	TaskID              bson.ObjectID `json:"taskID"`
	TaskKey             string        `json:"taskKey"`
	Title               string        `json:"title"`
	Status              string        `json:"status"`
	DaysSinceLastChange int           `json:"daysSinceLastChange"`
	LastChangeAt        time.Time     `json:"lastChangeAt"`
	StaleAt             time.Time     `json:"staleAt"`
}
