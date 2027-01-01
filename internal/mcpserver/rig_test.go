package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// agentToken is the API token of the agent that calls, unless a test sets another caller.
const agentToken = "tok-work"

// rig is the MCP endpoint over mocks of the services. A test expects on them what the tool
// asks for; a call that nobody expected fails the test. The project WORK and its task WORK-1
// can always be read, and what else a test needs it wires before serve.
type rig struct {
	endpoint
	t   *testing.T
	cfg mcpserver.Config
	srv *mcpserver.Server
	// caller is who calls; as puts more into the context of the request (an area scope,
	// the token itself).
	caller actor.Actor
	as     func(ctx context.Context) context.Context

	tasks    *taskMocks
	comments *commentMocks
	projects *projectmocks.Service
	project  *projectmodel.Project
	// work is WORK-1. A test changes it to say what the services stored.
	work *taskmodel.Task
}

// taskMocks is the task service with the parts that the tools find on it by its type.
type taskMocks struct {
	*taskmocks.Service
	*taskmocks.QuestionDesk
	*taskmocks.ScenarioEditor
	*taskmocks.RunScopeEditor
	*taskmocks.HandOvers
	*taskmocks.MergeQuestions
}

// commentMocks is the comment service with such parts.
type commentMocks struct {
	*taskmocks.CommentService
	*taskmocks.ReviewAnswerKeeper
}

func newRig(t *testing.T) *rig {
	t.Helper()
	t.Parallel()
	r := &rig{t: t, caller: actor.Actor{ID: agentToken, Type: actor.TypeAgent, Name: "work agent"}}
	r.tasks = &taskMocks{taskmocks.NewService(t), taskmocks.NewQuestionDesk(t), taskmocks.NewScenarioEditor(t), taskmocks.NewRunScopeEditor(t), taskmocks.NewHandOvers(t), taskmocks.NewMergeQuestions(t)}
	r.comments = &commentMocks{taskmocks.NewCommentService(t), taskmocks.NewReviewAnswerKeeper(t)}
	r.projects = projectmocks.NewService(t)
	r.project = &projectmodel.Project{ID: bson.NewObjectID(), Key: "WORK", Name: "Work", Area: "Work"}
	r.work = r.newTask("WORK-1", "work task")
	r.projects.EXPECT().List(mock.Anything).Return([]*projectmodel.Project{r.project}, nil).Maybe()
	r.projects.EXPECT().GetByID(mock.Anything, r.project.ID.Hex()).Return(r.project, nil).Maybe()
	r.has(r.work)
	r.tasks.Service.EXPECT().WorkingSet(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	r.cfg = mcpserver.Config{Tasks: r.tasks, Comments: r.comments, Projects: r.projects, BaseURL: "http://hub.test", Logger: zap.NewNop()}
	return r
}

// newTask is a task of the project WORK in todo; has makes it readable.
func (r *rig) newTask(key, title string) *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: r.project.ID, Key: key, Title: title, Status: taskmodel.StatusTodo, Type: "chore", Priority: "medium"}
}

// has lets the tools read these tasks, as they are at the time of the read.
func (r *rig) has(tasks ...*taskmodel.Task) {
	for _, s := range tasks {
		read := func() (*taskmodel.Task, error) { c := *s; return &c, nil }
		r.tasks.Service.EXPECT().GetByKey(mock.Anything, s.Key).RunAndReturn(func(context.Context, string) (*taskmodel.Task, error) { return read() }).Maybe()
		r.tasks.Service.EXPECT().GetByID(mock.Anything, s.ID.Hex()).RunAndReturn(func(context.Context, string) (*taskmodel.Task, error) { return read() }).Maybe()
	}
}

// hasNot makes a key one that the caller may not see.
func (r *rig) hasNot(key string) {
	r.tasks.Service.EXPECT().GetByKey(mock.Anything, key).Return(nil, task.ErrTaskNotFound).Maybe()
}

// serve builds the server from cfg; the services in cfg are fixed from then on.
func (r *rig) serve(with ...func(*mcpserver.Server)) *rig {
	r.t.Helper()
	srv, err := mcpserver.New(&r.cfg)
	require.NoError(r.t, err)
	for _, w := range with {
		w(srv)
	}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	app.Use(func(c fiber.Ctx) error {
		ctx := actor.Set(tenant.Set(c.Context(), "u1"), r.caller)
		if r.as != nil {
			ctx = r.as(ctx)
		}
		c.SetContext(ctx)
		return c.Next()
	})
	srv.RegisterRoutes(app)
	r.srv, r.endpoint = srv, endpoint{app: app}
	return r
}

// must calls a tool that is to succeed and returns its answer.
func (r *rig) must(tool string, args map[string]any) string {
	r.t.Helper()
	text, failed := r.call(r.t, tool, args)
	require.False(r.t, failed, text)
	return text
}

// refused calls a tool that is to refuse and returns what it says.
func (r *rig) refused(tool string, args map[string]any) string {
	r.t.Helper()
	text, failed := r.call(r.t, tool, args)
	require.True(r.t, failed, text)
	return text
}

// updates expects one task update that check accepts and stores what change does to s.
func (r *rig) updates(s *taskmodel.Task, check func(in *task.UpdateInput) bool, change func()) {
	r.tasks.Service.EXPECT().Update(mock.Anything, s.ID.Hex(), mock.MatchedBy(check)).RunAndReturn(func(context.Context, string, *task.UpdateInput) (*taskmodel.Task, error) {
		if change != nil {
			change()
		}
		return s, nil
	}).Once()
}

func timeAt(s string) time.Time {
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return at
}

// noComments lets get_task read the comments of a task that has none.
func (r *rig) noComments() {
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
}
