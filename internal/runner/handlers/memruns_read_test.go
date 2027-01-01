package handlers_test

import (
	"cmp"
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// which lists copies of the runs that match, in the order they were created.
func (m *memRuns) which(match func(*model.Run) bool) []*model.Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []*model.Run{}
	for _, r := range m.runs {
		if match(r) {
			out = append(out, m.copyRun(r))
		}
	}
	return out
}

func byCreation(a, b *model.Run) int {
	return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), slices.Compare(a.ID[:], b.ID[:]))
}

// ownedBy is mg.OwnerMatch: an older run without an owner is the tenant's own.
func ownedBy(r *model.Run, tenantID, ownerID string) bool {
	return r.OwnerID == ownerID || (tenantID == ownerID && r.OwnerID == "")
}

func (m *memRuns) expectReads(s *mocks.RunStorage) {
	e := s.EXPECT()
	e.Get(anything, anything, anything).RunAndReturn(m.get).Maybe()
	// A lease can leave runs out: the mock needs one expectation for each count.
	skip := []any{}
	for range 4 {
		e.OldestQueued(anything, anything, anything, anything, anything, anything, anything, anything, skip...).RunAndReturn(m.oldestQueued).Maybe()
		skip = append(skip, anything)
	}
}

func (m *memRuns) oldestQueued(_ context.Context, tenantID, ownerID string, runnerID bson.ObjectID, modes, pipelines []string, danger, orchestrates bool, skip ...bson.ObjectID) (*model.Run, error) {
	found := m.which(func(r *model.Run) bool {
		switch {
		case r.TenantID != tenantID || r.State != model.RunQueued || !ownedBy(r, tenantID, ownerID):
			return false
		case r.PinnedRunnerID != nil && *r.PinnedRunnerID != runnerID, slices.Contains(skip, r.ID):
			return false
		case len(modes) > 0 && !slices.Contains(modes, r.Mode), !danger && r.Danger, !orchestrates && r.Orchestrator != nil:
			return false
		}
		return takesCommit(pipelines, r.CommitReview) && takesPipeline(pipelines, r)
	})
	if len(found) == 0 {
		return nil, runner.ErrRunNotFound
	}
	return slices.MinFunc(found, byCreation), nil
}

// takesPipeline: an agent run needs a runner that has its pipeline.
func takesPipeline(pipelines []string, r *model.Run) bool {
	return r.Mode != model.ModeAuto || slices.Contains(pipelines, r.Pipeline) ||
		(r.Pipeline == "" && slices.Contains(pipelines, model.DefaultPipeline))
}

func takesCommit(pipelines []string, c *model.CommitReview) bool {
	switch {
	case c == nil:
		return true
	case !slices.Contains(pipelines, model.CodexCommits):
		return false
	}
	return (c.Brief == "" || slices.Contains(pipelines, model.CodexBriefs)) &&
		(c.Decision.IsZero() || slices.Contains(pipelines, model.CodexDecisions)) &&
		(c.Reading.IsZero() || slices.Contains(pipelines, model.CodexReadings))
}

func (m *memRuns) listByTask(ctx context.Context, taskID bson.ObjectID, limit int64) ([]*model.Run, error) {
	found := m.which(func(r *model.Run) bool {
		return r.TenantID == tenant.MustGet(ctx) && r.TaskID == taskID && r.Review == nil && r.CommitReview == nil && r.Orchestrator == nil
	})
	slices.SortFunc(found, func(a, b *model.Run) int { return byCreation(b, a) })
	return found[:min(len(found), int(limit))], nil
}

func (m *memRuns) liveByRunner(ctx context.Context, runnerID bson.ObjectID) ([]*model.Run, error) {
	return m.which(func(r *model.Run) bool {
		return r.TenantID == tenant.MustGet(ctx) && r.Live &&
			((r.RunnerID != nil && *r.RunnerID == runnerID) || (r.PinnedRunnerID != nil && *r.PinnedRunnerID == runnerID))
	}), nil
}

func (m *memRuns) waiting(ctx context.Context) ([]*model.Run, error) {
	tid := tenant.MustGet(ctx)
	found := m.which(func(r *model.Run) bool {
		return r.TenantID == tid && r.State == model.RunWaiting && ownedBy(r, tid, actor.OwnerOr(ctx, tid))
	})
	slices.SortFunc(found, func(a, b *model.Run) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
	return found, nil
}
