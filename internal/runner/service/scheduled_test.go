package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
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

// HERO-286 S5: a scheduled run starts by itself only while the template
// asks for nothing beyond the owner's approval.
func TestScheduledBlock(t *testing.T) {
	tpl := proto.VerifyTemplate{Name: "jira-sync", Secrets: []string{"JIRA_TOKEN"}, Hosts: []string{"*.atlassian.net"}}
	s := &Runs{templates: tplList{tpl}}
	task := &taskmodel.Task{Key: "HERO-1",
		Tags:        []taskmodel.TagPair{{Key: "template", Value: "jira-sync"}},
		TagHistory:  []taskmodel.TagChange{{Key: "template", Value: "jira-sync", By: "repeat", At: utc.Now()}},
		RunApproval: &taskmodel.RunApproval{Template: "jira-sync", Secrets: []string{"JIRA_TOKEN"}, Hosts: []string{"*.atlassian.net"}},
	}
	assert.Empty(t, s.scheduledBlock(context.Background(), task))

	tpl.Secrets = append(tpl.Secrets, "SLACK_TOKEN")
	s.templates = tplList{tpl}
	assert.Contains(t, s.scheduledBlock(context.Background(), task), "not approved")

	assert.Equal(t, "no template: tag", s.scheduledBlock(context.Background(), &taskmodel.Task{Key: "HERO-2"}))
}

// schedStore is a RunStorage for queueDue: ListByTask answers from prior,
// Create keeps the run.
type schedStore struct {
	createOnlyStore
	prior map[bson.ObjectID]bool
}

func (s *schedStore) ListByTask(_ context.Context, id bson.ObjectID, _ int64) ([]*model.Run, error) {
	if s.prior[id] {
		return []*model.Run{{}}, nil
	}
	return nil, nil
}

type schedTasks struct {
	list     []*taskmodel.Task
	approved []string
}

func (f *schedTasks) ApproveRun(_ context.Context, id string, _ *taskmodel.RunApproval) error {
	f.approved = append(f.approved, id)
	return nil
}

func (f *schedTasks) ScheduledRunTasks(context.Context, time.Time, int64) ([]*taskmodel.Task, error) {
	return f.list, nil
}

// HERO-286 review: each occurrence gets one scheduled run; a task that had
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
	store := &schedStore{prior: map[bson.ObjectID]bool{ranBefore.ID: true}}
	s, err := NewRuns(RunConfig{Runs: store, Tasks: byID{fresh, ranBefore}, Available: availableYes{}, Workflows: noopWorkflows{}, Log: zap.NewNop()})
	require.NoError(t, err)
	tasks := &schedTasks{list: []*taskmodel.Task{fresh, ranBefore}}
	s.SetScheduled(tasks)
	s.SetTemplates(tplList{{Name: "jira-sync"}})

	s.queueDue(context.Background(), "alice")
	require.Len(t, store.created, 1)
	assert.Equal(t, "HERO-1", store.created[0].TaskKey)
	assert.True(t, store.created[0].Scheduled)
	assert.Empty(t, tasks.approved, "a scheduled run approves nothing")
}

type byID []*taskmodel.Task

func (b byID) GetByID(_ context.Context, id string) (*taskmodel.Task, error) {
	for _, t := range b {
		if t.ID.Hex() == id {
			return t, nil
		}
	}
	return nil, errors.New("no task")
}
