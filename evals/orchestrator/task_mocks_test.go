//go:build orchestratoreval || realmodel

package orchestrator_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	svcmocks "iamhero.dev/internal/task/service/mocks"
	"iamhero.dev/pkg/utc"
)

const a = mock.Anything

// taskReads are the reads of the task storage, with those that the service asks for apart.
type taskReads struct {
	*taskmocks.Storage
	*taskmocks.WaitReader
	*svcmocks.StandingReader
}

// commentReads are those of the comments.
type commentReads struct {
	*taskmocks.CommentStorage
	*taskmocks.ReviewVerdicts
	*svcmocks.DecisionReader
}

// all are the tasks as they are now that pass, the newest first as the storage lists them.
func (s *scene) all(pass func(*taskmodel.Task) bool) []*taskmodel.Task {
	var out []*taskmodel.Task
	for _, k := range slices.Backward(s.tasks) {
		if t := k.now(); pass(t) {
			out = append(out, t)
		}
	}
	return out
}

func every(*taskmodel.Task) bool { return true }

func among(ids []bson.ObjectID) func(*taskmodel.Task) bool {
	return func(t *taskmodel.Task) bool { return slices.Contains(ids, t.ID) }
}

func (s *scene) taskStorage(t *testing.T) taskReads {
	m := taskReads{taskmocks.NewStorage(t), taskmocks.NewWaitReader(t), svcmocks.NewStandingReader(t)}
	e := m.Storage.EXPECT()
	for _, k := range s.tasks {
		read := func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return k.now(), nil }
		e.FindByID(a, k.id).RunAndReturn(read).Maybe()
		e.FindByKey(a, mock.MatchedBy(func(key string) bool { return strings.EqualFold(key, k.key) })).
			RunAndReturn(func(context.Context, string) (*taskmodel.Task, error) { return k.now(), nil }).Maybe()
		e.Update(a, mock.MatchedBy(func(n *taskmodel.Task) bool { return n.ID == k.id })).
			RunAndReturn(func(_ context.Context, n *taskmodel.Task) error {
				k.change(func(t *taskmodel.Task) { *t = *n })
				return nil
			}).Maybe()
	}
	e.FindByID(a, a).Return(nil, task.ErrTaskNotFound).Maybe()
	e.FindByKey(a, a).Return(nil, task.ErrTaskNotFound).Maybe()
	e.FindByProjectID(a, a).RunAndReturn(func(context.Context, bson.ObjectID) ([]*taskmodel.Task, error) { return s.all(every), nil }).Maybe()
	e.FindWorkingSet(a, a).RunAndReturn(func(context.Context, time.Time) ([]*taskmodel.Task, error) { return s.all(every), nil }).Maybe()
	e.FindByParentID(a, a).Return(nil, nil).Maybe()
	e.CountSubtasks(a, a).Return(nil, nil).Maybe()
	e.CountProjectSteps(a, a).Return(nil, nil).Maybe()
	m.StandingReader.EXPECT().FindStandingFields(a, a).RunAndReturn(func(_ context.Context, ids []bson.ObjectID) ([]*taskmodel.Task, error) {
		return s.all(among(ids)), nil
	}).Maybe()
	m.WaitReader.EXPECT().FindWaitFields(a, a, a).RunAndReturn(func(_ context.Context, reviewed, others []bson.ObjectID) ([]*taskmodel.Task, error) {
		return s.all(among(slices.Concat(reviewed, others))), nil
	}).Maybe()
	m.WaitReader.EXPECT().FindTaskStates(a, a, a).RunAndReturn(func(_ context.Context, keys []string, ids []bson.ObjectID) ([]*taskmodel.Task, error) {
		return s.all(func(t *taskmodel.Task) bool { return slices.Contains(keys, t.Key) || slices.Contains(ids, t.ID) }), nil
	}).Maybe()
	otherwise[task.Storage](&m.Storage.Mock)
	return m
}

// commentStorage answers with the comments of the seeded tasks and adds to them what a run writes.
func (s *scene) commentStorage(t *testing.T) commentReads {
	m := commentReads{taskmocks.NewCommentStorage(t), taskmocks.NewReviewVerdicts(t), svcmocks.NewDecisionReader(t)}
	e := m.CommentStorage.EXPECT()
	for _, k := range s.tasks {
		e.FindByTaskID(a, k.id).RunAndReturn(func(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) { return k.said(), nil }).Maybe()
		e.Create(a, mock.MatchedBy(func(c *taskmodel.Comment) bool { return c.TaskID == k.id })).
			RunAndReturn(func(_ context.Context, c *taskmodel.Comment) error {
				if c.ID.IsZero() {
					c.ID = bson.NewObjectID()
				}
				if c.CreatedAt.IsZero() {
					c.CreatedAt = utc.Now()
				}
				k.say(c)
				return nil
			}).Maybe()
	}
	e.CountNotByUserSince(a, a, a).Return(0, nil).Maybe()
	m.ReviewVerdicts.EXPECT().FindReviewVerdicts(a, a).Return(nil, nil).Maybe() // no scene has a verdict
	m.DecisionReader.EXPECT().FindDecisions(a, a).RunAndReturn(func(_ context.Context, ids []bson.ObjectID) ([]*taskmodel.Comment, error) {
		var out []*taskmodel.Comment
		for _, k := range s.tasks {
			if slices.Contains(ids, k.id) {
				out = append(out, slices.DeleteFunc(k.said(), func(c *taskmodel.Comment) bool { return c.Type != taskmodel.CommentDecision })...)
			}
		}
		return out, nil
	}).Maybe()
	otherwise[task.CommentStorage](&m.CommentStorage.Mock)
	return m
}

// handoffStorage puts what a run hands out on the seeded task, under the conditions of the
// real storage, except those for settling a text, which no scene has.
func (s *scene) handoffStorage(t *testing.T) *taskmocks.HandoffStorage {
	m := taskmocks.NewHandoffStorage(t)
	e := m.EXPECT()
	for _, k := range s.tasks {
		e.FindByID(a, k.id).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return k.now(), nil }).Maybe()
		e.SetAssignment(a, mock.MatchedBy(func(t *taskmodel.Task) bool { return t.ID == k.id }), a, a, a).
			RunAndReturn(func(_ context.Context, _ *taskmodel.Task, as *taskmodel.Assignment, when *task.AssignWhen, now time.Time) (ok bool, _ error) {
				k.change(func(t *taskmodel.Task) {
					if ok = !taskmodel.IsClosed(t.Status) && !t.Claim.ActiveAt(now) && !t.Assignment.ActiveAt(now) && allows(when, t, as.SessionID, now); ok {
						t.Assignment = as
					}
				})
				return ok, nil
			}).Maybe()
		e.ClearAssignment(a, k.id, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, as *taskmodel.Assignment) (bool, error) {
			return k.unassigned(as.ID), nil
		}).Maybe()
		e.RefuseAssignment(a, k.id, a, a).RunAndReturn(func(_ context.Context, _, id bson.ObjectID, at time.Time) (bool, error) {
			had := k.now().Assignment
			ok := k.unassigned(id)
			if ok {
				k.change(func(t *taskmodel.Task) {
					t.Refusals = append(slices.Clone(t.Refusals), taskmodel.Refusal{SessionID: had.SessionID, At: at, AssignedAt: had.AssignedAt})
				})
			}
			return ok, nil
		}).Maybe()
		e.SetReviewHold(a, k.id, a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, r *taskmodel.ReviewHold, _ *taskmodel.VerdictCommit, now time.Time) (ok bool, _ error) {
			k.change(func(t *taskmodel.Task) {
				if ok = !t.ReviewHold.ActiveAt(now); ok { // no scene has a verdict to compare
					t.ReviewHold = r
				}
			})
			return ok, nil
		}).Maybe()
	}
	e.FindInFlight(a, a, a, a).RunAndReturn(func(context.Context, *bson.ObjectID, time.Time, int) ([]*taskmodel.Task, error) {
		return s.all(func(t *taskmodel.Task) bool { return t.Assignment != nil || t.ReviewHold != nil }), nil
	}).Maybe()
	e.FindClaimed(a, a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, time.Time, int) ([]*taskmodel.Task, error) {
		return s.all(func(t *taskmodel.Task) bool { return t.Claim.ActiveAt(utc.Now()) }), nil
	}).Maybe()
	otherwise[task.HandoffStorage](&m.Mock)
	return m
}

func (k *seeded) unassigned(id bson.ObjectID) (ok bool) {
	k.change(func(t *taskmodel.Task) {
		if ok = t.Assignment != nil && t.Assignment.ID == id; ok {
			t.Assignment = nil
		}
	})
	return ok
}

// allows: the task is still as the caller read it, and the session did not refuse it since.
func allows(when *task.AssignWhen, t *taskmodel.Task, session string, now time.Time) bool {
	if when == nil {
		return true
	}
	refused := slices.ContainsFunc(t.Refusals, func(r taskmodel.Refusal) bool {
		return r.SessionID == session && r.At.After(when.NotRefusedSince)
	})
	return t.Status == when.Status && !t.ReviewHold.ActiveAt(now) && !refused && (when.UpdatedAt == nil || t.UpdatedAt.Equal(*when.UpdatedAt))
}
