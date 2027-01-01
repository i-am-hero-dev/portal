package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
)

// filingPending reports whether a finding of an earlier round is not filed yet: no new
// round starts then. The records are written with the end of a round, and a walking round
// refuses a start by itself, so none can appear between this look and the new round.
func (s *Rounds) filingPending(ctx context.Context, epicID bson.ObjectID) (bool, error) {
	records, err := s.Store.Unsettled(ctx, epicID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(records, func(f model.Filing) bool { return f.State == model.FilingPending }), nil
}
