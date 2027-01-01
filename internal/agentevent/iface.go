// Package agentevent records Claude Code hook events so the tracker knows an
// agent is alive on a task without the agent calling tools for it. Hooks
// post every event here; a claim_task call binds the session to the task and
// all later events of the session are kept with that task.
package agentevent

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// ErrSessionNotFound is returned by Storage.FindSession for an unknown session.
var ErrSessionNotFound = errors.New("agent session not found")

// OpenRetry is how long one try to pick a new session up is left alone.
const OpenRetry = time.Minute

// ErrSessionTaken refuses an event for a session id another member of the
// tenant already uses.
var ErrSessionTaken = errx.Conflict("this session belongs to another member")

// Storage persists events and sessions. Every method is tenant-scoped by the
// tenant in ctx.
type Storage interface {
	InsertEvent(ctx context.Context, e *model.Event) error
	// FindSession returns ErrSessionNotFound when the session has no document yet.
	FindSession(ctx context.Context, sessionID string) (*model.Session, error)
	// RunsAnother reports whether a session other than sessionID is open in the
	// claude process of that MCP caller.
	RunsAnother(ctx context.Context, caller, sessionID string) (bool, error)
	// MachinePluginVersion reports whether a session on the machine already
	// reported version, and the version its latest active session reported.
	MachinePluginVersion(ctx context.Context, machine, version string) (seen bool, last string, err error)
	// ApplySession creates the session document if needed and applies u.
	ApplySession(ctx context.Context, u *model.SessionUpdate) error
	// MoveBinding binds the session to `to`, or to no task when it is nil, as long
	// as it is open and bound as in seen. false: it changed since.
	MoveBinding(ctx context.Context, seen *model.Session, to *model.Binding, released time.Time) (bool, error)
	// MarkOpened takes the try to do what is done once for a new session: true for the
	// first one, and again after OpenRetry while OpenedDone was not called for that project.
	MarkOpened(ctx context.Context, sessionID string, projectID bson.ObjectID, at time.Time) (bool, error)
	// OpenedDone ends the tries.
	OpenedDone(ctx context.Context, sessionID string) error
	// SessionsForTasks returns the sessions currently bound to any of the
	// tasks (taskID set), in one query.
	SessionsForTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Session, error)
	// RecentEvents returns the newest events of a task (newest first) with
	// only the fields model.Summarize needs; hookEvent "" means any kind.
	RecentEvents(ctx context.Context, taskID bson.ObjectID, hookEvent string, limit int) ([]model.Event, error)
	// EventTimes returns when the task's events arrived since `since`.
	EventTimes(ctx context.Context, taskID bson.ObjectID, since time.Time, limit int) ([]time.Time, error)
}

// TaskResolver looks a task up by key. It is the task service, so the tenant
// and the token's area scope apply: a key outside the token's areas is
// reported as not found.
type TaskResolver interface {
	GetByKey(ctx context.Context, key string) (*taskmodel.Task, error)
}

// ClaimReader reads tasks with their claims, in one query and only what the
// caller may see.
type ClaimReader interface {
	ByIDs(ctx context.Context, ids []bson.ObjectID) ([]*taskmodel.Task, error)
}

// ClaimRenewer keeps a task's claim alive while a hooked session works on it.
// It is the task service (tenant scoped); the session binding is the proof
// that someone is working, so no actor check applies.
type ClaimRenewer interface {
	// RenewClaimFromSession extends the active claim of the task (hex id);
	// it never creates a claim and throttles its own writes.
	RenewClaimFromSession(ctx context.Context, taskID string) (bool, error)
}

// ClaimReleaser frees the tasks of a session that ended. It is the task service.
type ClaimReleaser interface {
	// ReleaseEnded may be called again for the same end.
	ReleaseEnded(ctx context.Context, e *taskmodel.EndedHolder) error
}

// ActivityNotifier is told after an event of a task-bound session is stored,
// so open pages can refresh the task's agent cards at once (SSE push). It is
// fire-and-forget: implementations must not block or fail the ingest.
type ActivityNotifier interface {
	AgentActivity(tenantID, taskID string)
}

// IngestInput is one hook call.
type IngestInput struct {
	// Payload is the decoded hook body; it is stored whole.
	Payload map[string]any
	// Machine is the X-Machine label, already trimmed.
	Machine string
}

// IngestResult tells the caller what happened to the event.
type IngestResult struct {
	// TaskKey is set when the event was linked to a task.
	TaskKey string
	// Dropped: nothing was stored. The event is the end of a session that was heard
	// of since; whoever sent it looks again.
	Dropped bool
}

// Service ingests hook events.
type Service interface {
	Ingest(ctx context.Context, in *IngestInput) (*IngestResult, error)
}

// LivenessReader answers "is an agent working on this task". It is split
// from Service so list pages, the task page and MCP depend on the read side
// only, and so ingest fakes need not implement it.
type LivenessReader interface {
	// LivenessFor returns the liveness of every given task that has at
	// least one bound session; the others are absent from the map. One
	// query serves a whole list page. Tenant-scoped, read-only.
	LivenessFor(ctx context.Context, taskIDs []bson.ObjectID) (model.LivenessMap, error)
}

// ActivityReader feeds the Agent tab of the task page.
type ActivityReader interface {
	// FeedFor returns the latest events of the task as one-line summaries,
	// the last prompt and the event times of the heartbeat window. Read-only.
	FeedFor(ctx context.Context, taskID bson.ObjectID) (model.Feed, error)
}

// Reader is the whole read side: liveness for lists and the event feed for
// one task. The hub passes it to the pages and MCP.
type Reader interface {
	LivenessReader
	ActivityReader
}
