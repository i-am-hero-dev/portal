package handlers_test

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/stretchr/testify/assert"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

func (m *memRuns) expectLists(s *mocks.RunStorage) {
	e := s.EXPECT()
	e.ListByTask(anything, anything, anything).RunAndReturn(m.listByTask).Maybe()
	e.LiveByRunner(anything, anything).RunAndReturn(m.liveByRunner).Maybe()
	e.Waiting(anything).RunAndReturn(m.waiting).Maybe()
	e.OpenedByHand(anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, taskID bson.ObjectID, session string) (bool, error) {
			return len(m.which(func(r *model.Run) bool {
				return r.TenantID == tenantID && r.TaskID == taskID && r.ResumeSession == session && r.OpenedByHand
			})) > 0, nil
		}).Maybe()
	e.Push(anything, anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, id bson.ObjectID, field, value string) error {
			m.editList(tenantID, id, field, func(l []string) ([]string, bool) { return append(l, value), true }, nil)
			return nil
		}).Maybe()
	e.PushCapped(anything, anything, anything, anything, anything, anything).RunAndReturn(
		func(ctx context.Context, tenantID string, id bson.ObjectID, field, value string, limit int) (bool, error) {
			return m.editList(tenantID, id, field, func(l []string) ([]string, bool) { return append(l, value), len(l) < limit }, fenced(ctx)), nil
		}).Maybe()
	e.Pull(anything, anything, anything, anything, anything).RunAndReturn(
		func(ctx context.Context, tenantID string, id bson.ObjectID, field, value string) error {
			m.editList(tenantID, id, field, func(l []string) ([]string, bool) {
				return slices.DeleteFunc(l, func(s string) bool { return s == value }), true
			}, fenced(ctx))
			return nil
		}).Maybe()
	e.ReplaceInList(anything, anything, anything, anything, anything, anything).RunAndReturn(
		func(ctx context.Context, tenantID string, id bson.ObjectID, field, old, replacement string) error {
			m.editList(tenantID, id, field, func(l []string) ([]string, bool) {
				i := slices.Index(l, old)
				if i >= 0 {
					l[i] = replacement
				}
				return l, i >= 0
			}, fenced(ctx))
			return nil
		}).Maybe()
}

// fenced holds a write of a list to the lease of the caller, as the storage does.
func fenced(ctx context.Context) func(*model.Run) bool {
	return func(r *model.Run) bool { return writable(ctx, r) }
}

// editList changes a list field of the run, when held (nil: none) and edit say so.
func (m *memRuns) editList(tenantID string, id bson.ObjectID, field string, edit func([]string) ([]string, bool), held func(*model.Run) bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(tenantID, id)
	if r == nil || held != nil && !held(r) {
		return false
	}
	raw, err := bson.Marshal(m.copyRun(r))
	if err != nil {
		m.t.Error(err)
		return false
	}
	var list []string
	if v := bson.Raw(raw).Lookup(field); v.Type == bson.TypeArray {
		if err = v.Unmarshal(&list); err != nil {
			m.t.Error(err)
			return false
		}
	}
	next, ok := edit(list)
	if ok {
		m.apply(r, bson.D{{Key: field, Value: next}})
	}
	return ok
}

// expectNoHistory: no run of these tests ended a review of a commit or met a
// usage limit. A test that stores one fails here instead of being told "none".
func (m *memRuns) expectNoHistory(s *mocks.RunStorage) {
	e := s.EXPECT()
	e.EndedReviews(anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, taskID bson.ObjectID, _ string, _ int64) ([]*model.Run, error) {
			ended := m.which(func(r *model.Run) bool { return r.TaskID == taskID && r.CommitReview != nil && !r.Live })
			if !assert.Empty(m.t, ended, "the mock does not filter ended reviews") {
				return nil, errors.New("the mock does not filter ended reviews")
			}
			return nil, nil
		}).Maybe()
	e.LoginLimit(anything, anything, anything).RunAndReturn(
		func(context.Context, model.Login, time.Time) (*model.Run, error) {
			limited := m.which(func(r *model.Run) bool { return r.Limit != nil })
			if !assert.Empty(m.t, limited, "the mock does not look for limits") {
				return nil, errors.New("the mock does not look for limits")
			}
			return nil, nil
		}).Maybe()
}
