package storage

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// DeployedAs returns the keys of the project's tasks whose latest release to env
// was the commit sha: the tasks that this release brought, at most 500.
func (s *Mongo) DeployedAs(ctx context.Context, projectID bson.ObjectID, env, sha string) ([]model.Delivery, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deploys", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "env", Value: env}, {Key: "sha", Value: sha}}}}},
	}), options.Find().SetProjection(bson.D{{Key: "taskKey", Value: 1}}).SetSort(bson.D{{Key: "taskKey", Value: 1}}).SetLimit(500))
	if err != nil {
		return nil, fmt.Errorf("find the tasks of a release: %w", err)
	}
	var out []model.Delivery
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the tasks of a release: %w", err)
	}
	return out, nil
}

// DeployedRepos returns those of repos that the project deploys: the repo of its release
// line, which its deploy markers named and which stays when a release is rolled back, and
// any other from which a release came to production, also one that was rolled back. Another repo, such as a library, is
// never on production, so nothing waits for it there.
func (s *Mongo) DeployedRepos(ctx context.Context, projectID bson.ObjectID, repos []string) ([]string, error) {
	// Activities call this too, so a missing tenant is an error and no panic.
	if tenant.Get(ctx) == "" {
		return nil, errors.New("find the deployed repos: no tenant")
	}
	var line struct {
		Repo string `bson:"repo"`
	}
	err := s.lines.FindOne(ctx, mg.WithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}}),
		options.FindOne().SetProjection(bson.D{{Key: "repo", Value: 1}})).Decode(&line)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, fmt.Errorf("find the release line: %w", err)
	}
	var out []string
	for _, repo := range repos {
		if line.Repo != "" && strings.EqualFold(repo, line.Repo) {
			out = append(out, repo)
			continue
		}
		was := bson.D{{Key: "$gt", Value: time.Time{}}}
		// A rollback clears releasedAt and leaves markedAt.
		// GitHub names are one repo in any case, and an owner can change the case.
		named := bson.Regex{Pattern: "^" + regexp.QuoteMeta(repo) + "$", Options: "i"}
		released := bson.D{{Key: "repo", Value: named}, {Key: "$or", Value: bson.A{bson.D{{Key: "releasedAt", Value: was}}, bson.D{{Key: "markedAt", Value: was}}}}}
		err := s.coll.FindOne(ctx, mg.WithTenant(ctx, bson.D{
			{Key: "projectID", Value: projectID}, {Key: "commits", Value: bson.D{{Key: "$elemMatch", Value: released}}},
		}), options.FindOne().SetProjection(bson.D{{Key: "_id", Value: 1}})).Err()
		if errors.Is(err, mongo.ErrNoDocuments) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("find a release of %s: %w", repo, err)
		}
		out = append(out, repo)
	}
	return out, nil
}
