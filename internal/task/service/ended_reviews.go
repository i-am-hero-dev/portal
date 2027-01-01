package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/utc"
)

// EndedReviews returns those of the reviews ids that were started and do not go on any
// more: by a verdict, dropped, replaced or expired. One that nobody here knows is left
// out, it may run in another workspace.
func (s *SearchQueryService) EndedReviews(ctx context.Context, ids []bson.ObjectID) ([]bson.ObjectID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	tasks, err := s.storage.FindStartedReviews(ctx, ids)
	if err != nil {
		return nil, err
	}
	now := utc.Now()
	var ended []bson.ObjectID
	for _, id := range ids {
		for _, t := range tasks {
			running := t.ReviewHold.ActiveAt(now) && t.ReviewHold.ID == id
			if t.StartedReviewSHA(id.Hex()) != "" && !running {
				ended = append(ended, id)
			}
		}
	}
	return ended, nil
}
