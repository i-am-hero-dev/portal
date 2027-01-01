// Package main — spend_hours.go registers the hourly spend roll-up: every
// minute the sessions and runs that changed are summed by task and hour, and
// the chart of the project page reads the stored rows. Every ten minutes the
// done tasks of each tier are counted into the cost estimate of new tasks.
package main

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	runnerstore "iamhero.dev/internal/runner/storage"
	spendsvc "iamhero.dev/internal/spend/service"
	spendstore "iamhero.dev/internal/spend/storage"
	spendtemporal "iamhero.dev/internal/spend/temporal"
	"iamhero.dev/pkg/mg"
)

// spendAnnouncer wakes the open pages of a project; a lost event only delays a page.
type spendAnnouncer struct {
	pub event.Publisher
	log *zap.Logger
}

// SpendChanged implements spend.Announcer.
func (a spendAnnouncer) SpendChanged(ctx context.Context, tenantID string, projectID bson.ObjectID) {
	e, err := eventmodel.NewEvent(live.SpendChangedTopic, tenantID, "spend-hours", map[string]string{"projectID": projectID.Hex()})
	if err == nil {
		err = a.pub.Publish(ctx, e)
	}
	if err != nil {
		a.log.Warn("announce spend change", zap.String("project_id", projectID.Hex()), zap.Error(err))
	}
}

func wireSpendHours(ctx context.Context, w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, pub event.Publisher, log *zap.Logger) error {
	store := spendstore.NewHourStorage(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return err
	}
	spendtemporal.Register(w, spendsvc.NewRollup(store, runnerstore.NewRunStorage(ses), eventstore.NewMongoStorage(ses), spendAnnouncer{pub, log}, log.Named("spend")))
	if err := spendtemporal.EnsureSchedule(ctx, c, cfg.Temporal.TaskQueue); err != nil {
		return err
	}
	estimates := spendstore.NewEstimateStorage(ses)
	if err := estimates.EnsureIndexes(ctx); err != nil {
		return err
	}
	events := eventstore.NewMongoStorage(ses)
	totals := spendsvc.NewTotals(runnerstore.NewRunStorage(ses), eventsvc.NewCoverage(events, events), store)
	spendtemporal.RegisterEstimates(w, spendsvc.NewEstimator(estimates, totals))
	if err := spendtemporal.EnsureEstimatesSchedule(ctx, c, cfg.Temporal.TaskQueue); err != nil {
		return err
	}
	log.Info("spend by hour and cost estimates registered")
	return nil
}
