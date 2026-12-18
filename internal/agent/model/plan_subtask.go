// Package model — plan_subtask.go defines the PlanSubtask and GeneratedPlan
// models for LLM-generated implementation plans. A GeneratedPlan contains
// ordered subtasks with dependencies and file ownership derived from the
// knowledge graph. Plans are stored for review before becoming real tasks.
package model

import (
	"fmt"
	"time"

	"iamhero.dev/pkg/errx"
)

// PlanComplexity represents the estimated implementation complexity of a subtask.
type PlanComplexity string

const (
	ComplexityLow    PlanComplexity = "low"
	ComplexityMedium PlanComplexity = "medium"
	ComplexityHigh   PlanComplexity = "high"
)

// allComplexities is the canonical list of valid complexities.
var allComplexities = []PlanComplexity{ComplexityLow, ComplexityMedium, ComplexityHigh}

// validComplexities is derived from allComplexities so the two never diverge.
var validComplexities = func() map[PlanComplexity]bool {
	m := make(map[PlanComplexity]bool, len(allComplexities))
	for _, c := range allComplexities {
		m[c] = true
	}
	return m
}()

// IsValidComplexity reports whether c is a recognised plan complexity.
func IsValidComplexity(c PlanComplexity) bool { return validComplexities[c] }

// PlanSubtask represents a single subtask in an LLM-generated plan.
// Order is 1-based and determines execution sequence. DependsOn references
// other subtasks by their Order numbers (must be lower, preventing cycles).
type PlanSubtask struct {
	Order         int            `bson:"order"                    json:"order"`
	Title         string         `bson:"title"                    json:"title"`
	Description   string         `bson:"description"              json:"description"`
	Complexity    PlanComplexity `bson:"complexity"                json:"complexity"`
	DependsOn     []int          `bson:"dependsOn,omitempty"      json:"dependsOn,omitempty"`
	FileOwnership []string       `bson:"fileOwnership,omitempty"  json:"fileOwnership,omitempty"`
	Rationale     string         `bson:"rationale"                json:"rationale"`
}

// GeneratedPlan holds the complete output of an LLM planning analysis.
// Stored in the planning_plans collection for review before task creation.
type GeneratedPlan struct {
	TaskID          string        `bson:"taskID"                   json:"taskID"`
	SubtaskCount    int           `bson:"subtaskCount"             json:"subtaskCount"`
	Subtasks        []PlanSubtask `bson:"subtasks"                 json:"subtasks"`
	TotalComplexity string        `bson:"totalComplexity"          json:"totalComplexity"`
	EstimatedEffort string        `bson:"estimatedEffort"          json:"estimatedEffort"`
	GeneratedAt     time.Time     `bson:"generatedAt"              json:"generatedAt"`
}

// MaxSubtasksConst is the upper limit for subtasks in a plan. More than 10
// suggests the task should be decomposed into multiple high-level tasks.
// TODO: externalize to config env var (PLANNING_MAX_SUBTASKS) instead of
// hardcoding. Removed dead PlanningConfig from config.go — when wiring is
// needed, add config injection to PlanningActivitiesConfig and PlanReviewConfig.
const MaxSubtasksConst = 10

// Validate checks that the GeneratedPlan has valid structure: non-empty titles,
// valid complexity values, and valid dependency references (no self-references,
// no forward references, no circular dependencies).
func (p *GeneratedPlan) Validate() error {
	if len(p.Subtasks) == 0 {
		return errx.Validation("plan must have at least one subtask")
	}
	if len(p.Subtasks) > MaxSubtasksConst {
		return errx.Validation(fmt.Sprintf("plan has %d subtasks, max is %d", len(p.Subtasks), MaxSubtasksConst))
	}

	// Reconcile SubtaskCount with the actual slice length to prevent divergence.
	p.SubtaskCount = len(p.Subtasks)

	orderSet := make(map[int]bool, len(p.Subtasks))
	for i, st := range p.Subtasks {
		if st.Title == "" {
			return errx.Validation(fmt.Sprintf("subtask[%d]: title is required", i))
		}
		if !IsValidComplexity(st.Complexity) {
			return errx.Validation(fmt.Sprintf("subtask[%d]: invalid complexity %q", i, st.Complexity))
		}
		if st.Order <= 0 {
			return errx.Validation(fmt.Sprintf("subtask[%d]: order must be positive", i))
		}
		if orderSet[st.Order] {
			return errx.Validation(fmt.Sprintf("subtask[%d]: duplicate order %d", i, st.Order))
		}
		orderSet[st.Order] = true
	}

	// Delegate dependency validation (self-refs, forward refs, invalid refs,
	// and cycle detection via Kahn's algorithm) to ValidateDependencies.
	return ValidateDependencies(p.Subtasks)
}
