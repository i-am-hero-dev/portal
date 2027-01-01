package service

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// Two starts at the limit at the same moment: both are refused and both name the one
// question, which is written once per back (as AskOnce does, by an id made from it). After
// the decision a start goes on.
func TestCommitReviews_TwoStartsAtTheLimit(t *testing.T) {
	s, d, _, _, in := commitSetup(t)
	now := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	d.machines[1].LastSeenAt = &now
	var mu sync.Mutex
	asked := map[bson.ObjectID]*taskmodel.Comment{}
	s.Decide = func(_ context.Context, _, about bson.ObjectID, text string) (*taskmodel.Comment, error) {
		mu.Lock()
		defer mu.Unlock()
		if c, ok := asked[about]; ok {
			return c, nil
		}
		asked[about] = &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorID: taskmodel.ReviewLimitAuthor, AuthorType: "agent", Body: text, CreatedAt: now}
		return asked[about], nil
	}
	var comments []*taskmodel.Comment
	for n := 1; n <= 4; n++ {
		sha := fmt.Sprintf("aaaaaaa%d", n)
		comments = append(comments,
			&taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentReport, CreatedAt: now.Add(time.Duration(2*n-60) * time.Minute), Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: []taskmodel.CommitRef{{SHA: sha}}}},
			&taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: now.Add(time.Duration(2*n-59) * time.Minute), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha}})
	}
	d.comments = map[bson.ObjectID][]*taskmodel.Comment{in.Task.ID: comments}
	ctx := tenant.Set(t.Context(), "alice")

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = s.Ready(ctx, in.Task, reviewedSHA) })
	}
	wg.Wait()
	require.Len(t, asked, 1, "one question")
	var ask *taskmodel.Comment
	for _, c := range asked {
		ask = c
	}
	for _, err := range errs {
		require.Error(t, err)
		assert.Contains(t, err.Error(), ask.ID.Hex())
	}

	answered := now.Add(time.Minute)
	yes := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorID: "t#codex-run-2", AuthorType: "agent", Body: "Agree", CreatedAt: answered}
	d.comments[in.Task.ID] = append(d.comments[in.Task.ID], ask, yes)
	in.Task.Questions = []taskmodel.Question{{Answer: "keep going", AnsweredWith: taskmodel.AnswerAgreed, AnsweredAt: &answered, Positions: []taskmodel.Position{{CommentID: ask.ID.Hex()}, {CommentID: yes.ID.Hex()}}}}
	assert.NoError(t, s.Ready(ctx, in.Task, reviewedSHA), "one decision releases it")
}
