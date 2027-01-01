// Package storage keeps delivery records in MongoDB (task_deliveries).
package storage

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ delivery.Storage = (*Mongo)(nil)

// Mongo is the MongoDB storage of delivery records.
// lines are the release lines, read only for the repo that a project deploys.
type Mongo struct{ coll, lines *mongo.Collection }

// New creates the storage on the session's database.
func New(ses *mg.Session) *Mongo {
	return &Mongo{coll: ses.Collection("task_deliveries"), lines: ses.Collection("release_lines")}
}

// EnsureIndexes: one record per task of a tenant.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	idx := []mongo.IndexModel{{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}},
		Options: options.Index().SetUnique(true),
	}, {
		// deploy markers look records up by released commit (HERO-100)
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "commits.sha", Value: 1}},
	}, {
		// check runs look records up by the head of a pull request too
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "prs.headSHA", Value: 1}},
	}, {
		// closing a task looks up whose pull request has its commits under the head
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "prs.commits", Value: 1}},
	}, {
		// a push of the default branch looks up which pull request was merged as a commit
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "prs.mergeSHA", Value: 1}},
	}, {
		// the few whose check ended and was not read yet, of all tenants
		Keys:    bson.D{{Key: "prs.ciDue.at", Value: 1}},
		Options: options.Index().SetSparse(true),
	}, {
		// who has a pull request, of any project (tier labels)
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "prs.number", Value: 1}},
	}, {
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "opened.number", Value: 1}},
	}, {
		// the project's records, newest first (the undeployed list)
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "updatedAt", Value: -1}},
	}}
	if _, err := mg.EnsureIndexes(ctx, s.coll, idx); err != nil {
		return fmt.Errorf("ensure delivery indexes: %w", err)
	}
	return nil
}

// Find returns the task's record in the tenant of ctx.
func (s *Mongo) Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	var d model.Delivery
	err := s.coll.FindOne(ctx, mg.WithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, delivery.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find delivery: %w", err)
	}
	return &d, nil
}

// Save replaces the task's record if it still is the one d was read from,
// creating it on first write; else it returns delivery.ErrStale.
func (s *Mongo) Save(ctx context.Context, d *model.Delivery) error {
	if d.TenantID = tenant.Get(ctx); d.TenantID == "" {
		return errx.Unauthorized("no tenant in the context")
	}
	filter := bson.D{{Key: "tenantID", Value: d.TenantID}, {Key: "taskID", Value: d.TaskID}}
	doc := *d
	doc.ID = bson.ObjectID{} // let the stored _id stay; omitempty drops it
	doc.Version++
	// Records from before the version was counted have none. An upsert that does
	// not match a newer record tries to insert and hits the unique index.
	was := bson.E{Key: "version", Value: d.Version}
	if d.Version == 0 {
		was.Value = bson.D{{Key: "$in", Value: bson.A{nil, 0}}}
	}
	res, err := s.coll.ReplaceOne(ctx, append(filter, was), &doc, options.Replace().SetUpsert(d.Version == 0))
	switch {
	case mongo.IsDuplicateKeyError(err), err == nil && res.MatchedCount+res.UpsertedCount == 0:
		return delivery.ErrStale
	case err != nil:
		return fmt.Errorf("save delivery: %w", err)
	}
	d.Version = doc.Version
	return nil
}

// WithCommits finds the tenant's records holding any of the shas.
func (s *Mongo) WithCommits(ctx context.Context, shas []string) ([]model.Delivery, error) {
	if len(shas) == 0 {
		return nil, nil
	}
	return s.byCommit(ctx, bson.D{{Key: "commits.sha", Value: bson.D{{Key: "$in", Value: shas}}}})
}

// WithHead finds the tenant's records that have sha as a commit or as the head
// of a pull request.
func (s *Mongo) WithHead(ctx context.Context, sha string) ([]model.Delivery, error) {
	return s.byCommit(ctx, bson.D{{Key: "$or", Value: bson.A{bson.D{{Key: "commits.sha", Value: sha}}, bson.D{{Key: "prs.headSHA", Value: sha}}}}})
}

// HoldingAny finds the tenant's records that have one of shas as a commit, as the head
// of a pull request or under it. Each of these fields has an index.
func (s *Mongo) HoldingAny(ctx context.Context, shas []string) ([]model.Delivery, error) {
	var where, wanted bson.A
	for _, sha := range shas { // a short hash finds the commits it begins, over the same index
		if len(sha) >= 7 && len(sha) < 40 {
			wanted = append(wanted, bson.Regex{Pattern: "^" + regexp.QuoteMeta(sha)})
		} else {
			wanted = append(wanted, sha)
		}
	}
	for _, field := range []string{"commits.sha", "prs.headSHA", "prs.commits"} {
		where = append(where, bson.D{{Key: field, Value: bson.D{{Key: "$in", Value: wanted}}}})

	}
	return s.byCommit(ctx, bson.D{{Key: "$or", Value: where}})
}

// WithMerge finds the tenant's records that have a pull request merged as sha.
func (s *Mongo) WithMerge(ctx context.Context, sha string) ([]model.Delivery, error) {
	return s.byCommit(ctx, bson.D{{Key: "prs.mergeSHA", Value: sha}})
}

// Holding finds the tenant's records that have sha anywhere.
func (s *Mongo) Holding(ctx context.Context, sha string) ([]model.Delivery, error) {
	var where bson.A
	for _, field := range []string{"commits.sha", "prs.headSHA", "prs.oldHeads", "prs.commits", "branches.lastSHA", "branches.old"} {
		where = append(where, bson.D{{Key: field, Value: sha}})
	}
	return s.byCommit(ctx, bson.D{{Key: "$or", Value: where}})
}

func (s *Mongo) byCommit(ctx context.Context, filter bson.D) ([]model.Delivery, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, filter))
	if err != nil {
		return nil, fmt.Errorf("find deliveries by commit: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode deliveries: %w", err)
	}
	return out, nil
}

// ByTasks finds the records of the given tasks in the tenant of ctx with one
// query (the (tenantID, taskID) index serves it), so a list page does not
// query per row.
func (s *Mongo) ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	filter := mg.WithTenant(ctx, bson.D{{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}}})
	opts := options.Find().SetLimit(int64(len(taskIDs))).SetBatchSize(200)
	cur, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find deliveries by tasks: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode deliveries: %w", err)
	}
	return out, nil
}
