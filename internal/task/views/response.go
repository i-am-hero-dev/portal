// Package views provides task UI template data types.
package views

import (
	"fmt"
	"strings"
	"time"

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
	// Auto marks a step of a direct close by the owner (HERO-249).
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
	Status                 string
	CancelReason           string // why it was cancelled; set only while cancelled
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
	BlockedBy         []string // hex IDs of blocking siblings
	IsBlocked         bool     // true if BlockedBy is non-empty
	AssigneeID        string   // empty string = unassigned
	AssigneeName      string   // display name of AssigneeID; the page handlers fill it
	StatusHistory     []StatusHistoryItem
	// ClosedDirectly is true when the task is done because the owner closed
	// it straight to done, skipping review (HERO-249).
	ClosedDirectly bool
	References     []ReferenceItem
	// ClaimedBy is who holds an active claim ("" when none or expired);
	// ClaimIsAgent marks an agent (cyan ◆). Live is the agent liveness of
	// the task, set by the handler for subtask rows (HERO-248).
	ClaimedBy    string
	ClaimIsAgent bool
	Live         *LivenessView
	CreatedAt    time.Time
	UpdatedAt    time.Time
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
		Status:            t.Status,
		CancelReason:      t.CancelReason,
		OpenQuestions:     t.OpenQuestions(),
		BlockingQuestions: len(t.BlockingQuestions()),
		Type:              t.Type,
		Priority:          t.Priority,
		DependencyOrder:   t.DependencyOrder,
		BlockedBy:         blockedBy,
		IsBlocked:         len(t.BlockedBy) > 0,
		AssigneeID:        assigneeID,
		StatusHistory:     fromStatusHistory(t.StatusHistory),
		ClosedDirectly:    closedDirectly(t),
		References:        FromReferenceModels(t.References),
		ClaimedBy:         claimHolder(t, utc.Now()),
		ClaimIsAgent:      t.Claim != nil && t.Claim.ActorType == "agent",
		CreatedAt:         t.CreatedAt,
		UpdatedAt:         t.UpdatedAt,
	}
}

// FromModels converts a slice of task models to TaskItems.
func FromModels(tasks []*model.Task) []TaskItem {
	items := make([]TaskItem, len(tasks))
	for i, t := range tasks {
		items[i] = FromModel(t)
	}
	return items
}

// fromStatusHistory converts model StatusChange entries to template-friendly items
// with calculated durations between consecutive entries.
func fromStatusHistory(history []model.StatusChange) []StatusHistoryItem {
	if len(history) == 0 {
		return nil
	}
	items := make([]StatusHistoryItem, len(history))
	now := utc.Now()

	for i, h := range history { //nolint:gocritic // 128-byte entries, read-only loop
		var duration time.Duration
		if i < len(history)-1 {
			duration = history[i+1].ChangedAt.Sub(h.ChangedAt)
		} else {
			duration = now.Sub(h.ChangedAt)
		}
		items[i] = StatusHistoryItem{
			From: h.From, To: h.To,
			ChangedBy: h.By(), ChangedAt: h.ChangedAt,
			Reason: h.Reason, Auto: h.Auto, Duration: FormatDuration(duration),
		}
	}
	// Reverse so newest entries appear first (AC #2).
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	return items
}

// FormatTimeAgo returns a human-readable relative time string.
func FormatTimeAgo(t time.Time) string {
	d := utc.Now().Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		m := int(d.Minutes())
		if m == 1 {
			return "1 minute ago"
		}
		return fmt.Sprintf("%d minutes ago", m)
	case d < 24*time.Hour:
		h := int(d.Hours())
		if h == 1 {
			return "1 hour ago"
		}
		return fmt.Sprintf("%d hours ago", h)
	default:
		days := int(d.Hours()) / 24
		if days == 1 {
			return "1 day ago"
		}
		return fmt.Sprintf("%d days ago", days)
	}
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

// projectKeyOf returns the project key part of a task key ("HERO-12" →
// "HERO"); the task page header uses it as the first breadcrumb step.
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

// claimHolder names the holder of a still active claim, "" otherwise, with
// the same naming as every timeline (Claim.HolderName).
func claimHolder(t *model.Task, now time.Time) string {
	if !t.Claim.ActiveAt(now) {
		return ""
	}
	return t.Claim.HolderName()
}
