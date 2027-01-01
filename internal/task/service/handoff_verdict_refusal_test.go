package service

import (
	"context"
	"strings"
	"testing"
	"time"

	servicemocks "iamhero.dev/internal/task/service/mocks"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A commit that has its verdict is not read again. Codex may read it when the review asked
// of it was given up and it said nothing since, and nobody starts beside a review.
func TestStartReview_RefusedByAVerdictOrAReview(t *testing.T) {
	sha := strings.Repeat("a", 40)
	givenUp := time.Date(2026, 1, 2, 3, 30, 0, 0, time.UTC)
	said := func(minute int, author string) *model.Comment {
		return &model.Comment{ID: bson.NewObjectID(), AuthorID: "t#" + author, CreatedAt: givenUp.Add(time.Duration(minute) * time.Minute), Review: &model.Review{Verdict: model.ReviewOK, SHA: sha}}
	}
	running := &model.ReviewHold{ID: bson.NewObjectID(), SHA: sha, Reviewer: "Opus", StartedAt: utc.Now(), ExpiresAt: utc.Now().Add(time.Hour)}
	for name, tc := range map[string]struct {
		hold    *model.ReviewHold
		said    []*model.Comment
		byCodex bool
		refused error
		says    string
	}{
		"a review is in progress":             {hold: running, refused: task.ErrReviewInProgress, says: "Opus reads aaaaaaaa"},
		"another model after an ok":           {said: []*model.Comment{said(-1, "s1")}, refused: task.ErrAlreadyReviewed, says: "has a verdict (ok)"},
		"Codex after the ok of another model": {said: []*model.Comment{said(1, "s1")}, byCodex: true},
		"Codex after its own early ok":        {said: []*model.Comment{said(-1, "codex-1")}, byCodex: true},
		"Codex after its ok since":            {said: []*model.Comment{said(1, "codex-1")}, byCodex: true, refused: task.ErrAlreadyReviewed, says: "has a verdict (ok)"},
	} {
		t.Run(name, func(t *testing.T) {
			held := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", ReviewHold: tc.hold}
			storage, verdicts, pub := mocks.NewHandoffStorage(t), servicemocks.NewCommitVerdicts(t), eventmocks.NewPublisher(t)
			storage.EXPECT().FindByID(mock.Anything, held.ID).Return(held, nil)
			if tc.hold == nil {
				verdicts.EXPECT().FindReviewVerdicts(mock.Anything, []bson.ObjectID{held.ID}).Return(tc.said, nil)
			}
			if tc.refused == nil {
				storage.EXPECT().SetReviewHold(mock.Anything, held.ID, mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Once()
				pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil)
			}
			s := NewHandoffService(storage, verdicts, pub, nil, zap.NewNop())
			r, err := s.StartReview(commentTestCtx(), held.ID.Hex(), &task.ReviewStartInput{
				SHA: sha, Reviewer: "Codex", ByCodex: tc.byCodex,
				CodexNeeded: func(context.Context) (bool, time.Time, error) { return true, givenUp, nil },
			})
			if tc.refused == nil {
				require.NoError(t, err)
				assert.Equal(t, sha, r.SHA)
				return
			}
			require.ErrorIs(t, err, tc.refused)
			assert.Contains(t, err.Error(), tc.says)
		})
	}
}
