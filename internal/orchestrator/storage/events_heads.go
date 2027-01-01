package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/gitsha"
)

// addHeads names on every event that asks for a review the last commit of each open pull
// request of its task. A task without one has none: its run reads the commit of the report.
func (e *Events) addHeads(ctx context.Context, projectID bson.ObjectID, events []model.Event) error {
	keys := []string{}
	for i := range events {
		if events[i].NeedsReview() && events[i].TaskKey != "" {
			keys = append(keys, events[i].TaskKey)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	recs, err := find[deliverymodel.Delivery](ctx, e.deliveries, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: fieldTaskKey, Value: bson.D{{Key: opIn, Value: keys}}}, {Key: "prs.state", Value: deliverymodel.PROpen},
	}, fieldTaskKey, "prs")
	if err != nil {
		return err
	}
	heads := map[string][]model.Head{}
	for i := range recs {
		for _, p := range recs[i].OwnPRs() {
			if gitsha.Full(p.HeadSHA) {
				heads[recs[i].TaskKey] = append(heads[recs[i].TaskKey], model.Head{SHA: p.HeadSHA, Pull: pullName(p)})
			}
		}
	}
	for i := range events {
		if events[i].NeedsReview() {
			events[i].Heads = heads[events[i].TaskKey]
		}
	}
	return nil
}
