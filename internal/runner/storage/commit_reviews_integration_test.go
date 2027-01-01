//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const reviewedSHA = "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d"

// reviewRuns adds runs that review something for one task, each a minute newer than the last.
func reviewRuns(t *testing.T) (context.Context, *storage.RunStorage, bson.ObjectID, func(model.Run, model.CommitReview) bson.ObjectID) {
	t.Helper()
	runs := storage.NewRunStorage(dockermongo.OwnDatabase(t))
	ctx, task, now, minute := tenant.Set(context.Background(), "alice"), bson.NewObjectID(), utc.Now(), 0
	return ctx, runs, task, func(r model.Run, job model.CommitReview) bson.ObjectID {
		t.Helper()
		minute++
		job.ReviewID = bson.NewObjectID()
		r.ID, r.TenantID, r.OwnerID, r.TaskID, r.TaskKey, r.Mode = bson.NewObjectID(), "alice", "alice", task, "DEMO-1", model.ModeAuto
		r.Lane, r.CommitReview, r.CreatedAt = model.CommitLane(job.ReviewID), &job, now.Add(time.Duration(minute-1000)*time.Minute)
		require.NoError(t, runs.Create(ctx, &r))
		return r.ID
	}
}

func ids(runs []*model.Run) []bson.ObjectID {
	out := []bson.ObjectID{}
	for _, r := range runs {
		out = append(out, r.ID)
	}
	return out
}

// Only the reviews of this commit that ended by themselves come back, however many
// other sessions the task had since.
func TestRunStorage_EndedReviews(t *testing.T) {
	ctx, runs, task, add := reviewRuns(t)
	sha := model.CommitReview{SHA: reviewedSHA}
	old := add(model.Run{State: model.RunFailed, SessionHigh: 3}, sha)
	add(model.Run{State: model.RunRunning, SessionHigh: 3}, sha)
	add(model.Run{State: model.RunCancelled, SessionHigh: 3}, sha)
	add(model.Run{State: model.RunFailed, SessionHigh: 3, CancelRequested: true}, sha)
	add(model.Run{State: model.RunCleaned, SessionHigh: 3, Limit: &model.LimitWait{At: utc.Now().Add(-24 * time.Hour), Until: utc.Now().Add(-time.Hour)}}, sha)
	short := add(model.Run{State: model.RunCleaned, SessionHigh: 3}, model.CommitReview{SHA: reviewedSHA[:8]}) // as a review was once started
	for i := range 55 {
		add(model.Run{State: model.RunCleaned, SessionHigh: 3}, model.CommitReview{SHA: fmt.Sprintf("%040x", i)})
		add(model.Run{State: model.RunCleaned, SessionHigh: 3}, model.CommitReview{Decision: bson.NewObjectID()})
		add(model.Run{State: model.RunCancelled, SessionHigh: 3}, sha)
	}
	for _, asked := range []string{reviewedSHA, reviewedSHA[:12]} {
		got, err := runs.EndedReviews(ctx, task, asked, 2)
		require.NoError(t, err)
		assert.Equal(t, []bson.ObjectID{short, old}, ids(got), asked)
	}
	all, err := runs.EndedReviews(ctx, task, reviewedSHA, 0)
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{short, old}, ids(all), "limit 0 is all of them")
	got, err := runs.EndedReviews(ctx, task, "5e6f7a8b", 2)
	require.NoError(t, err)
	assert.Empty(t, got, "another commit")
	got, err = runs.EndedReviews(ctx, bson.NewObjectID(), reviewedSHA, 2)
	require.NoError(t, err)
	assert.Empty(t, got, "another task")
	got, err = runs.EndedReviews(tenant.Set(ctx, "bob"), task, reviewedSHA, 2)
	require.NoError(t, err)
	assert.Empty(t, got, "another tenant")
}

// A run that failed before its agent began, for a reason that can be gone the next
// time, reviewed nothing.
func TestRunStorage_EndedReviews_AStartThatFailed(t *testing.T) {
	failed := -1
	for name, c := range map[string]struct {
		run   model.Run
		began bool
	}{
		"a start timeout":              {run: model.Run{State: model.RunCleaned, ExitCode: &failed, Reason: "attach keeper: context deadline exceeded"}},
		"a timeout before the agent":   {run: model.Run{State: model.RunCleaned, ExitCode: &failed, Reason: "context deadline exceeded"}},
		"nobody took it":               {run: model.Run{State: model.RunFailed, Reason: "its machine did not take it within 60 minutes"}},
		"its machine was lost":         {run: model.Run{State: model.RunFailed, KeeperSession: true, SessionID: "s1", Reason: "its computer went away"}},
		"it said nothing":              {model.Run{State: model.RunCleaned, SessionHigh: 9, Reason: "its session ended"}, true},
		"its machine was lost at work": {model.Run{State: model.RunFailed, SessionHigh: 9, Reason: "its computer went away"}, true},
		"a timeout at work":            {model.Run{State: model.RunCleaned, SessionHigh: 9, ExitCode: &failed, Reason: "context deadline exceeded"}, true},
		"a commit that is in no repo":  {model.Run{State: model.RunCleaned, ExitCode: &failed, Reason: "commit 1a2b3c4d is in no repo of the project"}, true},
		"a login that is gone":         {model.Run{State: model.RunCleaned, ExitCode: &failed, Reason: "attach keeper: not logged in"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, runs, task, add := reviewRuns(t)
			// Failed starts between two attempts take none of the two places asked for.
			job := model.CommitReview{SHA: reviewedSHA}
			first := add(c.run, job)
			add(model.Run{State: model.RunCleaned, ExitCode: &failed, Reason: "attach keeper: context deadline exceeded"}, job)
			second := add(c.run, job)
			add(model.Run{State: model.RunFailed, Reason: "its machine did not take it within 60 minutes"}, job)
			got, err := runs.EndedReviews(ctx, task, reviewedSHA, 2)
			require.NoError(t, err)
			if c.began {
				assert.Equal(t, []bson.ObjectID{second, first}, ids(got))
				return
			}
			assert.Empty(t, got)
		})
	}
}

// The runs of one decision comment, and of one text of the task, however many other
// reviews of the task came after. Another task or tenant gets none of them.
// A lost computer says nothing of the reviewer or the commit: it is no silent review.
func TestRunStorage_EndedReviews_ALostComputer(t *testing.T) {
	ctx, runs, task, add := reviewRuns(t)
	job := model.CommitReview{SHA: reviewedSHA}
	lost := model.Run{State: model.RunFailed, SessionHigh: 9, KeeperIssue: model.KeeperExpired, Reason: "its computer was lost"}
	add(lost, job)
	add(lost, job)
	got, err := runs.EndedReviews(ctx, task, reviewedSHA, 2)
	require.NoError(t, err)
	assert.Empty(t, got, "two lost computers")

	silent := add(model.Run{State: model.RunCleaned, SessionHigh: 9}, job)
	add(lost, job)
	got, err = runs.EndedReviews(ctx, task, reviewedSHA, 2)
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{silent}, ids(got), "one silent end, one lost after it")
}

func TestRunStorage_DecisionAndReadingRuns(t *testing.T) {
	ctx, runs, task, add := reviewRuns(t)
	asked := bson.NewObjectID()
	decided := []bson.ObjectID{add(model.Run{State: model.RunCleaned}, model.CommitReview{Decision: asked})}
	read := []bson.ObjectID{add(model.Run{State: model.RunCleaned}, model.CommitReview{Reading: bson.NewObjectID(), ReadHash: "text"})}
	add(model.Run{State: model.RunCleaned}, model.CommitReview{Decision: bson.NewObjectID()})
	add(model.Run{State: model.RunCleaned}, model.CommitReview{Reading: bson.NewObjectID(), ReadHash: "older text"})
	for range 60 {
		add(model.Run{State: model.RunCleaned}, model.CommitReview{SHA: reviewedSHA})
	}
	none := []bson.ObjectID{}
	for name, c := range map[string]struct {
		tenant        string
		task          bson.ObjectID
		decided, read []bson.ObjectID
	}{
		"its own":        {"alice", task, decided, read},
		"another task":   {"alice", bson.NewObjectID(), none, none},
		"another tenant": {"bob", task, none, none},
	} {
		got, err := runs.DecisionRuns(tenant.Set(ctx, c.tenant), c.task, asked, 50)
		require.NoError(t, err)
		assert.Equal(t, c.decided, ids(got), name)
		got, err = runs.ReadingRuns(tenant.Set(ctx, c.tenant), c.task, "text", 50)
		require.NoError(t, err)
		assert.Equal(t, c.read, ids(got), name)
	}
}
