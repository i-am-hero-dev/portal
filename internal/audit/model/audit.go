package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ActionType represents the type of action performed on an object.
type ActionType string

const (
	ActionInsert  ActionType = "insert"
	ActionUpdate  ActionType = "update"
	ActionReplace ActionType = "replace"
	ActionDelete  ActionType = "delete"
)

// Audit is the input for creating an audit log entry.
type Audit struct {
	From           any        `bson:"from,omitempty" json:"from,omitempty"`
	To             any        `bson:"to,omitempty" json:"to,omitempty"`
	ObjectResource string     `bson:"objectResource" json:"objectResource"`
	ObjectAction   ActionType `bson:"objectAction" json:"objectAction"`
	UserID         string     `bson:"userID" json:"userID"`
	ObjectID       string     `bson:"objectID" json:"objectID"`
}

// AuditEntry is the persisted audit log entry.
type AuditEntry struct {
	ID bson.ObjectID `bson:"_id,omitempty" json:"id"`
	// TenantID is the account the entry belongs to, taken from the request
	// context on insert; reads filter by it (HERO-264). Empty for entries
	// written before any user was known (failed sign-ins) and for old entries.
	TenantID       string     `bson:"tenantID,omitempty" json:"tenantID,omitempty"`
	From           any        `bson:"from,omitempty" json:"from,omitempty"`
	To             any        `bson:"to,omitempty" json:"to,omitempty"`
	ObjectResource string     `bson:"objectResource" json:"objectResource"`
	ObjectAction   ActionType `bson:"objectAction" json:"objectAction"`
	UserID         string     `bson:"userID" json:"userID"`
	ObjectID       string     `bson:"objectID" json:"objectID"`
	CreatedAt      time.Time  `bson:"createdAt" json:"createdAt"`
}

// Filter represents filter options for querying audit logs.
type Filter struct {
	ObjectResource string
	ObjectAction   ActionType
	UserID         string
	ObjectID       string
	FromDate       *time.Time
	ToDate         *time.Time
	Page           int64
	PerPage        int64
}

// GetPage returns the page number, defaulting to 1.
func (f *Filter) GetPage() int64 {
	if f.Page <= 0 {
		return 1
	}
	return f.Page
}

// GetPerPage returns the per page limit, defaulting to 20.
func (f *Filter) GetPerPage() int64 {
	if f.PerPage <= 0 {
		return 20
	}
	return f.PerPage
}
