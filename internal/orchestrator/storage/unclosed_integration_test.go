//go:build integration

package storage_test

import (
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The commit that a task reports can be in the delivery record of another task, as one
// merge that carries both. With its ok the task waits for nothing: it is named to be closed.
func (s *AuthorSuite) TestStuck_AnOkWhoseCommitIsOnTheRecordOfAnotherTask() {
	tid, ctx := s.tenant()
	now, project, sha := utc.Now().Truncate(time.Millisecond), bson.NewObjectID(), strings.Repeat("b", 40)
	at := now.Add(-3 * time.Hour)
	insert := func(coll string, doc any) {
		_, err := s.ses.Collection(coll).InsertOne(ctx, doc)
		s.Require().NoError(err)
	}
	put := func(key, status string) bson.ObjectID {
		id := bson.NewObjectID()
		insert("tasks", &taskmodel.Task{
			ID: id, TenantID: tid, ProjectID: project, Key: key, Title: "Do " + key, Status: status, CreatedAt: at.Add(-time.Hour), UpdatedAt: at,
			StatusHistory: []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: status, ChangedAt: at}},
		})
		return id
	}
	insert("projects", bson.M{"_id": project, "tenantID": tid, "name": "Demo", "key": "DEMO", "status": "active"})
	mine, other := put("DEMO-20", taskmodel.StatusReview), put("DEMO-30", taskmodel.StatusDone)
	comment := func(when time.Time, c taskmodel.Comment) {
		c.ID, c.TenantID, c.TaskID, c.CreatedAt = bson.NewObjectID(), tid, mine, when
		insert("task_comments", &c)
	}
	comment(at, taskmodel.Comment{Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: []taskmodel.CommitRef{{SHA: sha}}}})
	stuck := func() map[string]model.Event {
		events, err := storage.NewEvents(s.ses).Stuck(ctx, &orchestrator.StuckQuery{ProjectID: project, ProjectKey: "DEMO", At: now.Add(time.Hour)})
		s.Require().NoError(err)
		out := map[string]model.Event{}
		for i := range events {
			out[events[i].TaskKey] = events[i]
		}
		return out
	}
	insert("task_deliveries", bson.M{
		"tenantID": tid, "projectID": project, "taskID": other, "taskKey": "DEMO-30", "updatedAt": now,
		"commits": bson.A{bson.M{"repo": "acme/shop", "sha": sha, "onDefault": true, "at": at}},
	})
	s.Equal(model.EventUnreviewed, stuck()["DEMO-20"].Kind, "nobody has said ok yet")
	comment(at.Add(time.Minute), taskmodel.Comment{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: sha}})
	got := stuck()["DEMO-20"]
	s.Equal(model.EventUnclosed, got.Kind)
	s.Empty(got.Detail, "nothing is missing")
}
