package wire

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventstore "iamhero.dev/internal/agentevent/storage"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/tags"
	"iamhero.dev/pkg/mg"
)

// WhyNoRepo says, for a person, why a project that has repos still counts as
// one without a repo; "" when it has a repo, or has none at all.
func WhyNoRepo(ses *mg.Session) func(ctx context.Context, projectID bson.ObjectID) (string, error) {
	return whyNoRepo(newProjectRepos(runnerstore.NewDefaultStorage(ses), eventstore.NewMongoStorage(ses)))
}

func whyNoRepo(repos projectRepos) func(ctx context.Context, projectID bson.ObjectID) (string, error) {
	return func(ctx context.Context, projectID bson.ObjectID) (string, error) {
		c, err := repos.choice(ctx, projectID)
		if err != nil {
			return "", err
		}
		return noRepoText(&c), nil
	}
}

func noRepoText(c *tags.RepoChoice) string {
	switch {
	case len(c.Several) > 0:
		return "the project has several repos and no default one, so it is not known whose tiers apply: set the default repo"
	case c.DefaultPending:
		return "the project's default repo waits for the owner's confirmation"
	case c.DefaultGone:
		return "the project's default repo is no longer one of its repos: set another default repo"
	}
	return ""
}
