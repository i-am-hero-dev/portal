package agentevent

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// MaxProjectSessions caps the sessions list of a project page.
const MaxProjectSessions = 50

// ProjectSessionStorage reads and links the routed events of a project by
// session. Tenant-scoped by ctx.
type ProjectSessionStorage interface {
	// ProjectSessions groups the project's events since `since` by session,
	// newest session first, at most limit.
	ProjectSessions(ctx context.Context, projectID bson.ObjectID, since time.Time, limit int) ([]model.ProjectSession, error)
}

// ProjectSessions is the project page's "agent sessions" panel: which
// sessions worked in the project's repos. Read-only on purpose: one session
// works on several tasks, and claim_task already splits its events per task,
// so there is no "attach the whole session to a task" (removed 2026-11-26).
type ProjectSessions interface {
	ListProjectSessions(ctx context.Context, projectID string) ([]model.ProjectSession, error)
}
