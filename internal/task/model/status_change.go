// Package model provides task domain data structures.
package model

import (
	"time"

	"iamhero.dev/pkg/actor"
)

// StatusChange records a single status transition for audit trail purposes.
// Embedded in the Task document's statusHistory array for atomic reads —
// no separate collection query needed for task-level display.
type StatusChange struct {
	From string `bson:"from" json:"from"`
	To   string `bson:"to" json:"to"`
	// ChangedBy is the actor ID: user ID, token ID or "system". Entries
	// written before ActorType existed hold the tenant ID for everyone.
	ChangedBy string `bson:"changedBy" json:"changedBy"`
	// ActorType is user, agent or system; ActorName is the display name
	// (token name for agents). Empty on entries written before HERO-66.
	ActorType string    `bson:"actorType,omitempty" json:"actorType,omitempty"`
	ActorName string    `bson:"actorName,omitempty" json:"actorName,omitempty"`
	ChangedAt time.Time `bson:"changedAt" json:"changedAt"`
	// Reason is set for system-initiated changes (e.g., "auto-complete", "auto-revert").
	// Empty for user-initiated status changes.
	Reason string `bson:"reason,omitempty" json:"reason,omitempty"`
	// Auto marks a step the system took on the way of a direct close by the
	// owner (HERO-249): todo → in_progress → review → done in one go. The
	// entries exist so transition listeners (webhooks, delivery, reports)
	// see a normal path; Reason holds the owner's explanation.
	Auto bool `bson:"auto,omitempty" json:"auto,omitempty"`
}

// By names who made the change for timelines (actor.DisplayName). A change
// whose ChangedBy is "system" is a system step whatever type it recorded.
func (c StatusChange) By() string { //nolint:gocritic // 128 bytes since the Auto flag; a value receiver keeps StatusChange{}.By() callable
	t := actor.Type(c.ActorType)
	if c.ChangedBy == "system" {
		t = actor.TypeSystem
	}
	return actor.DisplayName(t, c.ActorName, c.ChangedBy)
}
