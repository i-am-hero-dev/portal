//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/handlers"
	handlermocks "iamhero.dev/internal/orchestrator/handlers/mocks"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	servicemocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/orchestrator/storage"
	projectmodel "iamhero.dev/internal/project/model"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The orchestrator card of a big project answers within the 80 ms budget, and its reads do
// not grow with the history. It runs here, beside the storage it measures, because only the
// storage packages use MongoDB; the handler, the service and the task and session stores are
// the real ones, the rest are mockery mocks.
//
// A project with 100 open tasks, 20 handed out, 20 claimed, a week of runs, a review of a
// commit and of an epic for each, and a long history.
func TestCard_FastWithManyTasks(t *testing.T) {
	ses, owner := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	ctx := tenant.Set(context.Background(), owner)
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO", Name: "Demo"}
	projects := handlermocks.NewProjects(t)
	projects.EXPECT().GetByID(mock.Anything, p.ID.Hex()).Return(p, nil)
	sessions := servicemocks.NewSessions(t)
	sessions.EXPECT().OpenSessions(mock.Anything, p.ID).Return([]orchestrator.Session{{ID: "s1", Name: "builder", Machine: "laptop"}}, nil).Maybe()
	byKey := servicemocks.NewTasks(t) // the card asks for no task
	byKey.EXPECT().GetByKey(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	tasks, store := taskstore.NewMongoStorage(ses, zap.NewNop()), storage.New(ses)
	require.NoError(t, tasks.EnsureIndexes(ctx))
	require.NoError(t, store.EnsureIndexes(ctx))
	now := utc.Now()
	for i := range 100 {
		tk := &taskmodel.Task{Key: fmt.Sprintf("DEMO-%d", i+1), TenantID: owner, ProjectID: p.ID, Title: "Task", Status: taskmodel.StatusTodo}
		if i < 20 {
			tk.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1", SessionName: "builder", AssignedAt: now, ExpiresAt: now.Add(time.Hour)}
		}
		if i >= 80 {
			tk.Claim = &taskmodel.Claim{ActorID: fmt.Sprintf("tok#7-%d-5", i), ActorType: "agent", ActorName: "worker · key 1a2b3c", ClaimedAt: now, ExpiresAt: now.Add(time.Hour)}
		}
		require.NoError(t, tasks.Create(ctx, tk))
	}
	events := eventstore.NewMongoStorage(ses)
	require.NoError(t, events.EnsureIndexes(ctx))
	for i := range 2000 { // a year of sessions, 20 of them hold a task
		require.NoError(t, events.ApplySession(ctx, &eventmodel.SessionUpdate{SessionID: fmt.Sprintf("claude-%d", i), Name: "worker", TokenID: "tok", MCPCaller: fmt.Sprintf("tok#7-%d-5", i), At: now}))
	}
	names, err := eventsvc.NewSessionList(events, nil)
	require.NoError(t, err)
	set := model.NewSettings(p.ID)
	set.On, set.Goal, set.DailyUSD = true, "DEMO-1", 50
	require.NoError(t, store.Save(ctx, set, &orchestrator.Saving{}))
	runs := make([]any, 0, 900)
	for i := range 300 {
		id := bson.NewObjectID()
		require.NoError(t, store.AddRun(ctx, &model.Run{ProjectID: p.ID, RunID: id, Role: model.RoleExecutor, TaskKey: fmt.Sprintf("DEMO-%d", i+1), TaskID: id, At: now.Add(-time.Duration(i) * 30 * time.Minute)}))
		runs = append(runs, bson.M{"_id": id, "tenantID": owner, "taskID": id, "live": false, "updatedAt": now, "sessionHigh": 1, "hosted": bson.M{"costUSD": 0.1, "costAt": now}},
			bson.M{"tenantID": owner, "taskID": id, "review": bson.M{"kind": "check"}, "live": false, "createdAt": now, "updatedAt": now, "steps": []bson.M{{"name": "review", "status": "ok", "endedAt": now, "costUSD": 0.1}}},
			bson.M{"tenantID": owner, "taskID": bson.NewObjectID(), "reviewTasks": []string{fmt.Sprintf("DEMO-%d", i+1)}, "live": false, "createdAt": now, "updatedAt": now, "sessionHigh": 1, "hosted": bson.M{"costUSD": 0.1, "costAt": now}})
	}
	require.NoError(t, runnerstore.NewRunStorage(ses).EnsureIndexes(ctx))
	_, err = ses.Collection("agent_runs").InsertMany(ctx, runs)
	require.NoError(t, err)
	history := make([]any, 20_000) // years of runs, on the same tasks and others
	for i := range history {
		at := now.Add(-time.Duration(i)*time.Hour - 40*24*time.Hour)
		history[i] = bson.M{"tenantID": owner, "projectID": p.ID, "runID": bson.NewObjectID(), "role": model.RoleExecutor, "taskKey": fmt.Sprintf("DEMO-%d", i+1), "taskID": bson.NewObjectID(), "at": at, "endedAt": at}
	}
	_, err = ses.Collection("orchestrator_runs").InsertMany(ctx, history)
	require.NoError(t, err)

	page := make([]any, 0, 500) // own runs, each with a full log
	own := make([]any, 0, cap(page))
	for i := range cap(page) {
		at := now.Add(-time.Duration(i) * time.Hour)
		l := model.NewLog([]model.Reason{{Kind: model.EventReview, TaskKey: "DEMO-1"}})
		for range model.MaxSteps {
			l.Steps = append(l.Steps, model.Step{At: at, Tool: "assign_task", TaskKey: "DEMO-1", Who: "builder", Note: strings.Repeat("rule 4 ", 40)})
		}
		l.StepCount, l.Open = len(l.Steps), false
		id := bson.NewObjectID()
		own = append(own, bson.M{"_id": id, "tenantID": owner, "live": false, "updatedAt": at, "sessionHigh": 1, "hosted": bson.M{"costUSD": 0.06, "costAt": at}})
		page = append(page, bson.M{"tenantID": owner, "projectID": p.ID, "runID": id, "role": model.RoleOrchestrator, "taskKey": "DEMO-1", "at": at, "endedAt": at, "log": l})
	}
	_, err = ses.Collection("orchestrator_runs").InsertMany(ctx, page)
	require.NoError(t, err)

	// A month of ticks, 480 a day, each with the state it left. Their session is live.
	host := bson.NewObjectID()
	own = append(own, bson.M{"_id": host, "tenantID": owner, "live": true, "state": runnermodel.RunRunning, "updatedAt": now, "sessionHigh": 1, "hosted": bson.M{"costUSD": 9.5, "costAt": now, "costHours": []bson.M{{"hour": now.Truncate(time.Hour), "usd": 3.5}}}})
	_, err = ses.Collection("agent_runs").InsertMany(ctx, own)
	require.NoError(t, err)
	ticks := make([]any, 0, 30*480+1)
	ticks = append(ticks, bson.M{"tenantID": owner, "projectID": p.ID, "runID": host, "role": model.RoleOrchestrator, "taskKey": "DEMO-1", "at": now.Add(-30 * 24 * time.Hour), "rules": "r", "done": true, "usd": 0.07})
	for i := range 30 * 480 {
		at := now.Add(-time.Duration(i+(service.LogPage+1)*20) * 3 * time.Minute) // the log shows the runs above
		ticks = append(ticks, bson.M{"tenantID": owner, "projectID": p.ID, "runID": bson.NewObjectID(), "session": host, "role": model.RoleOrchestrator, "taskKey": "DEMO-1", "at": at, "endedAt": at, "done": true, "usd": 0.07, "state": strings.Repeat("waits ", 250)})
	}
	_, err = ses.Collection("orchestrator_runs").InsertMany(ctx, ticks)
	require.NoError(t, err)

	svc, err := service.New(&service.Config{Store: store, Facts: storage.NewFacts(ses), Events: storage.NewEvents(ses), Tasks: byKey, Sessions: sessions, Logger: zap.NewNop()})
	require.NoError(t, err)
	app := fiber.New()
	var reads *mg.OpStats
	app.Use(func(c fiber.Ctx) error {
		counted, stats := mg.WithOpStats(tenant.Set(c.Context(), owner))
		reads = stats
		c.SetContext(counted)
		return c.Next()
	})
	handlers.New(svc, projects, tasksvc.NewHandoffService(tasks, nil, nil, nil, zap.NewNop()), names).RegisterRoutes(app)
	card := func(t *testing.T) { // of the test that runs it: a subtest must not end its parent
		t.Helper()
		began := utc.Now()
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/projects/"+p.ID.Hex()+"/orchestrator", http.NoBody), dockertool.RequestLimit)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		t.Logf("latency %s, %d MongoDB commands %s", time.Since(began), reads.Ops(), reads.Time())
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, 20, strings.Count(string(body), "</span>builder</span>"))
		assert.Equal(t, 20, strings.Count(string(body), "</span>worker</span>"))
		assert.Equal(t, model.MaxSteps*service.LogPage+2, strings.Count(string(body), "to builder"), "the log, and the line about the last run")
	}
	// What it reads does not grow with the history: at most a few documents for each one it gets.
	// Unlike the time below this does not depend on how fast the machine is. Of the runs
	// of the day it reads a few for each review.
	for coll, each := range map[string]int64{"orchestrator_runs": 3, "agent_runs": 6, "tasks": 2, "agent_sessions": 2, "orchestrator_settings": 2} {
		t.Run("reads of "+coll, func(t *testing.T) {
			ops := mgtest.Profile(t, ses.Collection(coll).Database(), coll, func() { card(t) })
			require.NotEmpty(t, ops)
			for _, op := range ops {
				t.Logf("%+v", op)
				assert.LessOrEqual(t, max(op.DocsExamined, op.KeysExamined), each*op.Returned+10, op.Plan)
			}
		})
	}
	dockertool.WithinBudget(t, 80*time.Millisecond, func() { card(t) })
}
