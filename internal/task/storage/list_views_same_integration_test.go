//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http/httptest"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	gtdmocks "iamhero.dev/internal/gtd/mocks"
	"iamhero.dev/internal/mcpserver"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// lightTasks is the task service with the read for lists.
type lightTasks struct {
	*taskmocks.Service
	*taskmocks.ListWorkingSet
}

// Every view of list_tasks answers the same over the read for lists as over complete tasks:
// what the projection leaves out is in no row, and no view asks for the complete read.
func (s *TaskStorageSuite) TestWorkingSetForLists_EveryViewAnswersTheSame() {
	const tid = "tenant-list-views"
	ctx, project := tenantCtx(tid), &projectmodel.Project{ID: bson.NewObjectID(), Key: "WORK", Name: "Work", Status: projectmodel.StatusActive}
	s.viewTasks(tid, project.ID)

	tasks := lightTasks{taskmocks.NewService(s.T()), taskmocks.NewListWorkingSet(s.T())}
	tasks.ListWorkingSet.EXPECT().WorkingSetForLists(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, since time.Time, need model.ListNeeds) ([]*model.Task, error) {
			return s.store.FindWorkingSetForLists(ctx, since, need)
		})
	complete := taskmocks.NewService(s.T())
	complete.EXPECT().WorkingSet(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, since time.Time) ([]*model.Task, error) {
		return s.store.FindWorkingSet(ctx, since)
	})
	light, full := s.listTasksOver(ctx, tasks, project), s.listTasksOver(ctx, complete, project)

	for view, title := range map[string]string{
		"available": "claimed subtask", "today": "claimed subtask", "flagged": "claimed subtask", "due_soon": "claimed subtask", "all": "task in review",
		"overdue": "overdue task", "completed": "finished task", "someday": "parked task", "to_check": "task in review",
	} {
		for _, more := range []map[string]any{{}, {"project_key": "WORK"}, {"tag": "client:acme"}, {"created_by": "user"}} {
			args := map[string]any{"view": view}
			maps.Copy(args, more)
			got := light(args)
			s.JSONEq(full(args), got, "%v", args)
			if len(more) == 0 {
				s.Contains(got, `"title":"`+title+`"`, view)
			}
		}
	}
}

// viewTasks stores a task for each view, with every long text and history. No two are equal
// to a view: it leaves those in the order of the read, which is not promised.
func (s *TaskStorageSuite) viewTasks(tid string, project bson.ObjectID) {
	now := utc.Now()
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	add := func(key, title, status string, change func(*model.Task)) bson.ObjectID {
		t := s.newTask(tid, key, project)
		t.ID, t.Title, t.Status, t.Description, t.CreatedAt = bson.NewObjectID(), title, status, "a long text", now
		t.CreatedBy = &model.Creator{ID: "u1", Type: "user", Name: "alice"}
		t.Links, t.References = []model.Link{{URL: "https://example.com", Title: "a link"}}, []model.Reference{{}}
		t.StatusHistory, t.TagHistory = []model.StatusChange{{From: "todo", To: status}}, []model.TagChange{{Key: "client"}}
		t.Scenarios = []model.Scenario{{ID: "S1", Text: "a check", Tag: "prod", AuthorName: "alice", CreatedAt: now}}
		t.LastAnswers = []model.ScenarioResult{{ID: "S1", Result: "pass", Evidence: "a long output", Note: "a note"}}
		t.Questions = []model.Question{{ID: "Q1", Text: "which one?", Why: "it matters", Answer: "this one", AnsweredAt: &now}}
		t.Tier = &tasktier.Values{Predicted: "small", History: []tasktier.Change{{Kind: "predicted"}}}
		change(t)
		_, err := s.ses.Collection("tasks").InsertOne(context.Background(), t)
		s.Require().NoError(err)
		return t.ID
	}
	parent := add("WORK-1", "work task", model.StatusTodo, func(*model.Task) {})
	add("WORK-2", "claimed subtask", model.StatusInProgress, func(t *model.Task) {
		t.ParentTaskID, t.Priority, t.Type, t.Flagged = &parent, "high", "bug", true
		t.DueAt, t.DeferUntil, t.DeferReason = at(time.Hour), at(-time.Hour), "waits for a reply"
		t.Tags = []model.TagPair{{Key: "client", Value: "acme"}}
		t.Claim = &model.Claim{ActorID: "tok", ActorName: "agent alpha", ActorType: "agent", ExpiresAt: now.Add(time.Hour)}
	})
	add("WORK-3", "overdue task", model.StatusTodo, func(t *model.Task) { t.DueAt, t.DependsOn = at(-48*time.Hour), []bson.ObjectID{parent} })
	add("WORK-4", "task in review", model.StatusReview, func(t *model.Task) { t.Priority = "low" })
	add("WORK-5", "parked task", model.StatusSomeday, func(*model.Task) {})
	add("WORK-6", "finished task", model.StatusDone, func(t *model.Task) { t.CompletedAt = at(-time.Minute) })
}

// listTasksOver is the tool list_tasks of a server whose views read these tasks.
func (s *TaskStorageSuite) listTasksOver(ctx context.Context, tasks task.Service, project *projectmodel.Project) func(map[string]any) string {
	log, projects, held := zap.NewNop(), projectmocks.NewService(s.T()), gtdmocks.NewTagHoldStorage(s.T())
	projects.EXPECT().List(mock.Anything).Return([]*projectmodel.Project{project}, nil)
	held.EXPECT().OnHold(mock.Anything).Return(nil, nil)
	views, err := gtd.New(tasks, projects, gtdmocks.NewStorage(s.T()), held, log)
	s.Require().NoError(err)
	srv, err := mcpserver.New(&mcpserver.Config{Tasks: tasks, Projects: projects, Comments: taskmocks.NewCommentService(s.T()), GTD: views, Logger: log})
	s.Require().NoError(err)
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error { c.SetContext(ctx); return c.Next() })
	srv.RegisterRoutes(app)
	return func(args map[string]any) string {
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "list_tasks", "arguments": args}})
		s.Require().NoError(err)
		req := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := app.Test(req, dockertool.RequestLimit)
		s.Require().NoError(err)
		raw, err := io.ReadAll(resp.Body)
		s.Require().NoError(err)
		s.Require().NoError(resp.Body.Close())
		var out struct {
			Result struct {
				IsError bool
				Content []struct{ Text string }
			}
		}
		s.Require().NoError(json.Unmarshal(raw, &out), string(raw))
		s.Require().False(out.Result.IsError, string(raw))
		s.Require().NotEmpty(out.Result.Content, string(raw))
		return out.Result.Content[0].Text
	}
}
