package handlers_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/epicqa"
	qamocks "iamhero.dev/internal/epicqa/mocks"
	qamodel "iamhero.dev/internal/epicqa/model"
	qa "iamhero.dev/internal/epicqa/service"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// qaBook holds the rounds of alice behind a mock of their storage. That a round
// ends once and is read back whole is tested in the storage.
type qaBook struct {
	*qamocks.Storage
	t      *testing.T
	mu     sync.Mutex
	rounds []*qamodel.Round // the oldest first
}

func newQABook(t *testing.T, epicID bson.ObjectID) *qaBook {
	t.Helper()
	b := &qaBook{Storage: qamocks.NewStorage(t), t: t}
	e, ctx := b.EXPECT(), inTenant("alice")
	e.Add(ctx, mock.MatchedBy(func(r *qamodel.Round) bool { return r.TenantID == "alice" && r.EpicID == epicID })).
		RunAndReturn(func(_ context.Context, r *qamodel.Round) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.rounds = append(b.rounds, b.copy(r))
			return nil
		}).Maybe()
	walked := mock.MatchedBy(func(runID bson.ObjectID) bool {
		_, err := b.newest(func(r *qamodel.Round) bool { return r.RunID == runID })
		return err == nil
	})
	stored := mock.MatchedBy(func(id bson.ObjectID) bool {
		_, err := b.newest(func(r *qamodel.Round) bool { return r.ID == id })
		return err == nil
	})
	// Nothing files in these tests, so no record waits. The gate itself is tested in epicqa.
	e.Unsettled(ctx, epicID).Return(nil, nil).Maybe()
	e.Latest(ctx, epicID, mock.Anything).RunAndReturn(func(_ context.Context, _ bson.ObjectID, checked bool) (*qamodel.Round, error) {
		return b.newest(func(r *qamodel.Round) bool { return !checked || r.Checked() })
	}).Maybe()
	e.ByRun(ctx, walked).RunAndReturn(func(_ context.Context, runID bson.ObjectID) (*qamodel.Round, error) {
		return b.newest(func(r *qamodel.Round) bool { return r.RunID == runID })
	}).Maybe()
	e.End(ctx, stored, mock.Anything, mock.Anything).RunAndReturn(b.end).Maybe()
	return b
}

func (b *qaBook) copy(r *qamodel.Round) *qamodel.Round {
	raw, err := bson.Marshal(r)
	assert.NoError(b.t, err)
	out := &qamodel.Round{}
	assert.NoError(b.t, bson.Unmarshal(raw, out))
	return out
}

func (b *qaBook) newest(match func(*qamodel.Round) bool) (*qamodel.Round, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range slices.Backward(b.rounds) {
		if match(r) {
			return b.copy(r), nil
		}
	}
	return nil, epicqa.ErrNotFound
}

func (b *qaBook) end(_ context.Context, id bson.ObjectID, e *qamodel.End, at time.Time) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.rounds, func(r *qamodel.Round) bool { return r.ID == id && r.State == qamodel.StateWalking })
	if i < 0 {
		return false, nil
	}
	r := b.rounds[i]
	r.State, r.Reason, r.Posted, r.Built, r.Walked, r.Findings, r.Rechecks, r.EndedAt = e.State, e.Reason, e.Posted, e.Built, e.Walked, e.Findings, e.Rechecks, &at
	return true, nil
}

// qaEpics are the reads of the epic, its subtasks and its comments, as they are now.
func qaEpics(t *testing.T, epic *taskmodel.Task, subs []*taskmodel.Task, comments []*taskmodel.Comment) qa.Epics {
	t.Helper()
	tasks, notes := taskmocks.NewStorage(t), taskmocks.NewCommentStorage(t)
	tasks.EXPECT().FindByID(inTenant("alice"), epic.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		cp := *epic
		return &cp, nil
	}).Maybe()
	tasks.EXPECT().FindByParentID(inTenant("alice"), epic.ID).Return(subs, nil).Maybe()
	notes.EXPECT().FindByTaskID(inTenant("alice"), epic.ID).Return(comments, nil).Maybe()
	return qa.Epics{Tasks: tasks, Comments: notes}
}

// qaMerged are the merges of the epic's tasks, what landed holds at the read.
func qaMerged(t *testing.T, epicID bson.ObjectID, landed func() []deliverymodel.Delivery) *deliverymocks.Storage {
	t.Helper()
	m := deliverymocks.NewStorage(t)
	m.EXPECT().ByTasks(inTenant("alice"), mock.MatchedBy(func(ids []bson.ObjectID) bool { return slices.Contains(ids, epicID) })).
		RunAndReturn(func(context.Context, []bson.ObjectID) ([]deliverymodel.Delivery, error) { return landed(), nil }).Maybe()
	return m
}
