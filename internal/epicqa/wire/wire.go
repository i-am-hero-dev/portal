// Package wire builds the QA rounds of epics from the stores, for the hub and the waiter.
package wire

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/epicqa/temporal"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/reaction"
	reactionwire "iamhero.dev/internal/reaction/wire"
	"iamhero.dev/internal/repofile"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// Outside is what the rounds need from outside of the database.
type Outside struct {
	Commits  reaction.Commits
	Profiles repofile.GitHub
	// Repos are the project's confirmed repos, the default first.
	Repos func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	Walks service.Walks
	// Runner is the person whose machine worked on the task last, "" when none did.
	Runner func(ctx context.Context, taskID bson.ObjectID) (string, error)
}

// Results takes the results of the walkers.
func Results(ses *mg.Session, log *zap.Logger) *service.Results {
	return &service.Results{Epics: epics(ses, log), Store: storage.New(ses), Merged: deliverystore.New(ses), Now: utc.Now, Log: log}
}

// Rounds starts rounds.
func Rounds(ses *mg.Session, out *Outside, log *zap.Logger) *service.Rounds {
	merged, runs := deliverystore.New(ses), runnerstore.NewRunStorage(ses)
	return &service.Rounds{
		Epics: epics(ses, log), Store: storage.New(ses), Merged: merged, Repos: out.Repos, Profiles: out.Profiles, Walks: out.Walks, Runner: out.Runner, Now: utc.Now,
		Models: &reaction.EpicModels{
			Opinion: &reaction.SecondOpinion{Workers: reactionwire.Workers(ses, log), Commits: out.Commits, Comments: taskstore.NewCommentMongoStorage(ses, log), Codex: runs},
			Records: reaction.NewStore(ses), Deliveries: merged, Runs: runs,
		},
	}
}

// Watch names on each event of pub who made the change, for the consumer that marks the
// epics (temporal.Events.Handle); on is config.EpicQAConfig.On.
// It needs no Temporal: a hub that started while Temporal was down still names the actor.
func Watch(on bool, ses *mg.Session, pub event.Publisher, log *zap.Logger) event.Publisher {
	if !on {
		return pub
	}
	return Marks(ses, log).Publisher(pub)
}

// Marks writes the outbox from events; it asks Temporal for nothing, so it needs no client.
func Marks(ses *mg.Session, log *zap.Logger) *temporal.Events {
	return &temporal.Events{Tasks: taskstore.NewMongoStorage(ses, log), Pending: storage.NewPending(ses), Log: log.Named("epicqa")}
}

// Events asks for looks at epics.
func Events(ses *mg.Session, tc client.Client, queue string, log *zap.Logger) *temporal.Events {
	return &temporal.Events{Tasks: taskstore.NewMongoStorage(ses, log), Start: &temporal.Starter{TC: tc, Queue: queue}, Pending: storage.NewPending(ses), Log: log.Named("epicqa")}
}

func epics(ses *mg.Session, log *zap.Logger) service.Epics {
	return service.Epics{Tasks: taskstore.NewMongoStorage(ses, log), Comments: taskstore.NewCommentMongoStorage(ses, log)}
}
