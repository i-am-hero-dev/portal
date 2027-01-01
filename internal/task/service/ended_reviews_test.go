package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

type startedReviews struct {
	task.SearchStorage
	tasks []*model.Task
}

func (s startedReviews) FindStartedReviews(context.Context, []bson.ObjectID) ([]*model.Task, error) {
	return s.tasks, nil
}

func TestEndedReviews(t *testing.T) {
	t.Parallel()
	done, running, expired, unknown := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	started := func(ids ...bson.ObjectID) (out []model.StartedReview) {
		for _, id := range ids {
			out = append(out, model.StartedReview{ID: id, SHA: "a1b2c3d"})
		}
		return out
	}
	s := &SearchQueryService{storage: startedReviews{tasks: []*model.Task{
		{StartedReviews: started(done, running), ReviewHold: &model.ReviewHold{ID: running, ExpiresAt: utc.Now().Add(time.Hour)}},
		{StartedReviews: started(expired), ReviewHold: &model.ReviewHold{ID: expired, ExpiresAt: utc.Now().Add(-time.Minute)}},
	}}}
	got, err := s.EndedReviews(t.Context(), []bson.ObjectID{done, running, expired, unknown})
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{done, expired}, got, "a running one and one nobody knows stay")
}
