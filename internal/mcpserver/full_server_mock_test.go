package mcpserver_test

import (
	"testing"

	releasehandlermocks "iamhero.dev/internal/release/handlers/mocks"
	pullmocks "iamhero.dev/internal/release/mocks"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	agentmocks "iamhero.dev/internal/agentevent/mocks"
	eventsvc "iamhero.dev/internal/agentevent/service"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/dispatch"
	"iamhero.dev/internal/feedback"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/page"
	projectmocks "iamhero.dev/internal/project/mocks"
	roommocks "iamhero.dev/internal/room/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/taskpr"
	walmocks "iamhero.dev/internal/wal/mocks"
)

func init() {
	mcpserver.BuildFullServer = buildFullServer
	mcpserver.BuildVaults = func(t testing.TB) mcpserver.Vaults { return mocks.NewVaults(t) }
	mcpserver.BuildTaskReader = func(t testing.TB) mcpserver.TaskReader { return mocks.NewTaskReader(t) }
}

// runMocks is a run service that can also start runs and retry sessions.
type runMocks struct {
	*mocks.Runs
	*mocks.RunStarter
	*mocks.SessionRetrier
}

// buildFullServer wires every optional service, so that every tool is registered. The
// mocks expect nothing: listing the tools calls no service.
func buildFullServer(t testing.TB) *mcpserver.Server {
	t.Helper()
	srv, err := mcpserver.New(&mcpserver.Config{
		Tasks: taskmocks.NewService(t), LinkQueries: taskmocks.NewLinkQueries(t), ReviewLog: taskmocks.NewReviewLog(t),
		Handoffs: taskmocks.NewHandoffs(t), LinkEditor: taskmocks.NewLinkEditor(t), Comments: taskmocks.NewCommentService(t),
		Messages: mocks.NewAgentMessages(t), Repos: mocks.NewProjectRepos(t), Deliveries: mocks.NewDeliveries(t),
		Projects: projectmocks.NewService(t), PRD: projectmocks.NewPRDService(t), Merger: mocks.NewMerger(t),
		Inbox: &inbox.Service{}, GTD: &gtd.Service{}, Feedback: &feedback.Service{}, Attachments: &attachment.Service{},
		Pages: &page.Service{}, PagesBaseURL: "https://iamhero.page", Transcripts: agentmocks.NewTranscriptReader(t),
		Sessions: &eventsvc.SessionList{}, SessionMessages: &agentmsgsvc.Service{}, Dispatcher: &dispatch.Jobs{},
		Runs:            runMocks{mocks.NewRuns(t), mocks.NewRunStarter(t), mocks.NewSessionRetrier(t)},
		VerifyTemplates: mocks.NewVerifyTemplateStore(t), Scheduled: mocks.NewScheduledMessages(t),
		Rooms: roommocks.NewService(t), WAL: walmocks.NewService(t), Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	srv.WithVaults(mocks.NewVaults(t))
	srv.WithReleases(mocks.NewReleases(t))
	srv.WithPullRequests(&taskpr.Service{})
	srv.WithRebuild(pullmocks.NewTaskPulls(t), releasehandlermocks.NewRecords(t))
	ctxs, err := contexts.NewService(contexts.NewStore(nil), zap.NewNop())
	require.NoError(t, err)
	return srv.WithContexts(ctxs).WithOrchestrators(nil)
}
