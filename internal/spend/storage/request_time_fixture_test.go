//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/internal/spend/storage"
	"iamhero.dev/pkg/mg"
)

// A busy week of one tenant: claims per session, answers per session, 700 tasks, 3600 hour
// rows and 2850 runs. A claim is a task a session held; 10000 answers is the most one keeps.
var (
	claims  = []int{630, 400, 380, 220, 220, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100}
	answers = []int{10000, 10000, 9600, 8000, 7700, 5500, 5000, 4500, 3700, 3100, 1200, 800, 700, 550, 500, 400, 100, 60}
)

const (
	weekTasks = 700
	hourRows  = 3600
	runRows   = 2850
)

func insert[T any](ctx context.Context, t *testing.T, ses *mg.Session, collection string, docs []T) {
	t.Helper()
	_, err := ses.Collection(collection).InsertMany(ctx, docs)
	require.NoError(t, err)
}

// seedWeek stores the week for tenant u1; each claim starts where the one before it in its
// session ends.
func seedWeek(ctx context.Context, t *testing.T, ses *mg.Session, tasks []bson.ObjectID, projectID bson.ObjectID, from time.Time) {
	t.Helper()
	require.NoError(t, eventstore.NewMongoStorage(ses).EnsureIndexes(ctx))
	require.NoError(t, runnerstore.NewRunStorage(ses).EnsureIndexes(ctx))
	require.NoError(t, storage.NewHourStorage(ses).EnsureIndexes(ctx))
	var intervals []eventmodel.Interval
	var transcripts []eventmodel.Transcript
	for s, size := range claims {
		session, at := fmt.Sprintf("s%d", s), from
		for range size {
			to := at.Add(10 * time.Minute)
			task := tasks[len(intervals)%len(tasks)]
			intervals = append(intervals, eventmodel.Interval{ID: bson.NewObjectID(), TenantID: "u1", SessionID: session, TaskID: task, TaskKey: "DEMO-1", From: at, To: &to})
			at = to
		}
		usage := make([]eventmodel.UsageEntry, answers[s])
		for i := range usage {
			usage[i] = eventmodel.UsageEntry{At: from.Add(time.Duration(i) * time.Second), Model: "claude-sonnet-5-6", Tokens: eventmodel.Tokens{In: 10, Out: 500, CacheRead: 90000}}
		}
		transcripts = append(transcripts, eventmodel.Transcript{TenantID: "u1", SessionID: session, StartedAt: from, LastAt: at, Usage: usage, UsageKnown: true})
	}
	insert(ctx, t, ses, "agent_session_tasks", intervals)
	insert(ctx, t, ses, "agent_transcripts", transcripts)

	models := []eventmodel.ModelTokens{{Model: "claude-sonnet-5-6", Tokens: eventmodel.Tokens{In: 10, Out: 500}, Answers: 3, USD: 0.2, Priced: true}}
	hours := make([]bson.M, hourRows)
	for i := range hours {
		hours[i] = bson.M{"tenantID": "u1", "projectID": projectID, "taskID": tasks[i%len(tasks)], "hour": from.Add(time.Duration(i) * time.Minute),
			"source": fmt.Sprintf("%ss%d-%d", model.SessionSource, i%len(claims), i), "usd": 0.2, "models": models}
	}
	insert(ctx, t, ses, "spend_hours", hours)
	runs := make([]runnermodel.Run, runRows)
	for i := range runs {
		runs[i] = runnermodel.Run{ID: bson.NewObjectID(), TenantID: "u1", TaskID: tasks[i%len(tasks)], TaskKey: "DEMO-1", Mode: "auto", CreatedAt: from,
			Steps: []runnermodel.RunStep{{Name: "plan"}, {Name: "build"}, {Name: "review"}}}
	}
	insert(ctx, t, ses, "agent_runs", runs)
	require.NoError(t, storage.NewHourStorage(ses).SetMark(ctx, "sessions", model.Mark{At: from.AddDate(0, 0, 7), Failed: []model.FailedSource{}}))
}
