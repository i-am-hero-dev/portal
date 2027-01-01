package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// The back that fills the limit asks by itself: nobody has to start a review first.
func TestAskAfterBack(t *testing.T) {
	s, d, _, _, in := commitSetup(t)
	now := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	var asked []bson.ObjectID
	s.Decide = func(_ context.Context, _, about bson.ObjectID, _ string) (*taskmodel.Comment, error) {
		asked = append(asked, about)
		return &taskmodel.Comment{ID: bson.NewObjectID()}, nil
	}
	var backs []*taskmodel.Comment
	for i := range 4 {
		backs = append(backs, &taskmodel.Comment{ID: bson.NewObjectID(), AuthorID: "t#codex-run-1", CreatedAt: now.Add(time.Duration(i-10) * time.Minute),
			Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: fmt.Sprintf("aaaaaaa%d", i)}})
	}
	var found error
	on := s.AskOnComment(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return in.Task, found })
	said := func(kind string) error {
		data := fmt.Sprintf(`{"taskID":%q,"type":%q}`, in.Task.ID.Hex(), kind)
		return on(t.Context(), &eventmodel.Event{TenantID: "alice", Data: []byte(data)})
	}
	d.comments = map[bson.ObjectID][]*taskmodel.Comment{in.Task.ID: backs[:3]}
	require.NoError(t, said(taskmodel.CommentReview))
	d.comments[in.Task.ID] = backs
	require.NoError(t, said(taskmodel.CommentProgress))
	assert.Empty(t, asked, "three backs, and a comment that is no review")

	require.NoError(t, said(taskmodel.CommentReview))
	assert.Equal(t, []bson.ObjectID{backs[3].ID}, asked)

	found = errors.New("mongo is away")
	require.ErrorIs(t, said(taskmodel.CommentReview), found, "the event comes again")
	found = task.ErrTaskNotFound
	require.NoError(t, said(taskmodel.CommentReview))
	assert.Len(t, asked, 1)
}
