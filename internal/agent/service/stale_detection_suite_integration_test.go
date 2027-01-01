//go:build integration

package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	agentmocks "iamhero.dev/internal/agent/mocks"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/service"
	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	projectmocks "iamhero.dev/internal/project/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const day = 24 * time.Hour

// StaleDetectionSuite runs StaleDetectionServiceImpl with all its collaborators
// mocked; the stale queries are tested in task/storage.
type StaleDetectionSuite struct {
	suite.Suite
	tasks     *taskmocks.Storage
	actions   *agentmocks.Service
	publisher *eventmocks.Publisher
	events    []*eventmodel.Event
	svc       *service.StaleDetectionServiceImpl
}

func (s *StaleDetectionSuite) SetupTest() {
	s.tasks = taskmocks.NewStorage(s.T())
	s.actions = agentmocks.NewService(s.T())
	s.publisher = eventmocks.NewPublisher(s.T())
	s.events = nil
	s.svc = service.NewStaleDetectionService(service.StaleDetectionConfig{
		TaskStorage:    s.tasks,
		ProjectStorage: projectmocks.NewStorage(s.T()),
		ActionService:  s.actions,
		Publisher:      s.publisher,
		Logger:         zap.NewNop(),
	})
}

func TestStaleDetectionSuite(t *testing.T) {
	suite.Run(t, new(StaleDetectionSuite))
}

// --- Helpers ---

func tenantCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

// task is a task that last changed, and was last written, age ago.
func task(key, status string, age time.Duration) *taskmodel.Task {
	at := utc.Now().Add(-age)
	return &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Title: "Task " + key, Status: status, LastStatusChangeAt: &at, UpdatedAt: at}
}

// before matches a cutoff that lies the given number of days back.
func before(days int) any {
	return mock.MatchedBy(func(at time.Time) bool {
		return utc.Now().Add(-time.Duration(days)*day).Sub(at).Abs() < time.Minute
	})
}

// detects states one detection of the tenant: the three queries with their
// thresholds, what each finds, and the recorded action.
func (s *StaleDetectionSuite) detects(tid string, projectID bson.ObjectID, found ...*taskmodel.Task) {
	ctx := mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == tid })
	for status, days := range map[string]int{taskmodel.StatusTodo: 14, taskmodel.StatusInProgress: 7, taskmodel.StatusReview: 5} {
		var list []*taskmodel.Task
		for _, t := range found {
			if t.Status == status {
				list = append(list, t)
			}
		}
		s.tasks.EXPECT().FindStaleByStatus(ctx, projectID, status, before(days)).Return(list, nil).Once()
	}
	s.actions.EXPECT().StartAction(ctx, mock.MatchedBy(func(in *agent.StartInput) bool {
		return in.TenantID == tid && in.ProjectID == projectID.Hex() && in.ActionType == model.ActionStaleDetection
	})).Return(&model.AgentAction{ID: bson.NewObjectID()}, nil).Once()
	s.actions.EXPECT().CompleteAction(ctx, mock.Anything).Return(&model.AgentAction{}, nil).Once()
}

// marks states that the task is marked with that many days.
func (s *StaleDetectionSuite) marks(t *taskmodel.Task, days int) {
	s.tasks.EXPECT().MarkStale(mock.Anything, t.ID, before(0), days).Return(nil).Once()
}

// publishes states that one event goes out.
func (s *StaleDetectionSuite) publishes() {
	s.publisher.EXPECT().Publish(mock.Anything, mock.Anything).Run(func(_ context.Context, e *eventmodel.Event) {
		s.events = append(s.events, e)
	}).Return(nil).Once()
}
