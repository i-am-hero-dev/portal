//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestBacks(t *testing.T) {
	s := newHand(t)
	now := s.now.Truncate(time.Millisecond)
	s.open("one", nil)
	s.open("two", bson.M{"taskID": bson.NewObjectID()})
	put := func(key, status string, last string) *taskmodel.Task {
		k := s.todo(key, status)
		s.written(k, "one", firstCommit, now.Add(-3*time.Hour))
		s.written(k, "two", fixCommit, now.Add(-2*time.Hour))
		s.insert("agent_session_tasks", bson.M{"tenantID": s.tenant, "sessionID": "reader", "taskID": k.ID, "from": now.Add(-119 * time.Minute), "review": true})
		if last != "" {
			s.verdict(k, taskmodel.ReviewBack, last, now.Add(-time.Hour))
		}
		return k
	}
	refused := func(k *taskmodel.Task, session string, at time.Time) {
		_, err := s.ses.Collection("tasks").UpdateOne(s.ctx, bson.M{"_id": k.ID}, bson.M{"$push": bson.M{"refusals": taskmodel.Refusal{SessionID: session, At: at}}})
		require.NoError(t, err)
	}
	first, fix := put("DEMO-41", taskmodel.StatusInProgress, firstCommit), put("DEMO-42", taskmodel.StatusTodo, fixCommit)
	none, ok := put("DEMO-43", taskmodel.StatusTodo, ""), put("DEMO-44", taskmodel.StatusTodo, fixCommit)
	s.verdict(ok, taskmodel.ReviewOK, fixCommit, now.Add(-30*time.Minute))
	again, inReview := put("DEMO-45", taskmodel.StatusTodo, fixCommit), put("DEMO-46", taskmodel.StatusReview, fixCommit)
	s.written(again, "one", strings.Repeat("c", 40), now.Add(-40*time.Minute))
	unknown := s.todo("DEMO-47", taskmodel.StatusTodo)
	s.verdict(unknown, taskmodel.ReviewBack, fixCommit, now.Add(-time.Hour))
	tried := put("DEMO-48", taskmodel.StatusTodo, fixCommit)
	s.insert("agent_session_tasks", bson.M{"tenantID": s.tenant, "sessionID": "two", "taskID": tried.ID, "from": now.Add(-50 * time.Minute), "to": now.Add(-45 * time.Minute)})

	stale := s.todo("DEMO-49", taskmodel.StatusTodo) // who wrote the fix left no interval
	s.written(stale, "one", firstCommit, now.Add(-3*time.Hour))
	s.insert("task_comments", &taskmodel.Comment{ID: bson.NewObjectID(), TenantID: s.tenant, TaskID: stale.ID, CreatedAt: now.Add(-2 * time.Hour), Report: &taskmodel.Report{Commits: []taskmodel.CommitRef{{SHA: fixCommit}}}})
	s.verdict(stale, taskmodel.ReviewBack, fixCommit, now.Add(-time.Hour))
	taken := put("DEMO-50", taskmodel.StatusTodo, firstCommit)
	s.insert("agent_session_tasks", bson.M{"tenantID": s.tenant, "sessionID": "two", "taskID": taken.ID, "from": now.Add(-50 * time.Minute), "to": now.Add(-45 * time.Minute)})

	refused(first, "one", now.Add(-time.Hour)) // before the back, or at the same moment
	gaveBack := put("DEMO-61", taskmodel.StatusTodo, fixCommit)
	refused(gaveBack, "two", now.Add(-2*time.Minute))
	refused(gaveBack, "one", now.Add(-time.Minute)) // who got it next
	other := put("DEMO-62", taskmodel.StatusTodo, fixCommit)
	refused(other, "one", now.Add(-time.Minute))

	ids := []bson.ObjectID{first.ID, fix.ID, none.ID, ok.ID, again.ID, inReview.ID, unknown.ID, tried.ID, stale.ID, taken.ID, gaveBack.ID, other.ID}
	got, err := s.events.Backs(s.ctx, ids, []string{"one", "two"}, now)
	require.NoError(t, err)
	at := now.Add(-time.Hour)
	require.Len(t, got, 6)
	assert.True(t, got[gaveBack.ID].Declined)
	assert.False(t, got[other.ID].Declined, "somebody else refused it")
	assert.True(t, got[taken.ID].Declined, "another session went on with it")
	assert.Equal(t, &model.Back{SessionID: "one", At: at, State: model.AuthorFree}, got[first.ID], "the commit that was read, not the last one")
	assert.Equal(t, &model.Back{SessionID: "two", At: at, State: model.AuthorBusy}, got[fix.ID])
	assert.Equal(t, &model.Back{SessionID: "two", At: at, State: model.AuthorBusy, Declined: true}, got[tried.ID])

	got, err = s.events.Backs(s.ctx, ids[:2], []string{"one"}, now)
	require.NoError(t, err)
	assert.Equal(t, model.AuthorGone, got[fix.ID].State, "it gets no tasks in the project")
}
