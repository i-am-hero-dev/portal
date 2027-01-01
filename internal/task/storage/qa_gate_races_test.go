//go:build integration

package storage_test

import (
	"context"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	auditmodel "iamhero.dev/internal/audit/model"
	eventmocks "iamhero.dev/internal/event/mocks"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
)

// between is the real storage, where another writer acts after the first read: the reader
// holds a revision that is no longer the task's when it saves.
func (s *TaskStorageSuite) between(other func()) task.Storage {
	m := mocks.NewStorage(s.T())
	acted := false
	m.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
		t, err := s.store.FindByID(ctx, id)
		if !acted {
			acted = true
			other()
		}
		return t, err
	})
	m.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(s.store.Update).Maybe()
	return m
}

func (s *TaskStorageSuite) TestQAGate_ARoundDuringAnother() {
	ctx := tenantCtx(gateTenant)
	for name, c := range map[string]struct {
		status string
		same   bool
		moves  int
	}{
		"the same round, done": {model.StatusDone, true, 1},
		"another round, done":  {model.StatusDone, false, 1},
		"the same round, open": {model.StatusTodo, true, 0},
		"another round, open":  {model.StatusTodo, false, 0},
	} {
		epic, round := s.epic(ctx, c.status, nil), bson.NewObjectID()
		second, rounds := bson.NewObjectID(), 2
		if c.same {
			second, rounds = round, 1
		}
		want := []model.QAMark{{Round: second}}
		if !c.same {
			want = append(want, model.QAMark{Round: round})
		}
		svc := s.gate(c.moves)
		_, err := s.gateOn(s.between(func() {
			_, err := svc.MarkQARound(ctx, epic.ID, second, always)
			s.Require().NoError(err)
		}), 0).MarkQARound(ctx, epic.ID, round, always)
		s.Require().NoError(err, name)
		got := s.gateRead(ctx, epic.ID)
		s.Equal(want, got.QAMarks, name)
		s.Equal(epic.Rev+int64(rounds), got.Rev, name)
		s.Len(got.StatusHistory, c.moves, name)
	}
}

func (s *TaskStorageSuite) TestQAGate_ACloseDuringTheMark() {
	ctx := tenantCtx(gateTenant)
	parent := s.epic(ctx, model.StatusTodo, nil)
	epic := s.epic(ctx, model.StatusTodo, &parent.ID)
	store := s.between(func() {
		s.Require().NoError(s.saveDone(ctx, s.gateRead(ctx, epic.ID)))
		s.Require().NoError(s.saveDone(ctx, s.gateRead(ctx, parent.ID)))
	})

	// The parent and the epic are each announced once.
	round := bson.NewObjectID()
	_, err := s.gateOn(store, 2).MarkQARound(ctx, epic.ID, round, always)
	s.Require().NoError(err)
	got := s.gateRead(ctx, epic.ID)
	s.Equal(model.StatusInProgress, got.Status)
	s.Equal([]model.QAMark{{Round: round}}, got.QAMarks)
	s.Equal(epic.Rev+2, got.Rev, "the close and the mark")
	over := s.gateRead(ctx, parent.ID)
	s.Equal(model.StatusInProgress, over.Status)
	s.Equal(parent.Rev+2, over.Rev, "its close and one reopen")
	s.Require().Len(over.StatusHistory, 1)
	s.Equal(model.StatusDone, over.StatusHistory[0].From)
}

func (s *TaskStorageSuite) TestQAGate_ALostAnswerMarksOnce() {
	ctx := tenantCtx(gateTenant)
	epic, round := s.epic(ctx, model.StatusDone, nil), bson.NewObjectID()
	db := faults.NewMongo(s.T(), dockermongo.SharedURI(s.T()), s.ses.Collection("tasks").Database().Name())
	db.LoseAnswer("tasks", 1)
	svc := s.gateOn(storage.NewMongoStorage(db.Session(), zap.NewNop()), 1)

	after, err := svc.MarkQARound(ctx, epic.ID, round, always)
	s.Require().NoError(err)
	s.Equal([]model.QAMark{{Round: round}}, after.QAMarks)
	_, err = svc.MarkQARound(ctx, epic.ID, round, always)
	s.Require().NoError(err)
	got := s.gateRead(ctx, epic.ID)
	s.Equal([]model.QAMark{{Round: round}}, got.QAMarks)
	s.Len(got.StatusHistory, 1)
	s.Equal(epic.Rev+1, got.Rev)
}

func (s *TaskStorageSuite) TestQAGate_TheMoveIsByTheSystem() {
	ctx := tenantCtx(gateTenant)
	epic := s.epic(ctx, model.StatusDone, nil)
	pub, audit := eventmocks.NewPublisher(s.T()), auditmocks.NewService(s.T())
	projects := projectmocks.NewStorage(s.T())
	projects.EXPECT().FindByID(mock.Anything, mock.Anything).Return(&projectmodel.Project{}, nil)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Once()
	var entries []*auditmodel.Audit
	audit.EXPECT().Insert(mock.Anything, mock.Anything).Run(func(_ context.Context, a *auditmodel.Audit) {
		entries = append(entries, a)
	}).Once()
	svc, err := service.New(service.Config{Storage: s.store, ProjectStorage: projects, Publisher: pub,
		AuditService: audit, Logger: zap.NewNop()})
	s.Require().NoError(err)

	after, err := svc.MarkQARound(ctx, epic.ID, bson.NewObjectID(), always)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)
	s.Equal("system", entries[0].UserID)
	s.Equal(model.StatusDone, entries[0].From)
	s.Equal(model.StatusInProgress, entries[0].To)
	s.Equal(epic.ID.Hex(), entries[0].ObjectID)
	s.Require().Len(after.StatusHistory, 1)
	s.Equal("system", after.StatusHistory[0].ChangedBy)
}
