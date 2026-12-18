package mcpserver

import (
	"context"
	"regexp"
	"sort"
	"testing"

	"iamhero.dev/internal/contexts"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventsvc "iamhero.dev/internal/agentevent/service"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/dispatch"
	"iamhero.dev/internal/feedback"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/page"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/public"
	"iamhero.dev/internal/task"
)

// Stubs only satisfy Config: listing tools never calls a service.
type (
	stubTasks    struct{ task.Service }
	stubComments struct{ task.CommentService }
	stubProjects struct{ project.Service }
	stubMerger   struct{ Merger }
	// stubTranscripts lets the session tools be registered.
	stubTranscripts struct{ agentevent.TranscriptReader }
	// stubLinks lets list_tasks_by_link be registered.
	stubLinks struct{ task.LinkQueries }
	// stubLinkEditor lets add_link / remove_link be registered.
	stubLinkEditor struct{ task.LinkEditor }
	// stubDeliveries lets get_delivery / list_undeployed be registered.
	stubDeliveries struct{ Deliveries }
	// stubMessages lets my_messages be registered.
	stubMessages struct{ AgentMessages }
	// stubRepos lets the repo tools be registered.
	stubRepos struct{ ProjectRepos }
	// stubScheduled lets the scheduled-message tools be registered.
	stubScheduled struct{ ScheduledMessages }
	// stubRooms lets the room tools be registered.
	stubRooms struct{ Rooms }
	// stubVaults lets the vault tools be registered.
	stubVaults struct{ Vaults }
	// stubVerifyTpls lets the verify template tools be registered.
	stubVerifyTpls struct{ VerifyTemplateStore }
	// stubRuns lets start_run be registered.
	stubRuns struct {
		Runs
		RunStarter
	}
)

// toolNames lists every tool the fully configured server offers.
func toolNames(t *testing.T) []string {
	t.Helper()
	srv, err := New(&Config{
		Tasks: stubTasks{}, LinkQueries: stubLinks{}, LinkEditor: stubLinkEditor{}, Messages: stubMessages{}, Repos: stubRepos{}, Deliveries: stubDeliveries{}, Comments: stubComments{}, Projects: stubProjects{}, Merger: stubMerger{},
		Inbox: &inbox.Service{}, GTD: &gtd.Service{}, Feedback: &feedback.Service{}, Attachments: &attachment.Service{}, Pages: &page.Service{}, PagesBaseURL: "https://iamhero.page", Transcripts: stubTranscripts{}, Sessions: &eventsvc.SessionList{}, SessionMessages: &agentmsgsvc.Service{}, Dispatcher: &dispatch.Service{}, Runs: stubRuns{}, VerifyTemplates: stubVerifyTpls{}, PRD: &fakePRD{}, Scheduled: stubScheduled{}, Rooms: stubRooms{},
		Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	srv.WithVaults(stubVaults{})
	ctxs, err := contexts.NewService(contexts.NewStore(nil), nil, zap.NewNop())
	require.NoError(t, err)
	srv.WithContexts(ctxs)
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := srv.mcp.Connect(ctx, st, nil)
	require.NoError(t, err)
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()
	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(res.Tools))
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	sort.Strings(names)
	return names
}

// The guide is what agents learn from: every tool must have an example in
// it, and it must not show tools that do not exist.
func TestGuide_CoversEveryTool(t *testing.T) {
	tools := toolNames(t)
	require.Contains(t, tools, "guide")

	called := map[string]bool{}
	for _, m := range regexp.MustCompile("`([a-z_]+) \\{").FindAllStringSubmatch(guideText, -1) {
		called[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`(?m)^([a-z_]+) \{`).FindAllStringSubmatch(guideText, -1) {
		called[m[1]] = true
	}
	for _, name := range tools {
		if name == "guide" {
			continue
		}
		assert.True(t, called[name], "guide.md has no call example for %s", name)
	}
	for name := range called {
		assert.Contains(t, tools, name, "guide.md shows %s, which is not a tool", name)
	}
}

func TestGuide_Topics(t *testing.T) {
	topics := guideTopics()
	for _, want := range []string{"basics", "workflow", "tasks", "reports", "review", "errors"} {
		assert.Contains(t, topics, want)
	}
	srv := &Server{}
	_, out, err := srv.guide(context.Background(), nil, GuideIn{Topic: "Workflow"})
	require.NoError(t, err)
	assert.Contains(t, out.Guide, "claim_task")
	assert.NotContains(t, out.Guide, "## reports", "one topic only")
	_, _, err = srv.guide(context.Background(), nil, GuideIn{Topic: "nope"})
	assert.Error(t, err)
}

// /llm.md is what an agent reads before it has any tool: it must name every
// tool the server offers.
func TestLLMDoc_CoversEveryTool(t *testing.T) {
	doc := public.Document("https://iamhero.dev", GuideText())
	assert.Contains(t, doc, "https://iamhero.dev/mcp")
	for _, name := range toolNames(t) {
		assert.Contains(t, doc, name, "/llm.md does not mention tool %s", name)
	}
}
