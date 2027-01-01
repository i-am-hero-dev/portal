package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestScheduleClock(t *testing.T) {
	var c scheduleClock
	now := utc.Now()
	assert.True(t, c.due("t1", now))
	assert.False(t, c.due("t1", now.Add(30*time.Second)))
	assert.True(t, c.due("t2", now), "per tenant")
	assert.True(t, c.due("t1", now.Add(scheduleEvery)))
}

// A scheduled run starts by itself only while the template
// asks for nothing beyond the owner's approval.
func TestScheduledBlock(t *testing.T) {
	tpl := proto.VerifyTemplate{Name: "jira-sync", Secrets: []string{"JIRA_TOKEN"}, Hosts: []string{"*.atlassian.net"}}
	s := &Runs{templates: templates(t, tpl)}
	task := &taskmodel.Task{Key: "HERO-1",
		Tags:        []taskmodel.TagPair{{Key: "template", Value: "jira-sync"}},
		TagHistory:  []taskmodel.TagChange{{Key: "template", Value: "jira-sync", By: "repeat", At: utc.Now()}},
		RunApproval: &taskmodel.RunApproval{Template: "jira-sync", Secrets: []string{"JIRA_TOKEN"}, Hosts: []string{"*.atlassian.net"}},
	}
	assert.Empty(t, s.scheduledBlock(context.Background(), task))

	tpl.Secrets = append(tpl.Secrets, "SLACK_TOKEN")
	s.templates = templates(t, tpl)
	assert.Contains(t, s.scheduledBlock(context.Background(), task), "not approved")

	assert.Equal(t, "no template: tag", s.scheduledBlock(context.Background(), &taskmodel.Task{Key: "HERO-2"}))
}

// scheduled keeps which runs the scheduled tasks were approved for, and by whom.
type scheduled struct {
	mock     *svcmocks.ScheduledTasks
	approved []string
	by       []string
}

func newScheduled(t *testing.T, due ...*taskmodel.Task) *scheduled {
	t.Helper()
	f := &scheduled{mock: svcmocks.NewScheduledTasks(t)}
	f.mock.EXPECT().ApproveRun(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string, a *taskmodel.RunApproval) error {
		f.approved, f.by = append(f.approved, id), append(f.by, a.By)
		return nil
	}).Maybe()
	f.mock.EXPECT().ScheduledRunTasks(mock.Anything, mock.Anything, mock.Anything).Return(due, nil).Maybe()
	return f
}

// Each occurrence gets one scheduled run; a task that had
// a run (say a failed one) is not queued again every minute. A scheduled
// run never records an approval of its own.
func TestQueueDue_OncePerOccurrence(t *testing.T) {
	mk := func(key string) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: key,
			Tags:        []taskmodel.TagPair{{Key: "agent"}, {Key: "template", Value: "jira-sync"}},
			TagHistory:  []taskmodel.TagChange{{Key: "template", Value: "jira-sync", By: "repeat", At: utc.Now()}},
			RunApproval: &taskmodel.RunApproval{Template: "jira-sync"}}
	}
	fresh, ranBefore := mk("HERO-1"), mk("HERO-2")
	store := newCreatedRuns(t)
	store.store.EXPECT().ListByTask(mock.Anything, fresh.ID, mock.Anything).Return(nil, nil)
	store.store.EXPECT().ListByTask(mock.Anything, ranBefore.ID, mock.Anything).Return([]*model.Run{{}}, nil)
	byID := svcmocks.NewTasks(t)
	byID.EXPECT().GetByID(mock.Anything, fresh.ID.Hex()).Return(fresh, nil)
	s, err := NewRuns(RunConfig{Runs: store.store, Tasks: byID, Available: availableTasks(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	tasks := newScheduled(t, fresh, ranBefore)
	s.SetScheduled(tasks.mock)
	s.SetTemplates(templates(t, proto.VerifyTemplate{Name: "jira-sync"}))

	s.queueDue(context.Background(), "alice")
	require.Len(t, store.created, 1)
	assert.Equal(t, "HERO-1", store.created[0].TaskKey)
	assert.True(t, store.created[0].Scheduled)
	assert.Empty(t, tasks.approved, "a scheduled run approves nothing")
}

// A start by an orchestrator is not the owner's yes to what the template gets.
func TestApprove_NotForAnOrchestratorsRun(t *testing.T) {
	tasks := newScheduled(t)
	s := &Runs{scheduled: tasks.mock, timeFn: utc.Now}
	r := &model.Run{TenantID: "alice", TaskID: bson.NewObjectID(), Mode: model.ModeAuto, Template: "jira-sync", Orchestration: model.Orchestration{Slot: "executor-1"}}
	s.approve(context.Background(), r)
	assert.Empty(t, tasks.approved)
	r.Slot = ""
	s.approve(context.Background(), r)
	assert.Len(t, tasks.approved, 1)
}
