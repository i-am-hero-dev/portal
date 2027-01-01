package main

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/tierrefresh"
)

// registerTierRefresh registers the background reads of the repos' tier.yaml
// and their daily schedule. Like auto-merge, whose tier service it uses, it is
// off without the GitHub App key.
func registerTierRefresh(ctx context.Context, w worker.Worker, tc client.Client, queue string, uses tierrefresh.Uses, tiers tierrefresh.Tiers, waker *automerge.Waker, log *zap.Logger) error {
	tierrefresh.Register(w, &tierrefresh.Activity{
		Uses: uses, Tiers: tiers, Start: tierrefresh.NewStarter(tc, queue).Start, Wake: waker.Wake, Log: log.Named("tierrefresh"),
	})
	log.Info("tier refresh workflows registered")
	return tierrefresh.EnsureSchedule(ctx, tc, queue)
}

// tiersChanged wakes the open pages of a project whose tier file says something
// new; a lost event only delays a page.
func tiersChanged(pub event.Publisher, log *zap.Logger) func(context.Context, string, bson.ObjectID) {
	return func(ctx context.Context, tenantID string, projectID bson.ObjectID) {
		e, err := eventmodel.NewEvent(live.TiersChangedTopic, tenantID, "tier-refresh", map[string]string{"projectID": projectID.Hex()})
		if err == nil {
			err = pub.Publish(ctx, e)
		}
		if err != nil {
			log.Warn("announce tier change", zap.String("project_id", projectID.Hex()), zap.Error(err))
		}
	}
}
