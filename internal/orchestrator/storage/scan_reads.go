package storage

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	scanmodel "iamhero.dev/internal/secscan/model"
)

// addReads adds what the models of the security scan of a project cost on the day that
// begins at from. They count as reviews, though no run stands for them.
func (f *Facts) addReads(ctx context.Context, projectID bson.ObjectID, spent *model.Spent, from, recent time.Time) error {
	reads, err := find[scanmodel.Read](ctx, f.reads, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "calls.at", Value: bson.D{{Key: opGte, Value: from}}},
	}, "calls")
	if err != nil {
		return err
	}
	to := from.AddDate(0, 0, 1)
	for i := range reads {
		for _, c := range reads[i].Calls {
			if c.At.Before(from) || !c.At.Before(to) {
				continue
			}
			spent.USD += c.USD
			spent.UnpricedTokens += c.Unpriced
			if !c.At.Before(recent) {
				spent.Recent += c.USD
			}
		}
	}
	return nil
}
