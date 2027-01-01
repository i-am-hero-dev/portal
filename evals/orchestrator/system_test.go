//go:build orchestratoreval || realmodel

package orchestrator_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	agentmocks "iamhero.dev/internal/agentevent/mocks"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	auditmocks "iamhero.dev/internal/audit/mocks"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/gtd"
	gtdmocks "iamhero.dev/internal/gtd/mocks"
	"iamhero.dev/internal/mcpserver"
	orchsvc "iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/project"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	projectsvc "iamhero.dev/internal/project/service"
	"iamhero.dev/internal/runner"
	taskmocks "iamhero.dev/internal/task/mocks"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

const workKey = "WORK"

// fixture is the MCP server with the services that a decision of a run depends on: tasks,
// comments, hand-offs, projects, views and the orchestrator. Their storage and the other
// parts of the server are mocks that answer with the scene.
type fixture struct {
	*scene
	app    *fiber.App
	srv    *mcpserver.Server
	svc    *orchsvc.Service
	owner  context.Context
	run    *apitokenmodel.Token // the key of the orchestrator's run
	caller *apitokenmodel.Token // the key of the calls, nil for one without limits
	skip   time.Duration        // the clock of the orchestrator is ahead by it

	mu      sync.Mutex
	starts  []*runner.OrchestratorStart
	told    []string // session and text of each message
	reviews []*runner.CommitReviewStart
}

// start builds the server on the scene. A task that is added to the scene later is not known.
func (s *scene) start(t *testing.T) *fixture {
	t.Helper()
	log := zap.NewNop()
	pub := event.NewNoopPublisher(log)
	f := &fixture{scene: s, owner: actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "u1", Type: actor.TypeUser})}
	f.run = &apitokenmodel.Token{
		RunID: "r1", RunRole: apitokenmodel.RoleOrchestrator, ProjectKey: workKey, ProjectID: s.project.Hex(),
		Scopes: []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite, apitokenmodel.ScopeReleasesWrite},
	}
	taskStore, commentStore, projStore := s.taskStorage(t), s.commentStorage(t), s.projectStorage(t)
	audit := auditmocks.NewService(t)
	audit.EXPECT().Insert(a, a).Return().Maybe()
	projects, err := projectsvc.New(projectsvc.Config{Storage: projStore, TaskStorage: taskStore, Logger: log, Publisher: pub, BillingChecker: projectmocks.NewBillingChecker(t)})
	require.NoError(t, err)
	tasks, err := tasksvc.New(tasksvc.Config{Storage: taskStore, ProjectStorage: projStore, Publisher: pub, AuditService: audit, Logger: log})
	require.NoError(t, err)
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: commentStore, TaskStorage: taskStore, Publisher: pub, Logger: log})
	require.NoError(t, err)
	commits := taskmocks.NewCommitStates(t)
	commits.EXPECT().CommitsLive(a, a).Return(nil, nil).Maybe()
	commits.EXPECT().OpenPulls(a, a).Return(nil, nil).Maybe()
	comments.SetCommitStates(commits)
	tasks.SetHolds(comments)
	perspectives, tagHolds := gtdmocks.NewStorage(t), gtdmocks.NewTagHoldStorage(t)
	perspectives.EXPECT().List(a).Return(nil, nil).Maybe()
	tagHolds.EXPECT().OnHold(a).Return(nil, nil).Maybe()
	views, err := gtd.New(tasks, projects, perspectives, tagHolds, log)
	require.NoError(t, err)
	liveness := agentmocks.NewLivenessReader(t)
	liveness.EXPECT().LivenessFor(a, a).Return(nil, nil).Maybe()

	f.srv, err = mcpserver.New(&mcpserver.Config{
		GTD: views, Tasks: tasks, Projects: projects, Comments: comments, Holds: comments, LinkEditor: tasks, LinkQueries: links(t),
		Handoffs: tasksvc.NewHandoffService(s.handoffStorage(t), commitVerdicts(t), pub, log), ReviewLog: s.reviewLog(t),
		Sessions: s.sessionList(t), SessionMessages: f.messenger(t), Liveness: liveness, WAL: wal(t), Runs: newRuns(t), Reactions: reactions(t), Deliveries: deliveries(t),
		Inbox: inbox(t), Merger: merger(t), Mover: mover(t), SessionBinder: binder(t), BaseURL: "http://hub.test", Logger: log,
	})
	require.NoError(t, err)
	f.srv.WithReleases(releases(t))
	if s.hosted {
		f.srv.WithHostedReviews(f.hostedReviews(t))
	}
	f.orchestrator(t, tasks)
	f.app = fiber.New()
	f.app.Use(func(c fiber.Ctx) error {
		ctx := actor.Set(tenant.Set(c.Context(), "u1"), actor.Actor{ID: "tok-work", Type: actor.TypeAgent, Name: "work agent"})
		if f.caller != nil {
			ctx = tokenhandlers.WithToken(ctx, f.caller)
		}
		c.SetContext(ctx)
		return c.Next()
	})
	f.srv.RegisterRoutes(f.app)
	return f
}

// look is one look of the orchestrator at its project. It starts one run.
func (f *fixture) look(t *testing.T) *runner.OrchestratorStart {
	t.Helper()
	_, err := f.svc.Wake(project.WithOwnerSession(f.owner), f.project, nil)
	require.NoError(t, err)
	require.Len(t, f.starts, 1)
	f.caller = f.run
	return f.starts[0]
}

func (s *scene) projectStorage(t *testing.T) *projectmocks.Storage {
	work := func() *projectmodel.Project {
		return &projectmodel.Project{ID: s.project, TenantID: "u1", Key: workKey, Name: "Work", Area: "Work"}
	}
	m := projectmocks.NewStorage(t)
	m.EXPECT().FindByID(a, s.project).RunAndReturn(func(context.Context, bson.ObjectID) (*projectmodel.Project, error) { return work(), nil }).Maybe()
	m.EXPECT().FindByID(a, a).Return(nil, project.ErrProjectNotFound).Maybe()
	m.EXPECT().FindByTenant(a).RunAndReturn(func(context.Context) ([]*projectmodel.Project, error) { return []*projectmodel.Project{work()}, nil }).Maybe()
	otherwise[project.Storage](&m.Mock)
	return m
}

// call runs one tool and returns its text and whether it reported an error.
func (f *fixture) call(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := f.app.Test(req, fiber.TestConfig{Timeout: 20 * time.Second})
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var out struct {
		Result struct {
			IsError bool                    `json:"isError"`
			Content []struct{ Text string } `json:"content"`
		} `json:"result"`
		Error *struct{ Message string } `json:"error"`
	}
	require.NoError(t, json.Unmarshal(raw, &out), string(raw))
	if out.Error != nil {
		return out.Error.Message, true
	}
	require.NotEmpty(t, out.Result.Content)
	return out.Result.Content[0].Text, out.Result.IsError
}
