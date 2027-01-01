// Package storage remembers which repos ask for pull requests.
package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/taskpr"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ taskpr.Policies = (*Policies)(nil)

// Policies keeps one row per tenant and repo whose rules were ever read, in
// "repo_pr_policies". It is no cache: only a repo that cannot be read is looked up.
type Policies struct{ coll *mongo.Collection }

// NewPolicies creates the storage.
func NewPolicies(ses *mg.Session) *Policies {
	return &Policies{coll: ses.Collection("repo_pr_policies")}
}

// EnsureIndexes: one row per tenant and repo.
func (s *Policies) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "repo", Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("repo pull request policy indexes: %w", err)
	}
	return nil
}

func filter(ctx context.Context, repo string) (bson.D, error) {
	tid := tenant.Get(ctx)
	if tid == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	return bson.D{{Key: "tenantID", Value: tid}, {Key: "repo", Value: repo}}, nil
}

// Asked implements taskpr.Policies.
func (s *Policies) Asked(ctx context.Context, repo string) (asks, known bool, err error) {
	f, err := filter(ctx, repo)
	if err != nil {
		return false, false, err
	}
	var row struct {
		Asks bool `bson:"asks"`
	}
	err = s.coll.FindOne(ctx, f).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("find repo pull request policy: %w", err)
	}
	return row.Asks, true, nil
}

// Keep implements taskpr.Policies. A repo that asks for none has a row too: no row
// means that nothing is known.
func (s *Policies) Keep(ctx context.Context, repo string, asks bool) error {
	f, err := filter(ctx, repo)
	if err != nil {
		return err
	}
	set := bson.D{{Key: "$set", Value: bson.D{{Key: "asks", Value: asks}}}}
	if _, err := s.coll.UpdateOne(ctx, f, set, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("keep repo pull request policy: %w", err)
	}
	return nil
}
