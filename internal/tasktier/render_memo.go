package tasktier

import (
	"context"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type renderMemoKey struct{}

// WithRenderMemo has the tier service remember each project's repo and resolved
// set for the rest of one page render (RenderMemo), so a page asks the database
// once per project instead of once per lookup: a list asks for tiers, then for
// tier names, and each asks for the repo again. It also lets Service.Prime load
// many projects in one batch.
func WithRenderMemo(ctx context.Context) context.Context {
	if RenderMemoOf(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, renderMemoKey{}, &RenderMemo{
		repos:  map[bson.ObjectID]string{},
		active: map[bson.ObjectID]Active{},
		rows:   map[bson.ObjectID]*ProjectRow{},
		reads:  map[bson.ObjectID]*RepoRead{},
	})
}

// RenderMemo holds what one list render already resolved per project. The
// methods are safe on a nil memo (they find nothing and store nothing), so
// callers need no branch for contexts without one. A mutex because a page
// may resolve from several goroutines.
type RenderMemo struct {
	mu     sync.Mutex
	repos  map[bson.ObjectID]string
	active map[bson.ObjectID]Active
	rows   map[bson.ObjectID]*ProjectRow
	reads  map[bson.ObjectID]*RepoRead
	user   Set
}

// RenderMemoOf is the memo of ctx, or nil when ctx has none.
func RenderMemoOf(ctx context.Context) *RenderMemo {
	m, _ := ctx.Value(renderMemoKey{}).(*RenderMemo)
	return m
}

// Repo is the remembered repo of a project ("" = it has none).
func (m *RenderMemo) Repo(projectID bson.ObjectID) (string, bool) {
	if m == nil {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.repos[projectID]
	return r, ok
}

// SetRepo remembers the repo of a project.
func (m *RenderMemo) SetRepo(projectID bson.ObjectID, repo string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.repos[projectID] = repo
}

// Active is the remembered set in force for a project.
func (m *RenderMemo) Active(projectID bson.ObjectID) (Active, bool) {
	if m == nil {
		return Active{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.active[projectID]
	return a, ok
}

// SetActive remembers the set in force for a project. The value is shared
// by the readers of this render and must not be changed by them.
func (m *RenderMemo) SetActive(projectID bson.ObjectID, a *Active) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active[projectID] = *a
}
