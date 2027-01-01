//go:build integration

package storage_test

import (
	"context"
	"errors"
	"sync"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	epicqamodel "iamhero.dev/internal/epicqa/model"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// raced is the real lookup; between runs after its first answer, before the close is written,
// or with skip after a later one: a direct close asks once more, before its first step.
// With lost set, every later answer is that error, as of a read that fails.
type raced struct {
	service.EpicGate
	between func()
	once    sync.Once
	skip    int
	asked   int
	lost    error
}

func (g *raced) Blockers(ctx context.Context, epic *model.Task) ([]model.QABlocker, error) {
	if g.asked++; g.asked > 1 && g.lost != nil {
		return nil, g.lost
	}
	out, err := g.EpicGate.Blockers(ctx, epic)
	if g.asked > g.skip {
		g.once.Do(g.between)
	}
	return out, err
}

// closer is the task service over MongoDB with the gate; announced are the event types.
func (s *TaskStorageSuite) closer(between func(), lost ...error) (svc *service.TaskService, announced *[]string) {
	s.T().Helper()
	return s.closerAfter(0, between, lost...)
}

func (s *TaskStorageSuite) closerAfter(skip int, between func(), lost ...error) (svc *service.TaskService, announced *[]string) {
	s.T().Helper()
	pub, audit, projects := eventmocks.NewPublisher(s.T()), auditmocks.NewService(s.T()), projectmocks.NewStorage(s.T())
	announced = new([]string)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, e *eventmodel.Event) error {
		*announced = append(*announced, e.EventType)
		return nil
	}).Maybe()
	audit.EXPECT().Insert(mock.Anything, mock.Anything).Return().Maybe()
	projects.EXPECT().FindByID(mock.Anything, mock.Anything).Return(&projectmodel.Project{}, nil).Maybe()
	gate := &raced{EpicGate: &epicqasvc.Gate{Records: epicqastore.New(s.ses), Tasks: s.store}, between: between, skip: skip, lost: errors.Join(lost...)}
	svc, err := service.New(service.Config{Storage: s.store, ProjectStorage: projects, Publisher: pub,
		AuditService: audit, Logger: zap.NewNop(), EpicGate: gate})
	s.Require().NoError(err)
	holds := taskmocks.NewHolds(s.T())
	holds.EXPECT().Holds(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, tasks []*model.Task) (map[bson.ObjectID]*task.Held, error) {
			out := map[bson.ObjectID]*task.Held{}
			for _, x := range tasks {
				if x.HeldBy != nil && x.CanBeHeld() {
					out[x.ID] = &task.Held{Reasons: []model.HeldReason{*x.HeldBy}}
				}
			}
			return out, nil
		}).Maybe()
	svc.SetHolds(holds)
	return svc, announced
}

// accept stores a round of the epic with one defect, filed as task or still pending.
func (s *TaskStorageSuite) accept(ctx context.Context, epic bson.ObjectID, defect *bson.ObjectID) bson.ObjectID {
	s.T().Helper()
	f := epicqamodel.Filing{Key: "lost-answer", Kind: epicqamodel.KindDefect, State: epicqamodel.FilingPending}
	if defect != nil {
		f.State, f.TaskID = epicqamodel.FilingFiled, defect
	}
	r := epicqamodel.Round{ID: bson.NewObjectID(), TenantID: gateTenant, EpicID: epic, Number: 1,
		RunID: bson.NewObjectID(), Filings: []epicqamodel.Filing{f}}
	_, err := s.ses.Collection("epic_qa_rounds").InsertOne(ctx, r)
	s.Require().NoError(err)
	return r.ID
}

// A defect's subtask that is opened again, or parked too, between the check and the write.
func (s *TaskStorageSuite) TestQAClose_ADefectThatOpensTakesTheCloseBack() {
	ctx := tenantCtx(gateTenant)
	for _, now := range []string{model.StatusInProgress, model.StatusSomeday} {
		epic := s.epic(ctx, model.StatusReview, nil)
		defect := s.epic(ctx, model.StatusDone, &epic.ID)
		s.accept(ctx, epic.ID, &defect.ID)
		svc, announced := s.closer(func() {
			t := s.gateRead(ctx, defect.ID)
			t.Status = now
			s.Require().NoError(s.store.Update(ctx, t))
		})
		done := model.StatusDone
		// A reopen after the check of the open subtasks is the same: that check is passed here.
		_, err := svc.Update(merger(ctx), epic.ID.Hex(), &task.UpdateInput{Status: &done, CloseWithOpenSubtasks: true})

		var found *task.QAFindingsError
		s.Require().ErrorAs(err, &found, now)
		s.Equal(model.StatusInProgress, s.gateRead(ctx, epic.ID).Status, now)
		s.NotContains(*announced, "task.completed", now)
	}
}

// A result with a defect is accepted while a close is between its check and its write.
func (s *TaskStorageSuite) TestQAClose_AnAcceptanceRefusesTheWrite() {
	ctx := tenantCtx(gateTenant)
	epic := s.epic(ctx, model.StatusReview, nil)
	var svc *service.TaskService
	svc, announced := s.closer(func() {
		_, err := svc.MarkQARound(ctx, epic.ID, s.accept(ctx, epic.ID, nil), always)
		s.Require().NoError(err)
	})
	done := model.StatusDone
	_, err := svc.Update(merger(ctx), epic.ID.Hex(), &task.UpdateInput{Status: &done})

	var found *task.QAFindingsError
	s.Require().ErrorAs(err, &found)
	stored := s.gateRead(ctx, epic.ID)
	s.Equal(model.StatusReview, stored.Status)
	s.Empty(stored.StatusHistory, "done was never written")
	s.NotContains(*announced, "task.completed")
}

// What an ordinary and a direct close cost with the lookup, for the 80 ms budget.
func (s *TaskStorageSuite) TestQAClose_WithinTheBudget() {
	ctx := tenantCtx(gateTenant)
	why := "shipped by hand, the review is not needed"
	for name, in := range map[string]task.UpdateInput{"normal": {}, "direct": {CloseDirect: true, Reason: &why}} {
		from := model.StatusReview
		if in.CloseDirect {
			from = model.StatusTodo // the most steps
		}
		epic := s.epic(ctx, from, nil)
		defect := s.epic(ctx, model.StatusDone, &epic.ID)
		s.accept(ctx, epic.ID, &defect.ID)
		svc, _ := s.closer(func() {})
		done := model.StatusDone
		if !in.CloseDirect {
			in.Status = &done
		}
		start := utc.Now()
		_, err := svc.Update(ctx, epic.ID.Hex(), &in)
		took := utc.Now().Sub(start)
		s.Require().NoError(err, name)
		s.T().Logf("%s close with the gate: %s", name, took)
	}
}

// merger is auto-merge: an automated closer.
func merger(ctx context.Context) context.Context {
	return actor.Set(ctx, actor.Actor{ID: "auto-merge", Type: actor.TypeSystem, Name: "auto-merge"})
}
