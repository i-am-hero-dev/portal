//go:build integration

package storage_test

import (
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// What a run may expect of the author of a commit that was sent back: a closed one, or one
// that is out of reach and silent, is gone; one out of reach for a moment is not free. The
// task that is handed to its author does not make it busy, and an assignment that ran out
// is no refusal.
func (s *AuthorSuite) TestBacks_HowTheAuthorIs() {
	now := utc.Now().Truncate(time.Millisecond)
	sha := strings.Repeat("a", 40)
	handed := func(expires time.Duration) *taskmodel.Assignment {
		return &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "one", AssignedAt: now.Add(-30 * time.Minute), ExpiresAt: now.Add(expires)}
	}
	for name, tc := range map[string]struct {
		session    bson.M
		assignment *taskmodel.Assignment
		want       model.AuthorState
	}{
		"free":                      {want: model.AuthorFree},
		"closed":                    {session: bson.M{"closed": true}, want: model.AuthorGone},
		"out of reach for a moment": {session: bson.M{"deliveryProblem": "x"}, want: model.AuthorBusy},
		"out of reach and silent":   {session: bson.M{"deliveryProblem": "x", "lastEventAt": now.Add(-16 * time.Minute)}, want: model.AuthorGone},
		"the task waits for it":     {assignment: handed(time.Hour), want: model.AuthorFree},
		"its assignment ran out":    {assignment: handed(-time.Second), want: model.AuthorFree},
	} {
		s.Run(name, func() {
			tid, ctx := s.tenant()
			insert := func(coll string, doc any) {
				_, err := s.ses.Collection(coll).InsertOne(ctx, doc)
				s.Require().NoError(err)
			}
			task := bson.NewObjectID()
			insert("tasks", &taskmodel.Task{ID: task, TenantID: tid, Key: "DEMO-1", Status: taskmodel.StatusInProgress, Assignment: tc.assignment})
			insert("agent_session_tasks", bson.M{"tenantID": tid, "sessionID": "one", "taskID": task, "from": now.Add(-3 * time.Hour), "to": now.Add(-2 * time.Hour)})
			insert("task_comments", &taskmodel.Comment{
				ID: bson.NewObjectID(), TenantID: tid, TaskID: task, CreatedAt: now.Add(-150 * time.Minute),
				Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: []taskmodel.CommitRef{{SHA: sha[:9]}}},
			})
			insert("task_comments", &taskmodel.Comment{
				ID: bson.NewObjectID(), TenantID: tid, TaskID: task, CreatedAt: now.Add(-time.Hour),
				Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha},
			})
			row := bson.M{"tenantID": tid, "sessionID": "one", "endedAt": now.Add(-time.Hour), "lastEventAt": now, "channelSeenAt": now.Add(time.Minute)}
			for k, v := range tc.session {
				row[k] = v
			}
			insert("agent_sessions", row)

			got, err := storage.NewEvents(s.ses).Backs(ctx, []bson.ObjectID{task}, []string{"one"}, now)
			s.Require().NoError(err)
			s.Require().NotNil(got[task])
			s.Equal(tc.want, got[task].State)
			s.False(got[task].Declined)
		})
	}
}
