package questiontriage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	msgmocks "iamhero.dev/internal/agentmsg/mocks"
	msgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/audit"
	eventmocks "iamhero.dev/internal/event/mocks"
	llmmocks "iamhero.dev/internal/llm/mocks"
	llmmodel "iamhero.dev/internal/llm/model"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// model is a mock of the LLM that answers with one reply and keeps the prompts.
type model struct {
	*llmmocks.Client
	reply   string
	err     error
	prompts []string
}

func newModel(t *testing.T) *model {
	t.Helper()
	m := &model{Client: llmmocks.NewClient(t)}
	m.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *llmmodel.CompletionRequest) (*llmmodel.CompletionResponse, error) {
		m.prompts = append(m.prompts, r.Messages[0].Content)
		if m.err != nil {
			return nil, m.err
		}
		return &llmmodel.CompletionResponse{Content: m.reply, Model: Model, Usage: llmmodel.Usage{InputTokens: 3000, OutputTokens: 100}}, nil
	}).Maybe()
	return m
}

// flow is the real task service, agent inbox and triage over mocks of their storages, of
// the model and of the rules file. The workflow runs in Temporal's test environment.
type flow struct {
	t       *testing.T
	book    *taskBook
	budget  *ledger
	tasks   *tasksvc.TaskService
	tr      *Triager
	llm     *model
	ctx     context.Context // the agent
	project bson.ObjectID
	sent    []*agentmsg.Message
}

// StartTriage runs the workflow to its end in Temporal's test environment.
func (f *flow) StartTriage(ctx context.Context, taskID string, ids []string) error {
	env := temporaltest.NewEnv()
	env.RegisterWorkflowWithOptions(Triage, workflow.RegisterOptions{Name: WorkflowName})
	env.RegisterActivityWithOptions(f.tr.Decide, activity.RegisterOptions{Name: DecideActivity})
	env.RegisterActivityWithOptions(f.tr.Settle, activity.RegisterOptions{Name: SettleActivity})
	env.RegisterActivityWithOptions(f.tr.Tell, activity.RegisterOptions{Name: TellActivity})
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: tenant.Get(ctx), TaskID: taskID, QuestionIDs: ids})
	return env.GetWorkflowError()
}

func newFlow(t *testing.T) *flow {
	t.Helper()
	f := &flow{t: t, book: newTaskBook(t), budget: newLedger(t), llm: newModel(t), project: bson.NewObjectID()}
	f.ctx = actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"})
	projects, publisher := projectmocks.NewStorage(t), eventmocks.NewPublisher(t)
	projects.EXPECT().FindByID(mock.Anything, f.project).Return(&projectmodel.Project{ID: f.project, TenantID: "u1", Key: "DEMO", Name: "Demo"}, nil).Maybe()
	publisher.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	reader := msgmocks.NewTaskReader(t)
	reader.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(f.book.FindByID).Maybe()
	inbox, err := msgsvc.New(msgsvc.Config{
		Storage: f.outbox(), Tasks: reader, Logger: zap.NewNop(), Sessions: askingSession(t), Intervals: msgmocks.NewTaskIntervals(t),
	})
	require.NoError(t, err)
	f.tasks, err = tasksvc.New(tasksvc.Config{
		Storage: f.book, ProjectStorage: projects, Publisher: publisher, Watcher: inbox,
		AuditService: audit.NewNoOpService(), Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	f.tr = &Triager{Tasks: f.tasks, Budget: f.budget, LLM: f.llm, Log: zap.NewNop()}
	f.tasks.SetQuestionTriage(f)
	return f
}

// outbox is a mock of the message storage that keeps what is queued.
func (f *flow) outbox() *msgmocks.Storage {
	f.t.Helper()
	s := msgmocks.NewStorage(f.t)
	s.EXPECT().Insert(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, m *agentmsg.Message) error {
		assert.Equal(f.t, []string{"u1", "u1"}, []string{tenant.Get(ctx), m.TenantID})
		f.sent = append(f.sent, m)
		return nil
	}).Maybe()
	return s
}

// askingSession finds one session, "asker" of u1, whose channel is live.
func askingSession(t *testing.T) *msgmocks.SessionFinder {
	t.Helper()
	seen := utc.Now()
	s := msgmocks.NewSessionFinder(t)
	s.EXPECT().FindSession(mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "u1" }), "asker").
		Return(&eventmodel.Session{ID: bson.NewObjectID(), TenantID: "u1", SessionID: "asker", ChannelSeenAt: &seen}, nil).Maybe()
	return s
}

func (f *flow) task(key string) *taskmodel.Task {
	f.t.Helper()
	t := &taskmodel.Task{
		ID: bson.NewObjectID(), TenantID: "u1", ProjectID: f.project, Key: key, Title: "Test matrix",
		Status: taskmodel.StatusInProgress, Type: taskmodel.TypeChore, Priority: taskmodel.PriorityMedium,
	}
	f.book.rows[t.ID] = f.book.copied(t)
	return t
}

// ask asks one question and returns it as it ended.
func (f *flow) ask(t *taskmodel.Task, text string) *taskmodel.Question {
	f.t.Helper()
	fresh, _, err := f.tasks.AskQuestions(f.ctx, t.ID.Hex(), []task.QuestionInput{{Text: text, Why: "w", Tried: "t", Recommended: "r", SessionID: "asker"}})
	require.NoError(f.t, err)
	return &fresh.Questions[len(fresh.Questions)-1]
}

func (f *flow) inbox() int {
	f.t.Helper()
	n, err := f.tasks.CountOpenQuestions(f.ctx)
	require.NoError(f.t, err)
	return n
}

// messages are the texts queued for the asking session.
func (f *flow) messages() []string {
	out := []string{}
	for _, m := range f.sent {
		if m.SessionID == "asker" {
			out = append(out, m.Text)
		}
	}
	return out
}
