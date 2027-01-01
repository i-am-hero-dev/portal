package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

// createdRuns keeps what the run storage is given to create. A call of another
// method of the mock fails the test, which would show a rule that grew.
type createdRuns struct {
	store   *mocks.RunStorage
	created []*model.Run
}

func newCreatedRuns(t *testing.T) *createdRuns {
	t.Helper()
	s := &createdRuns{store: mocks.NewRunStorage(t)}
	s.store.EXPECT().Create(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *model.Run) error {
		r.ID = bson.NewObjectID()
		s.created = append(s.created, r)
		return nil
	}).Maybe()
	return s
}

// hasRun is a run storage that has one run.
func hasRun(t *testing.T, r *model.Run) *mocks.RunStorage {
	t.Helper()
	m := mocks.NewRunStorage(t)
	m.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).Return(r, nil).Maybe()
	return m
}

// runDesk keeps one run behind a mock of the run storage.
type runDesk struct {
	store  *mocks.RunStorage
	run    *model.Run
	create error
	set    bson.D
	limit  *model.Run // what found the login at its usage limit
	asked  model.Login
}

func newRunDesk(t *testing.T) *runDesk {
	t.Helper()
	s := &runDesk{store: mocks.NewRunStorage(t)}
	e := s.store.EXPECT()
	e.LoginLimit(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, l model.Login, _ time.Time) (*model.Run, error) {
		s.asked = l
		return s.limit, nil
	}).Maybe()
	e.Get(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(context.Context, string, bson.ObjectID) (*model.Run, error) {
		if s.run == nil {
			return nil, runner.ErrRunNotFound
		}
		return s.run, nil
	}).Maybe()
	e.Create(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *model.Run) error {
		if s.create == nil {
			s.run = r
		}
		return s.create
	}).Maybe()
	e.SetIfQueued(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(context.Context, string, bson.ObjectID, bson.D) (bool, error) {
		if s.run == nil || s.run.State != model.RunQueued {
			return false, nil
		}
		s.run.State = model.RunCancelled
		return true, nil
	}).Maybe()
	e.SetIfLive(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ bson.ObjectID, set bson.D) (bool, error) {
		s.set = set
		return true, nil
	}).Maybe()
	return s
}
