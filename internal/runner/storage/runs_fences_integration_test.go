//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A review of a commit goes only to a runner that knows all that it asks for.
func TestRunStorage_OldestQueuedCommitReviews(t *testing.T) {
	runs, ctx, now := runsOnOwnDatabase(t), context.Background(), utc.Now()
	all := []string{model.SessionPipeline, model.CodexCommits, model.CodexBriefs, model.CodexDecisions, model.CodexReadings, model.ReportReviews}
	for name, c := range map[string]struct {
		job   model.CommitReview
		needs string
	}{
		"plain":    {model.CommitReview{SHA: "1a2b3c4d"}, model.CodexCommits},
		"brief":    {model.CommitReview{SHA: "1a2b3c4d", Brief: "measure"}, model.CodexBriefs},
		"decision": {model.CommitReview{Decision: bson.NewObjectID()}, model.CodexDecisions},
		"reading":  {model.CommitReview{Reading: bson.NewObjectID()}, model.CodexReadings},
		"report":   {model.CommitReview{Report: bson.NewObjectID()}, model.ReportReviews},
	} {
		t.Run(name, func(t *testing.T) {
			r := queuedRun(now)
			r.CommitReview = &c.job
			require.NoError(t, runs.Create(ctx, r))
			without := []string{}
			for _, p := range all {
				if p != c.needs {
					without = append(without, p)
				}
			}
			take := func(pipelines []string) (*model.Run, error) {
				return runs.OldestQueued(ctx, "alice", "alice", bson.NewObjectID(), nil, pipelines, false, false)
			}
			_, err := take(without)
			require.ErrorIs(t, err, runner.ErrRunNotFound)
			got, err := take(all)
			require.NoError(t, err)
			require.Equal(t, r.ID, got.ID)
			require.NoError(t, runs.Set(ctx, "alice", r.ID, bson.D{{Key: "state", Value: model.RunCancelled}, {Key: "live", Value: false}}))
		})
	}
}

// What a report may not write: the keeper's trouble without a kept session,
// deliveries after the task stop, and anything after the session was handed back.
func TestRunStorage_ReportFences(t *testing.T) {
	runs, ctx, now := runsOnOwnDatabase(t), context.Background(), utc.Now()
	r, me := queuedRun(now), bson.NewObjectID()
	require.NoError(t, runs.Create(ctx, r))
	_, err := runs.Lease(ctx, "alice", r.ID, me, "studio", 0, now)
	require.NoError(t, err)
	report := func(set ...bson.E) (*model.Run, error) { return runs.UpdateByRunner(ctx, "alice", r.ID, me, set) }
	issue := bson.E{Key: "keeperIssue", Value: model.KeeperLost}

	_, err = report(issue)
	require.ErrorIs(t, err, runner.ErrRunNotFound, "no kept session")
	require.NoError(t, runs.Set(ctx, "alice", r.ID, bson.D{{Key: "keeperSession", Value: true}, {Key: "lastBeatAt", Value: now}, {Key: "sessionID", Value: "one"}}))
	_, err = report(issue, bson.E{Key: "sessionID", Value: "other"})
	require.ErrorIs(t, err, runner.ErrRunNotFound, "of another session")
	_, err = report(issue, bson.E{Key: "sessionID", Value: "one"})
	require.NoError(t, err)

	require.NoError(t, runs.Set(ctx, "alice", r.ID, bson.D{{Key: "taskStop", Value: true}}))
	_, err = report(bson.E{Key: "deliveries", Value: []model.Delivery{}})
	require.ErrorIs(t, err, runner.ErrRunNotFound)

	kept, err := report(bson.E{Key: model.KeptField, Value: true})
	require.NoError(t, err)
	require.EqualValues(t, 1, kept.LeaseEpoch)
	_, err = report(bson.E{Key: "reason", Value: "late"})
	require.ErrorIs(t, err, runner.ErrStaleEpoch)
}

// The reviews of one report are counted apart from those of commits and of other reports.
func TestRunStorage_ReportRuns(t *testing.T) {
	runs, ctx, now := runsOnOwnDatabase(t), context.Background(), utc.Now()
	task, report := bson.NewObjectID(), bson.NewObjectID()
	add := func(job model.CommitReview) bson.ObjectID {
		r := queuedRun(now)
		code := 1
		r.TaskID, r.CommitReview, r.State, r.ExitCode = task, &job, model.RunFailed, &code
		require.NoError(t, runs.Create(ctx, r))
		return r.ID
	}
	want := add(model.CommitReview{Report: report})
	add(model.CommitReview{Report: bson.NewObjectID()})
	add(model.CommitReview{SHA: "1a2b3c4d"})

	got, err := runs.ReportRuns(tenant.Set(ctx, "alice"), task, report, 5)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, want, got[0].ID)
}
