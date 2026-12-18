//go:build integration

package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/attachment"
	auditstorage "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/project"
	projectsvc "iamhero.dev/internal/project/service"
	projectstorage "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
	tasksvc "iamhero.dev/internal/task/service"
	taskstorage "iamhero.dev/internal/task/storage"
	thoughtsvc "iamhero.dev/internal/thought/service"
	thoughtstorage "iamhero.dev/internal/thought/storage"
	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// keyArg is the task key argument of most tools.
const keyArg = "task_key"

type noLimit struct{}

func (noLimit) CheckProjectLimit(context.Context) error { return nil }

// fixture: the owner has a Work project (WORK-1) and a Home project
// (HOME-1); the MCP endpoint is called as an agent limited to Work.
type fixture struct {
	app              *fiber.App
	workKey, homeKey string
	// workID is the ID of the Work task; events records hook sessions.
	workID string
	events *eventstore.MongoStorage
	// Project files (attachment_scope_integration_test.go): the service
	// behind the routes, the owner's context, and the two project IDs/keys.
	tasks                        task.Service
	attach                       *attachment.Service
	comments                     task.CommentService
	owner                        context.Context
	workProjectID, homeProjectID string
	workProjectKey, homeProjKey  string
	// token is the id of the API token the fake auth middleware puts in the
	// actor; a test changes it to simulate an MCP reconnect (new token).
	token *string
	// unlimited, when set true, drops the Work area limit from the fake
	// auth (a full-access agent), for tests that need one.
	unlimited *bool
	// vaults has one online vault "notes" of the owner (HERO-119).
	vaults *vault.Service
	// ses is the Mongo session of the fixture, for tests that wire more
	// services over the same database.
	ses *mg.Session
}

func setup(t *testing.T) *fixture {
	t.Helper()
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_mcp_scope")
	require.NoError(t, ses.Connect(context.Background()))
	log, pub := zap.NewNop(), event.NewNoopPublisher(zap.NewNop())

	taskStore := taskstorage.NewMongoStorage(ses, log)
	require.NoError(t, taskStore.EnsureIndexes(context.Background()))
	projStore := projectstorage.NewMongoStorage(ses, log)
	require.NoError(t, projStore.EnsureIndexes(context.Background()))
	projects, err := projectsvc.New(projectsvc.Config{Storage: projStore, TaskStorage: taskStore, Logger: log, Publisher: pub, BillingChecker: noLimit{}})
	require.NoError(t, err)
	tasks, err := tasksvc.New(tasksvc.Config{Storage: taskStore, ProjectStorage: projStore, Publisher: pub, AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log})
	require.NoError(t, err)
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: taskstorage.NewCommentMongoStorage(ses, log), TaskStorage: taskStore, Publisher: pub, Logger: log})
	require.NoError(t, err)
	thoughts, err := thoughtsvc.New(thoughtsvc.Config{Storage: thoughtstorage.NewMongoStorage(ses, log), Publisher: pub, Logger: log})
	require.NoError(t, err)
	in, err := inbox.New(thoughts, tasks, log)
	require.NoError(t, err)
	merger, err := tasksvc.NewMergeService(tasks, comments, log)
	require.NoError(t, err)
	mover, err := tasksvc.NewMoveService(tasks, comments, log)
	require.NoError(t, err)

	owner := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "u1", Type: actor.TypeUser})
	work, err := projects.Create(owner, &project.CreateInput{Name: "Work", Area: "Work"})
	require.NoError(t, err)
	home, err := projects.Create(owner, &project.CreateInput{Name: "Home", Area: "Home"})
	require.NoError(t, err)
	wt, err := tasks.Create(owner, &task.CreateInput{ProjectID: work.ID.Hex(), Title: "work task"})
	require.NoError(t, err)
	ht, err := tasks.Create(owner, &task.CreateInput{ProjectID: home.ID.Hex(), Title: "home task"})
	require.NoError(t, err)
	_, err = in.Capture(owner, "private home note", "web")
	require.NoError(t, err)

	events := eventstore.NewMongoStorage(ses)
	require.NoError(t, events.EnsureIndexes(context.Background()))
	liveness, err := eventsvc.New(eventsvc.Config{Storage: events, Tasks: tasks, Logger: log})
	require.NoError(t, err)
	attach := attachment.New(ses)
	require.NoError(t, attach.EnsureIndexes(context.Background()))
	require.NoError(t, attach.EnsureLinkIndexes(context.Background()))
	srv, err := mcpserver.New(&mcpserver.Config{Tasks: tasks, LinkQueries: tasksvc.NewLinkQueryService(taskStore), LinkEditor: tasks, Comments: comments, Projects: projects, Inbox: in, Merger: merger, Mover: mover, Liveness: liveness, SessionBinder: events, Attachments: attach, BaseURL: "http://hub.test", Logger: log})
	require.NoError(t, err)
	vaults := newTestVaults(owner, t, ses)
	srv.WithVaults(vaults)
	ids, err := projects.ProjectIDsInAreas(owner, []string{"Work"})
	require.NoError(t, err)
	app := fiber.New(fiber.Config{ErrorHandler: errxStatusHandler})
	token := "tok-work"
	unlimited := false
	app.Use(func(c fiber.Ctx) error {
		ctx := actor.Set(tenant.Set(c.Context(), "u1"), actor.Actor{ID: token, Type: actor.TypeAgent, Name: "work agent"})
		if unlimited {
			c.SetContext(ctx)
			return c.Next()
		}
		c.SetContext(areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: ids}))
		return c.Next()
	})
	srv.RegisterRoutes(app)
	registerAttachmentRoutes(app, attach, tasks, projects)
	return &fixture{
		app: app, workKey: wt.Key, homeKey: ht.Key, workID: wt.ID.Hex(), events: events,
		tasks: tasks, comments: comments, attach: attach, owner: owner, workProjectID: work.ID.Hex(), homeProjectID: home.ID.Hex(),
		workProjectKey: work.Key, homeProjKey: home.Key, token: &token, vaults: vaults, unlimited: &unlimited, ses: ses,
	}
}

// call runs one tools/call and returns the result text and whether the
// tool reported an error.
func (f *fixture) call(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := f.app.Test(req)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(raw, &out), string(raw))
	if out.Error != nil {
		return out.Error.Message, true
	}
	require.NotEmpty(t, out.Result.Content, string(raw))
	return out.Result.Content[0].Text, out.Result.IsError
}

// A work-only agent must not read or change anything in the Home area
// through any MCP tool, and may only drop items into the inbox.
func TestMCP_AreaScopedToken(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)

	text, isErr := f.call(t, "list_projects", map[string]any{})
	require.False(t, isErr, text)
	assert.Contains(t, text, "WORK")
	assert.NotContains(t, text, "HOME")

	text, isErr = f.call(t, "list_tasks", map[string]any{})
	require.False(t, isErr, text)
	assert.Contains(t, text, f.workKey)
	assert.NotContains(t, text, f.homeKey)

	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.workKey})
	assert.False(t, isErr, text)

	home := map[string]map[string]any{
		"get_task":     {keyArg: f.homeKey},
		"update_task":  {keyArg: f.homeKey, "title": "hijacked"},
		"comment_task": {keyArg: f.homeKey, "body": "hi"},
		"set_tag":      {keyArg: f.homeKey, "key": "x"},
		"remove_tag":   {keyArg: f.homeKey, "key": "x"},
		"add_link":     {keyArg: f.homeKey, "url": "https://example.com/x"},
		"remove_link":  {keyArg: f.homeKey, "url": "https://example.com/x"},
		"claim_task":   {keyArg: f.homeKey},
		"release_task": {keyArg: f.homeKey},
		"merge_tasks":  {"target_key": f.workKey, "source_keys": []string{f.homeKey}},
		"create_task":  {"project_key": "HOME", "title": "sneaky"},
	}
	for tool, args := range home {
		got, failed := f.call(t, tool, args)
		assert.True(t, failed, "%s on a Home task must fail, got %s", tool, got)
		assert.NotContains(t, got, "home task", "%s leaked the home task", tool)
	}
	text, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "depends_on": []string{f.homeKey}})
	assert.True(t, isErr, "cannot depend on a task across the boundary: %s", text)

	text, isErr = f.call(t, "list_inbox", map[string]any{})
	assert.True(t, isErr, text)
	assert.NotContains(t, text, "private home note")
	text, isErr = f.call(t, "add_to_inbox", map[string]any{"content": "from work"})
	assert.False(t, isErr, text)

	text, isErr = f.call(t, "create_project", map[string]any{"name": "New work thing"})
	require.False(t, isErr, text)
	assert.True(t, strings.Contains(text, `"area":"Work"`), "new project lands in the token's area: %s", text)
	text, isErr = f.call(t, "create_project", map[string]any{"name": "Elsewhere", "area": "Home"})
	assert.True(t, isErr, text)
	text, isErr = f.call(t, "update_project", map[string]any{"project_key": "WORK", "area": "Home"})
	assert.True(t, isErr, "cannot move a project out of its area: %s", text)
}

// An agent that types the area in another case lands in the existing
// spelling, for create_project and update_project alike.
func TestMCP_AreaSpellingIsReused(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)

	text, isErr := f.call(t, "create_project", map[string]any{"name": "Lower case", "area": "work"})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"area":"Work"`, "create_project reuses the spelling: %s", text)

	text, isErr = f.call(t, "update_project", map[string]any{"project_key": "WORK", "area": "WORK"})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"area":"Work"`, "update_project reuses the spelling: %s", text)
}
