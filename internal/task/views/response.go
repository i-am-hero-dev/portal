// Package views provides task UI template data types.
package views

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// StatusHistoryItem represents a status change entry for display in templates.
type StatusHistoryItem struct {
	From      string
	To        string
	ChangedBy string
	ChangedAt time.Time
	Reason    string
	// Auto marks a step of a direct close by the owner.
	Auto     bool
	Duration string // human-readable duration (e.g., "2h 15m")
}

// TaskItem represents a task for display in templates.
type TaskItem struct {
	ID           string
	ProjectID    string
	ParentTaskID string // empty = root task
	// ParentKey and ParentTitle name the parent for the task page head; the
	// page handlers fill them (FromModel only knows the parent's ID).
	ParentKey, ParentTitle string
	Key                    string
	Title                  string
	Description            string
	// Status is the workflow status, also while the task is on hold: what may be
	// done with it depends on this one. ShownStatus is what it reads as.
	Status       string
	OnHold       bool
	CancelReason string // why it was cancelled; set only while cancelled
	// OpenQuestions counts questions waiting for the owner: below 1280px,
	// where the right column is hidden, a chip in the header opens it.
	OpenQuestions int
	// BlockingQuestions counts the open owner questions that refuse done (the
	// system split offer is not one): the status menu does not ask for a
	// closing reason it would not accept.
	BlockingQuestions int
	Type              string
	Priority          string
	DependencyOrder   int
	BlockedBy         []string            // hex IDs of blocking siblings
	IsBlocked         bool                // it is open and so is one of BlockedBy; only FromModels knows it
	AssigneeID        string              // empty string = unassigned
	AssigneeName      string              // display name of AssigneeID; the page handlers fill it
	StatusHistory     []StatusHistoryItem // only FromModelWithHistory fills it
	// ClosedDirectly is true when the task is done because the owner closed
	// it straight to done, skipping review.
	ClosedDirectly bool
	References     []ReferenceItem
	// ClaimedBy is who holds an active claim ("" when none or expired), filled by FromModels;
	// ClaimIsAgent marks an agent (cyan ◆). Live is the agent liveness of
	// the task, set by the handler for subtask rows.
	ClaimedBy    string
	ClaimIsAgent bool
	Live         *LivenessView
	// Handed and Reviewing are the "handed to" and "reviewer" rows of the
	// head; nil shows no row.
	Handed, Reviewing *HandoffRow
	// Waits is what a task in review with an ok verdict still waits for, set
	// by the handlers; nil shows nothing.
	Waits *model.ReviewWait
	Hold  []model.HeldReason // what a task on hold waits for
	// WaitDeps are the tasks an open task waits for or did (see waitDeps).
	WaitDeps []string
	// Tier is the tier chip of a subtask row, set by the handler from one
	// batched tier lookup; nil shows no chip.
	Tier      *TierMark
	CreatedAt time.Time
	UpdatedAt time.Time
}

// FromModel converts a task model to a template-friendly TaskItem.
func FromModel(t *model.Task) TaskItem {
	var assigneeID string
	if t.AssigneeID != nil {
		assigneeID = *t.AssigneeID
	}
	var parentID string
	if t.ParentTaskID != nil {
		parentID = t.ParentTaskID.Hex()
	}
	blockedBy := make([]string, len(t.BlockedBy))
	for i, b := range t.BlockedBy {
		blockedBy[i] = b.Hex()
	}
	return TaskItem{
		ID:                t.ID.Hex(),
		ProjectID:         t.ProjectID.Hex(),
		ParentTaskID:      parentID,
		Key:               t.Key,
		Title:             t.Title,
		Description:       t.Description,
		Status:            t.WorkStatus(),
		OnHold:            t.Status == model.StatusHold,
		CancelReason:      t.CancelReason,
		OpenQuestions:     t.OpenQuestions(),
		BlockingQuestions: len(t.BlockingQuestions()),
		Type:              t.Type,
		Priority:          t.Priority,
		DependencyOrder:   t.DependencyOrder,
		BlockedBy:         blockedBy,
		AssigneeID:        assigneeID,
		ClosedDirectly:    closedDirectly(t),
		References:        FromReferenceModels(t.References),
		ClaimIsAgent:      t.Claim != nil && t.Claim.ActorType == "agent",
		Handed:            handedRow(t, utc.Now()),
		Reviewing:         reviewingRow(t, utc.Now()),
		WaitDeps:          waitDeps(t),
		CreatedAt:         t.CreatedAt,
		UpdatedAt:         t.UpdatedAt,
	}
}

// FromModels converts all subtasks of one parent to TaskItems, as reader sees them. Blockers are
// siblings, so the list itself says which are open; one that is not in it was
// deleted and holds nothing.
func FromModels(tasks []*model.Task, reader Reader) []TaskItem {
	open := make(map[bson.ObjectID]bool, len(tasks))
	for _, t := range tasks {
		open[t.ID] = !model.IsClosed(t.Status)
	}
	items := make([]TaskItem, len(tasks))
	for i, t := range tasks {
		items[i] = FromModel(t)
		items[i].ClaimedBy = claimHolder(t, utc.Now(), reader)
		items[i].IsBlocked = open[t.ID] && slices.ContainsFunc(t.BlockedBy, func(id bson.ObjectID) bool { return open[id] })
	}
	return items
}

// ReferenceItem represents an external reference for display in templates.
type ReferenceItem struct {
	URL          string
	Label        string
	SourceType   string // "jira", "github-issue", "slack", "other"
	ExtractedKey string // "PROJ-123", "owner/repo#42", etc.
	AddedAt      time.Time
	AddedBy      string
	TimeAgo      string
}

// FromReferenceModel converts a reference model to a template-friendly ReferenceItem.
func FromReferenceModel(r model.Reference) ReferenceItem {
	return ReferenceItem{
		URL: r.URL, Label: r.Label,
		SourceType: string(r.SourceType), ExtractedKey: r.ExtractedKey,
		AddedAt: r.AddedAt, AddedBy: r.AddedBy,
		TimeAgo: FormatTimeAgo(r.AddedAt),
	}
}

// FromReferenceModels converts a slice of reference models to ReferenceItems.
func FromReferenceModels(refs []model.Reference) []ReferenceItem {
	items := make([]ReferenceItem, len(refs))
	for i, r := range refs {
		items[i] = FromReferenceModel(r)
	}
	return items
}

// FormatDuration formats a duration as human-readable text (e.g., "2h 15m", "3d 4h").
func FormatDuration(d time.Duration) string {
	if d < time.Minute {
		return "< 1m"
	}
	hours := int(d.Hours())
	mins := int(d.Minutes()) % 60
	days := hours / 24
	hours %= 24

	if days > 0 {
		return fmt.Sprintf("%dd %dh", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

// Crumb is one ancestor in a subtask's breadcrumb.
type Crumb struct {
	ID, Key, Title string
}

// projectKeyOf returns the project key part of a task key ("DEMO-12" →
// "DEMO"); the task page header uses it as the first breadcrumb step.
func projectKeyOf(taskKey string) string {
	if i := strings.LastIndex(taskKey, "-"); i > 0 {
		return taskKey[:i]
	}
	return taskKey
}

// closedDirectly reports whether the task's current "done" came from a
// direct close: it is done now and the last status change is an auto step
// into done (a later reopen makes the last change something else).
func closedDirectly(t *model.Task) bool {
	if t.Status != model.StatusDone || len(t.StatusHistory) == 0 {
		return false
	}
	last := t.StatusHistory[len(t.StatusHistory)-1]
	return last.Auto && last.To == model.StatusDone
}
