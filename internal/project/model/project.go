// Package model provides project domain data structures.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// Project represents a user's project.
type Project struct {
	ID       bson.ObjectID `bson:"_id,omitempty"       json:"id"`
	TenantID string        `bson:"tenantID"            json:"tenantID"`
	Name     string        `bson:"name"                json:"name"`
	// Key is the short uppercase prefix used for JIRA-like task keys (e.g., "HERO").
	// Generated from the project name on creation. Must be unique per tenant.
	Key         string `bson:"key"                 json:"key"`
	Description string `bson:"description"         json:"description"`
	// Overview is the project's current state (what is being done, problems),
	// markdown. Unlike Description (goals, stable) it changes often and is
	// written by people, agents or automation.
	Overview string `bson:"overview,omitempty" json:"overview,omitempty"`
	// OverviewUpdatedAt is when Overview last changed; nil while empty.
	OverviewUpdatedAt *time.Time `bson:"overviewUpdatedAt,omitempty" json:"overviewUpdatedAt,omitempty"`
	// PRD is the project's product document: why it exists, its users, what
	// they get, how it earns, goals and non-goals, current focus. Markdown,
	// written by the owner (agents only read it). Every save is kept as a
	// PRDVersion; see prd.go. Empty means the project has none yet.
	PRD string `bson:"prd,omitempty" json:"prd,omitempty"`
	// PRDUpdatedAt is when PRD last changed; nil while empty.
	PRDUpdatedAt *time.Time `bson:"prdUpdatedAt,omitempty" json:"prdUpdatedAt,omitempty"`
	// PRDDraft is a proposed PRD waiting for the owner (from the goals
	// interview or another agent); nil when there is none. One per project.
	PRDDraft *PRDDraft `bson:"prdDraft,omitempty" json:"prdDraft,omitempty"`
	Settings Settings  `bson:"settings"            json:"settings"`
	// Type is parallel (default), sequential or single_action; see gtd.go.
	Type string `bson:"type,omitempty" json:"type,omitempty"`
	// Status is active (default), on_hold (someday/maybe), dropped or done.
	Status string `bson:"status,omitempty" json:"status,omitempty"`
	// Area groups projects into areas of responsibility ("Work", "Home").
	Area string `bson:"area,omitempty" json:"area,omitempty"`
	// ReviewEveryDays is the review cadence; 0 means the default (7).
	ReviewEveryDays int `bson:"reviewEveryDays,omitempty" json:"reviewEveryDays,omitempty"`
	// LastReviewedAt is when the user last marked the project reviewed.
	LastReviewedAt *time.Time `bson:"lastReviewedAt,omitempty" json:"lastReviewedAt,omitempty"`
	CreatedAt      time.Time  `bson:"createdAt"           json:"createdAt"`
	UpdatedAt      time.Time  `bson:"updatedAt"           json:"updatedAt"`
	DeletedAt      *time.Time `bson:"deletedAt,omitempty" json:"deletedAt,omitempty"`
}

// Settings holds project-specific settings.
type Settings struct {
	// StatusWorkflow defines the allowed task statuses and transitions for this project.
	// Nil means the project uses the default workflow (todo -> in_progress -> review -> done).
	StatusWorkflow *taskmodel.StatusWorkflow `bson:"statusWorkflow,omitempty" json:"statusWorkflow,omitempty"`
	// StuckAfterMinutes is how long a session holding a task of this project
	// may send no hook event before it is estimated to be stuck; 0 means the
	// default (15).
	StuckAfterMinutes int `bson:"stuckAfterMinutes,omitempty" json:"stuckAfterMinutes,omitempty"`
	// PaceRepairsPct and PaceTakenBack are the limits of the pace card; 0 means the
	// default (PaceLimits).
	PaceRepairsPct int `bson:"paceRepairsPct,omitempty" json:"paceRepairsPct,omitempty"`
	PaceTakenBack  int `bson:"paceTakenBack,omitempty" json:"paceTakenBack,omitempty"`
}
