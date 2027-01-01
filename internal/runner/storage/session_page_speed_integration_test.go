//go:build integration

package storage_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstorage "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// All that the page of a long session reads from the database, with its messages
// and tool requests, stays within what a page may take. The page itself is timed
// in the handlers.
func TestSessionPage_ReadsOfALongSession(t *testing.T) {
	l := newEventLog(t)
	for i := int64(1); i <= 200; i++ { // the runner posts one event per request
		payload, err := json.Marshal(agent.Event{Kind: agent.EventText, Seq: i, Text: fmt.Sprintf("output-%03d", i)})
		require.NoError(t, err)
		l.publish(model.SessionEvent{Kind: string(agent.EventText), Key: fmt.Sprintf("h:%d", i), Seq: i, Payload: string(payload)})
	}
	for _, q := range []proto.CommandRequest{
		{Op: proto.CommandOpen, Keeper: "first"},
		{Op: proto.CommandEnqueue, ID: "m1", Kind: proto.CommandSteer, Text: "Keep the old prices", By: "alice", Expires: utc.Now().Add(time.Minute)},
	} {
		_, err := l.sessions.Commands(l.ctx, l.run, &q)
		require.NoError(t, err, q.Op)
	}
	now, machines := utc.Now(), storage.NewMongoStorage(l.db)
	require.NoError(t, machines.Create(l.ctx, &model.Runner{ID: *l.run.RunnerID, TenantID: "alice", LastSeenAt: &now}))
	tasks := taskstorage.NewMongoStorage(l.db, zap.NewNop())
	_, err := l.db.Collection("tasks").InsertOne(l.ctx, &taskmodel.Task{ID: l.run.TaskID, TenantID: "alice", Key: "DEMO-42"})
	require.NoError(t, err)
	var page model.SessionPage
	var sent []proto.SessionCommand
	dockertool.WithinBudget(t, 80*time.Millisecond, func() {
		run, err := l.runs.Get(l.ctx, "alice", l.run.ID)
		require.NoError(t, err)
		_, err = tasks.FindByID(l.ctx, run.TaskID)
		require.NoError(t, err)
		page, err = l.sessions.SessionPage(l.ctx, run, service.SessionWindow, nil)
		require.NoError(t, err)
		sent, _, err = l.sessions.SentCommands(l.ctx, run)
		require.NoError(t, err)
		_, err = l.runs.ListByTask(l.ctx, run.TaskID, 50)
		require.NoError(t, err)
		_, err = machines.FindActive(l.ctx)
		require.NoError(t, err)
		_, err = machines.FindByID(l.ctx, *run.RunnerID)
		require.NoError(t, err)
	})
	require.Len(t, page.Rows, service.SessionWindow)
	require.EqualValues(t, 151, page.Rows[0].Seq)
	require.Len(t, sent, 1)
}
