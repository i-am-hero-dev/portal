package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	deliverystorage "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/mergeclose"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// CensusReader reads the open tasks of all tenants that have deliveries, with their
// deliveries and reviews. It only reads, and decides by delivery.Settled and release.OKStands.
type CensusReader struct {
	Session *mg.Session
	// AfterFind, when set, runs after each read of a collection, for a test of a change between.
	AfterFind func(ctx context.Context, coll string)
}

// Read is one census, in the order of tenants and task ids.
func (r *CensusReader) Read(ctx context.Context) (mergeclose.Census, error) {
	sum := sha256.New()
	records := &hashed{of: deliverystorage.New(r.Session), sum: sum}
	var out mergeclose.Census
	var tenants []string
	if err := r.Session.Collection("task_deliveries").Distinct(ctx, "tenantID", bson.D{}).Decode(&tenants); err != nil {
		return out, fmt.Errorf("read the tenants: %w", err)
	}
	_, _ = fmt.Fprintln(sum, tenants)
	for _, id := range tenants { // the server returns them sorted
		if err := r.tenant(tenant.Set(ctx, id), records, sum, &out); err != nil {
			return out, err
		}
	}
	for i := range out.Merged {
		if eligible(&out.Merged[i]) {
			out.Eligible++
		}
	}
	out.Read = hex.EncodeToString(sum.Sum(nil))
	return out, nil
}

func eligible(e *mergeclose.Evidence) bool {
	for _, p := range e.Pulls {
		if p.Why != "" {
			return false
		}
	}
	return true
}

// tenant adds the open tasks of the tenant of ctx: one query per collection, so that a read
// is short and two of them can find the same.
func (r *CensusReader) tenant(ctx context.Context, records *hashed, sum hash.Hash, out *mergeclose.Census) error {
	own := bson.E{Key: "tenantID", Value: tenant.Get(ctx)}
	tasks, err := find[taskmodel.Task](ctx, r, sum, "tasks",
		bson.D{own, {Key: "deletedAt", Value: nil},
			{Key: "status", Value: bson.D{{Key: "$nin", Value: bson.A{taskmodel.StatusDone, taskmodel.StatusCancelled}}}}},
		bson.D{{Key: "key", Value: 1}, {Key: "status", Value: 1}, {Key: "updatedAt", Value: 1}})
	if err != nil {
		return err
	}
	out.Open += len(tasks)
	ids := bson.A{}
	for i := range tasks {
		ids = append(ids, tasks[i].ID)
	}
	of := bson.E{Key: "taskID", Value: bson.D{{Key: "$in", Value: ids}}}
	recs, err := find[model.Delivery](ctx, r, sum, "task_deliveries", bson.D{own, of}, nil)
	if err != nil {
		return err
	}
	settled := map[bson.ObjectID]*model.Delivery{}
	withReviews := bson.A{}
	for i := range recs {
		done, err := delivery.Settled(ctx, records, &recs[i])
		if err != nil {
			return fmt.Errorf("read what of %s is on production: %w", recs[i].TaskKey, err)
		}
		if done {
			settled[recs[i].TaskID] = &recs[i]
			withReviews = append(withReviews, recs[i].TaskID)
		}
	}
	said, err := find[taskmodel.Comment](ctx, r, sum, "task_comments",
		bson.D{own, {Key: "taskID", Value: bson.D{{Key: "$in", Value: withReviews}}},
			{Key: "review.verdict", Value: bson.D{{Key: "$exists", Value: true}}}, {Key: "deletedAt", Value: nil}},
		bson.D{{Key: "taskID", Value: 1}, {Key: "review", Value: 1}, {Key: "createdAt", Value: 1}, {Key: "authorID", Value: 1}, {Key: "authorType", Value: 1}, {Key: "mergedFrom", Value: 1}})
	if err != nil {
		return err
	}
	reviews := map[bson.ObjectID][]*taskmodel.Comment{}
	for i := range said {
		reviews[said[i].TaskID] = append(reviews[said[i].TaskID], &said[i])
	}
	for i := range tasks {
		if rec := settled[tasks[i].ID]; rec != nil {
			out.Merged = append(out.Merged, evidence(&tasks[i], rec, reviews[tasks[i].ID]))
		}
	}
	return nil
}

func evidence(t *taskmodel.Task, rec *model.Delivery, said []*taskmodel.Comment) mergeclose.Evidence {
	// A review counts from its decision, which can be long before its comment was stored.
	taskmodel.SortComments(said)
	taskmodel.ByDecision(said)
	ev := mergeclose.Evidence{Key: t.Key, Status: string(t.Status)}
	merged, _ := rec.AllMerged()
	for _, p := range merged {
		ev.Pulls = append(ev.Pulls, mergeclose.HeadReview{Pull: fmt.Sprintf("%s#%d", p.Repo, p.Number), Head: p.HeadSHA, Why: release.OKStands(t.Key, p.HeadSHA, said)})
	}
	return ev
}

// hashed adds each answer about deployed repos to the digest: it comes from release lines
// and the deliveries of other tasks.
type hashed struct {
	of  delivery.DeployedRepos
	sum hash.Hash
}

func (h *hashed) DeployedRepos(ctx context.Context, projectID bson.ObjectID, repos []string) ([]string, error) {
	deployed, err := h.of.DeployedRepos(ctx, projectID, repos)
	_, _ = fmt.Fprintln(h.sum, projectID.Hex(), repos, slices.Sorted(slices.Values(deployed)))
	return deployed, err
}

// find reads the documents in the order of their ids and adds each to the digest.
func find[T any](ctx context.Context, r *CensusReader, sum hash.Hash, coll string, filter, fields bson.D) ([]T, error) {
	opts := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	if fields != nil {
		opts.SetProjection(fields)
	}
	cur, err := r.Session.Collection(coll).Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find in %s: %w", coll, err)
	}
	defer func() { _ = cur.Close(ctx) }()
	out, err := decode[T](ctx, cur, sum, coll)
	if r.AfterFind != nil {
		r.AfterFind(ctx, coll)
	}
	return out, err
}

func decode[T any](ctx context.Context, cur *mongo.Cursor, sum hash.Hash, coll string) ([]T, error) {
	var out []T
	for cur.Next(ctx) {
		_, _ = sum.Write(cur.Current)
		var doc T
		if err := cur.Decode(&doc); err != nil {
			return nil, fmt.Errorf("decode from %s: %w", coll, err)
		}
		out = append(out, doc)
	}
	return out, cur.Err()
}
