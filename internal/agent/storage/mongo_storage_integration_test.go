//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// AgentStorageSuite runs integration tests for agent action MongoStorage
// against a real MongoDB instance managed via dockertest.
type AgentStorageSuite struct {
	suite.Suite
	mongoContainer *dockermongo.Container
	ses            *mg.Session
	storage        *storage.MongoStorage
}

func (s *AgentStorageSuite) SetupSuite() {
	container, err := dockermongo.Start()
	s.Require().NoError(err)
	s.mongoContainer = container

	ses := mg.NewSessionBuilder(container.URI, "test_agent")
	err = ses.Connect(context.Background())
	s.Require().NoError(err)
	s.ses = ses

	s.storage = storage.NewMongoStorage(ses, zap.NewNop())
	err = s.storage.EnsureIndexes(context.Background())
	s.Require().NoError(err)
}

func (s *AgentStorageSuite) TearDownSuite() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if s.ses != nil {
		_ = s.ses.Client().Disconnect(ctx)
	}
	if s.mongoContainer != nil {
		_ = s.mongoContainer.Stop()
	}
}

func (s *AgentStorageSuite) TearDownTest() {
	_, err := s.ses.Collection("agent_actions").DeleteMany(context.Background(), bson.D{})
	s.NoError(err)
}

func TestAgentStorageSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	suite.Run(t, new(AgentStorageSuite))
}

func tenantCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

func (s *AgentStorageSuite) newAction(tid string) *model.AgentAction {
	return &model.AgentAction{
		TenantID:    tid,
		ProjectID:   bson.NewObjectID(),
		ActionType:  model.ActionSuggestion,
		AgentName:   "thinker",
		StartedAt:   utc.Now(),
		Status:      model.StatusRunning,
		TriggerType: "user",
		TriggerID:   "req-123",
	}
}

func (s *AgentStorageSuite) TestCreateAndFindByID() {
	ctx := tenantCtx("agent-create")
	action := s.newAction("agent-create")

	s.NoError(s.storage.Create(ctx, action))
	s.False(action.ID.IsZero())
	s.False(action.CreatedAt.IsZero())

	found, err := s.storage.FindByID(ctx, action.ID)
	s.NoError(err)
	s.Equal(model.ActionSuggestion, found.ActionType)
	s.Equal("thinker", found.AgentName)
	s.Equal(model.StatusRunning, found.Status)
}

func (s *AgentStorageSuite) TestFindByProject() {
	ctx := tenantCtx("agent-project")
	projectID := bson.NewObjectID()

	for i := 0; i < 3; i++ {
		a := s.newAction("agent-project")
		a.ProjectID = projectID
		s.Require().NoError(s.storage.Create(ctx, a))
	}

	// Different project — should not appear.
	other := s.newAction("agent-project")
	s.Require().NoError(s.storage.Create(ctx, other))

	found, err := s.storage.FindByProject(ctx, projectID)
	s.NoError(err)
	s.Len(found, 3)
}

func (s *AgentStorageSuite) TestUpdateStatus() {
	ctx := tenantCtx("agent-status")
	action := s.newAction("agent-status")
	s.Require().NoError(s.storage.Create(ctx, action))

	now := utc.Now()
	action.Status = model.StatusSuccess
	action.CompletedAt = &now
	action.Summary = "analyzed 42 files"
	s.NoError(s.storage.UpdateStatus(ctx, action))

	found, err := s.storage.FindByID(ctx, action.ID)
	s.NoError(err)
	s.Equal(model.StatusSuccess, found.Status)
	s.NotNil(found.CompletedAt)
	s.Equal("analyzed 42 files", found.Summary)
}

func (s *AgentStorageSuite) TestUpdateDecision() {
	ctx := tenantCtx("agent-decision")
	action := s.newAction("agent-decision")
	s.Require().NoError(s.storage.Create(ctx, action))

	now := utc.Now()
	action.UserDecision = model.DecisionApproved
	action.DecisionAt = &now
	s.NoError(s.storage.UpdateDecision(ctx, action))

	found, err := s.storage.FindByID(ctx, action.ID)
	s.NoError(err)
	s.Equal(model.DecisionApproved, found.UserDecision)
	s.NotNil(found.DecisionAt)
}

func (s *AgentStorageSuite) TestTenantIsolation() {
	ctxA := tenantCtx("agent-iso-a")
	ctxB := tenantCtx("agent-iso-b")

	action := s.newAction("agent-iso-a")
	s.Require().NoError(s.storage.Create(ctxA, action))

	_, err := s.storage.FindByID(ctxB, action.ID)
	s.ErrorIs(err, agent.ErrActionNotFound)
}
