// Package assignnotify tells the person a task is assigned to when something
// happens to it: it was assigned to them, someone commented, or its status
// moved. The channel is the existing web push of the person's devices; the
// work runs as a Temporal workflow in the waiter, so a slow push service never
// holds up the change that caused it.
//
// Outgoing webhooks get their own event, task.assigned, from the task service;
// this package is only the per-person notice.
package assignnotify

// Kind is what happened to the task.
type Kind string

const (
	// KindAssigned: the task was assigned to the person.
	KindAssigned Kind = "assigned"
	// KindStatus: the status of their task moved; Detail is the new status.
	KindStatus Kind = "status"
	// KindComment: someone commented on their task.
	KindComment Kind = "comment"
	// KindLimit: a day budget of a project's orchestrator is nearly or wholly
	// used. AssigneeID is the owner of the settings, no TaskKey.
	KindLimit Kind = "limit"
	// KindReviewLimit is the same for the day budget of its reviews: a newer push
	// replaces the older one of the same budget only.
	KindReviewLimit Kind = "review-limit"
)

// Notice is one push to send. It carries the task key and title only: never a
// comment or a description, which can be long and are written by agents.
type Notice struct {
	Kind       Kind   `json:"kind"`
	AssigneeID string `json:"assigneeID"`
	// TenantID is the tenant the task lives in. The push goes to devices
	// registered in any tenant, so before sending the activity asks whether the
	// assignee still belongs to this one: a person removed after the change was
	// scheduled must not get its key and title.
	TenantID string `json:"tenantID"`
	TaskKey  string `json:"taskKey"`
	Title    string `json:"title"`
	// ProjectID is the project of a notice about a limit; the settings of its
	// orchestrator are opened.
	ProjectID string `json:"projectID,omitempty"`
	// Detail is the new status for KindStatus, the heading for a limit (Title is
	// the line below it); empty otherwise.
	Detail string `json:"detail,omitempty"`
}
