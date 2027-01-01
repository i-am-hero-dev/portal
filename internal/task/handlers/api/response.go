// Package api provides task JSON API handlers.
package api

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// CreateTaskRequest is the request body for creating a task.
type CreateTaskRequest struct {
	ProjectID    string `json:"projectID"`
	ParentTaskID string `json:"parentTaskID,omitempty"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	Type         string `json:"type"`
	Priority     string `json:"priority"`
	AssigneeID   string `json:"assigneeID"`
	AutoPlan     bool   `json:"autoPlan,omitempty"`
	DeferUntil   string `json:"deferUntil,omitempty"`
	DeferReason  string `json:"deferReason,omitempty"`
	DueAt        string `json:"dueAt,omitempty"`
	Flagged      bool   `json:"flagged,omitempty"`
}

// UpdateTaskRequest is the request body for updating a task.
type UpdateTaskRequest struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Status      *string `json:"status"`
	// Reason is required with status "cancelled".
	Reason     *string  `json:"reason,omitempty"`
	Type       *string  `json:"type"`
	Priority   *string  `json:"priority"`
	AssigneeID *string  `json:"assigneeID"`
	BlockedBy  []string `json:"blockedBy,omitempty"`
	// DeferUntil/DueAt: omitted = unchanged, "" = clear, YYYY-MM-DD or RFC3339.
	DeferUntil *string `json:"deferUntil,omitempty"`
	// DeferReason: what the task waits for; goes away with the date.
	DeferReason *string `json:"deferReason,omitempty"`
	DueAt       *string `json:"dueAt,omitempty"`
	Flagged     *bool   `json:"flagged,omitempty"`
	// Repeat sets the repeat rule ({"every":1,"unit":"week","from":"due"});
	// clearRepeat removes it.
	Repeat      *model.RepeatRule `json:"repeat,omitempty"`
	ClearRepeat bool              `json:"clearRepeat,omitempty"`
	// DependsOn: omitted = unchanged, [] = clear, IDs = replace.
	DependsOn []string `json:"dependsOn,omitempty"`
}

// TaskResponse is the JSON response for a task.
type TaskResponse struct {
	ID              string             `json:"id"`
	ProjectID       string             `json:"projectID"`
	ParentTaskID    string             `json:"parentTaskID,omitempty"`
	Key             string             `json:"key"`
	Number          int64              `json:"number"`
	Title           string             `json:"title"`
	Description     string             `json:"description"`
	Status          string             `json:"status"`
	HeldFrom        string             `json:"heldFrom,omitempty"` // on hold: the status it goes back to
	CancelReason    string             `json:"cancelReason,omitempty"`
	Type            string             `json:"type"`
	Priority        string             `json:"priority"`
	DependencyOrder int                `json:"dependencyOrder"`
	BlockedBy       []string           `json:"blockedBy,omitempty"`
	DependsOn       []string           `json:"dependsOn,omitempty"`
	AssigneeID      *string            `json:"assigneeID,omitempty"`
	Tags            []model.TagPair    `json:"tags,omitempty"`
	DeferUntil      *time.Time         `json:"deferUntil,omitempty"`
	DeferReason     string             `json:"deferReason,omitempty"`
	DueAt           *time.Time         `json:"dueAt,omitempty"`
	Flagged         bool               `json:"flagged,omitempty"`
	CompletedAt     *time.Time         `json:"completedAt,omitempty"`
	Repeat          *model.RepeatState `json:"repeat,omitempty"`
	Claim           *model.Claim       `json:"claim,omitempty"`
	// Subtasks is done/total of the direct subtasks; absent when there are none.
	Subtasks  *model.SubtaskCount `json:"subtasks,omitempty"`
	CreatedAt string              `json:"createdAt"`
	UpdatedAt string              `json:"updatedAt"`
}

// SetTagRequest is the request body for adding or changing one tag.
type SetTagRequest struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// DescriptionHistoryResponse lists description edits, newest first.
type DescriptionHistoryResponse struct {
	Data []*model.DescriptionChange `json:"data"`
}

// ReorderRequest is the request body for reordering a subtask.
type ReorderRequest struct {
	Order int `json:"order"`
}

// DataResponse wraps a single item response.
type DataResponse struct {
	Data          TaskResponse `json:"data"`
	PlanningRunID string       `json:"planningRunID,omitempty"`
}

// ListResponse wraps a list of tasks.
type ListResponse struct {
	Data []TaskResponse `json:"data"`
}

func toResponse(t *model.Task) TaskResponse {
	var parentID string
	if t.ParentTaskID != nil {
		parentID = t.ParentTaskID.Hex()
	}

	blockedBy := make([]string, 0, len(t.BlockedBy))
	for _, b := range t.BlockedBy {
		blockedBy = append(blockedBy, b.Hex())
	}

	return TaskResponse{
		ID:              t.ID.Hex(),
		ProjectID:       t.ProjectID.Hex(),
		ParentTaskID:    parentID,
		Key:             t.Key,
		Number:          t.Number,
		Title:           t.Title,
		Description:     t.Description,
		Status:          t.Status,
		HeldFrom:        t.HeldFrom,
		CancelReason:    t.CancelReason,
		Type:            t.Type,
		Priority:        t.Priority,
		DependencyOrder: t.DependencyOrder,
		BlockedBy:       blockedBy,
		DependsOn:       hexIDs(t.DependsOn),
		AssigneeID:      t.AssigneeID,
		Tags:            t.Tags,
		DeferUntil:      t.DeferUntil,
		DeferReason:     t.DeferReason,
		DueAt:           t.DueAt,
		Flagged:         t.Flagged,
		CompletedAt:     t.CompletedAt,
		Repeat:          t.Repeat,
		Claim:           t.Claim,
		CreatedAt:       t.CreatedAt.Format(time.RFC3339),
		UpdatedAt:       t.UpdatedAt.Format(time.RFC3339),
	}
}

// hexIDs converts ObjectIDs to their hex strings for JSON responses.
func hexIDs(ids []bson.ObjectID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, id.Hex())
	}
	return out
}
