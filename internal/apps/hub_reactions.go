// Package apps — hub_reactions.go connects the hub to the automatic reviews of
// hand-overs. The waiter plans and runs them; the hub takes the verdicts, keeps
// an agent from closing a task whose review is not ok, and shows the records.
package apps

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	epicqatemporal "iamhero.dev/internal/epicqa/temporal"
	epicqawire "iamhero.dev/internal/epicqa/wire"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/reaction"
	reactionhandlers "iamhero.dev/internal/reaction/handlers"
	reactionwire "iamhero.dev/internal/reaction/wire"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/tags"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/testtrain"
	testhandlers "iamhero.dev/internal/testtrain/handlers"
	"iamhero.dev/pkg/mg"
)

// wireReactions installs them where the waiter runs them: with Temporal and the
// GitHub App key. Without these no review would ever come, so nothing waits.
func wireReactions(ctx context.Context, app *fiber.App, ses *mg.Session, rdb *redis.Client, cfg *config.Config, d *runnerDeps, runs *runnersvc.Runs, log *zap.Logger) error {
	// Before the gate: marking epics needs neither Temporal nor the App key, only the waiter
	// asks Temporal, and a mark not written now is lost.
	if err := startEpicQAEvents(app, d.streams, ses, cfg, log.Named("epicqa")); err != nil {
		return err
	}
	tiers, ok := d.tiers.(reaction.Tiers)
	if !refreshRuns(d.temporal, cfg) || !ok {
		log.Info("automatic reviews off: they need Temporal and the GitHub App key")
		return nil
	}
	store := reaction.NewStore(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return fmt.Errorf("reaction indexes: %w", err)
	}
	stands := reactionwire.NewStands(ses, d.tasks, rdb, cfg.App.BaseURL, log)
	runs.SetVerdicts(&reaction.Verdicts{Store: store, Wake: reaction.Waker(d.temporal), Log: log.Named("reaction"), Decides: stands.Decides, Round: stands.Round, Turns: reactionwire.ForRunners(reactionwire.NewTurns(rdb, log))})
	if err := epicqastore.New(ses).EnsureIndexes(ctx); err != nil {
		return err
	}
	file := &epicqatemporal.FileStarter{TC: d.temporal, Queue: cfg.Temporal.TaskQueue, On: cfg.EpicQA.On}
	runs.SetQARounds(epicqawire.HubResults(ses, d.tasks.MarkQARound, file.Start, log.Named("epicqa")))
	repos := func(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
		return tags.ProjectRepos(ctx, d.routes, projectID.Hex())
	}
	again := &reaction.Starter{TC: d.temporal, Queue: cfg.Temporal.TaskQueue, Ask: testtrain.Asker(ses, cfg.TestTrain.On)}
	comments := taskstore.NewCommentMongoStorage(ses, log)
	d.tasks.SetCloseHold(&reaction.Gate{Records: store, Plan: reactionwire.Planner(ses, tiers, nil, store, repos, log), Said: comments, Filed: comments, Again: again.HandedOver})
	return nil
}

// watched starts the background work that an event asks for: the read of a branch after a
// verdict, and the QA round of a finished epic. The waiter does the same for its events.
func watched(ses *mg.Session, tc client.Client, cfg *config.Config, pub event.Publisher, log *zap.Logger) event.Publisher {
	return epicqawire.Watch(cfg.EpicQA.On, ses, readAfterVerdict(ses, tc, cfg, pub, log), log)
}

// setReviewer lets check runs post their verdicts. Without Redis nothing can file their
// follow-ups: then they stay in the comment alone.
func setReviewer(ses *mg.Session, rdb *redis.Client, cfg *config.Config, d *runnerDeps, runs *runnersvc.Runs, log *zap.Logger) {
	if rdb == nil {
		runs.SetReviewer(d.comments)
		return
	}
	runs.SetRounds((&reactionwire.Rounds{Records: reaction.NewStore(ses), Saved: reaction.NewStore(ses), Comments: taskstore.NewCommentMongoStorage(ses, log)}).Of)
	checks := reactionwire.NewChecks(ses, d.tasks, d.comments, rdb, cfg.App.BaseURL, log)
	checks.Turns = reactionwire.ForRunners(reactionwire.NewTurns(rdb, log))
	runs.SetReviewer(checks)
}

// newReactions reads the records of a task and takes the verdicts of Codex
// sessions. Without Temporal there is no workflow to wake, and no record.
func newReactions(ses *mg.Session, tc client.Client, log *zap.Logger) reaction.Asked {
	store, wake := reaction.NewStore(ses), func(context.Context, bson.ObjectID) error { return nil }
	if tc != nil {
		wake = reaction.Waker(tc)
	}
	return reaction.Asked{Records: store, Verdicts: &reaction.Verdicts{Store: store, Wake: wake, Log: log.Named("reaction")}}
}

// registerReactions adds the reviews row of the task page and the output of test jobs.
func registerReactions(r fiber.Router, d *routeDeps) {
	(&reactionhandlers.Handler{Tasks: d.taskSvc, Records: d.reactions}).RegisterRoutes(r)
	(&testhandlers.Handler{Tasks: d.taskSvc, Jobs: d.tests}).RegisterRoutes(r)
}
