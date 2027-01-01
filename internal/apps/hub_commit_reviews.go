package apps

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/reaction"
	reactionwire "iamhero.dev/internal/reaction/wire"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// wireCommitReviews lets start_review start hosted Codex and Claude sessions. Call it when the run service has its allowance.
func wireCommitReviews(app *fiber.App, ses *mg.Session, d *runnerDeps, runs *runnersvc.Runs, gh runnersvc.AppGitHub, log *zap.Logger) {
	runs.SetReviewHolds(taskstore.NewMongoStorage(ses, log))
	runs.SetFirstWork(tasksvc.NewReadingService(taskstore.NewMongoStorage(ses, log), event.NewNoopPublisher(log), log)) // no open page shows it
	runs.SetPastPoints(taskstore.NewCommentMongoStorage(ses, log))
	reviews := &runnersvc.CommitReviews{
		Logins:   &runnersvc.ClaudeLogins{Limits: runnerstore.NewRunStorage(ses), Endpoints: runnerstore.NewEndpointStorage(ses), Now: utc.Now},
		Machines: runnerstore.NewMongoStorage(ses), Worked: runnerstore.NewRunStorage(ses), Comments: taskstore.NewCommentMongoStorage(ses, log),
		Repos: confirmedRepos(d.routes), Checks: taskstore.NewMongoStorage(ses, log).FindChecks, Asked: reaction.NewStore(ses),
		Decide: func(ctx context.Context, taskID, back bson.ObjectID, text string) (*taskmodel.Comment, error) {
			return d.comments.AskOnce(ctx, taskID.Hex(), back, text)
		},
	}
	if app, ok := gh.(githubapp.RunnerDelivery); ok {
		reviews.Claude = (&reaction.ClaudePick{
			Authors: reactionwire.Workers(ses, log), Commits: githubapp.CommitFinder{App: app.AppClient}, Repos: confirmedRepos(d.routes), Now: utc.Now,
		}).Pick
	}
	runs.SetCommitReviews(reviews)
	if d.streams == nil {
		return
	}
	// Every path that stores a verdict announces the comment, so one consumer sees each back.
	on := reviews.AskOnComment(taskstore.NewMongoStorage(ses, log).FindByID)
	if err := startEvents(app, d.streams, "review-limit", []string{"task.comment.created", tasksvc.ReviewNamed}, on, log); err != nil {
		log.Error("the question of the back limit is asked only when a review is started", zap.Error(err))
	}
}

// reportOpinion tells whether who reviews a report is of another model than its work.
func reportOpinion(ses *mg.Session, log *zap.Logger) *reaction.SecondOpinion {
	return &reaction.SecondOpinion{Workers: reactionwire.Workers(ses, log), Comments: taskstore.NewCommentMongoStorage(ses, log), Codex: runnerstore.NewRunStorage(ses)}
}

// confirmedRepos lists the confirmed repos of a project.
func confirmedRepos(routes tags.RouteLister) func(context.Context, bson.ObjectID) ([]string, error) {
	return func(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
		return tags.ProjectRepos(ctx, routes, projectID.Hex())
	}
}
