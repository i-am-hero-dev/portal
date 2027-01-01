package storage

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// fieldSearchTokens is the stored search words of a task (search.IndexTokens).
const fieldSearchTokens = "searchTokens"

// searchError drops the text of a server error: it can quote the filter, and
// so the words of a task or of a search, into the log.
func searchError(err error) error {
	var ce mongo.CommandError
	if errors.As(err, &ce) {
		return fmt.Errorf("find search candidates: mongo error %d %s", ce.Code, ce.Name)
	}
	return fmt.Errorf("find search candidates: %w", err)
}

// searchIndex is the index behind FindSearchCandidates.
func searchIndex() bson.D {
	return bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSearchTokens, Value: 1}}
}

// FindSearchCandidates returns the tasks of the caller's scope whose stored
// searchTokens hold one of exact or start with one of prefixes, and whose
// status is the given one ("" for any), newest change first, at most limit. Search ranks these in Go; it never loads the
// whole working set. The prefixes are anchored regexes, which the
// {tenantID, searchTokens} index answers as ranges. The projection keeps
// only fields used in scoring (including related-task bonuses), filtering
// and the result row.
func (s *MongoStorage) FindSearchCandidates(ctx context.Context, exact, prefixes []string, status string, limit int) ([]*model.Task, error) {
	if len(exact)+len(prefixes) == 0 && status == "" {
		return []*model.Task{}, nil
	}
	where := bson.D{{Key: "deletedAt", Value: nil}}
	if status != "" {
		where = append(where, bson.E{Key: "status", Value: status})
	}
	return s.findCandidates(ctx, where, exact, prefixes, limit, false)
}

// FindOpenCandidates filters before limiting so newer closed or unrelated tasks cannot displace matches.
func (s *MongoStorage) FindOpenCandidates(ctx context.Context, projectID bson.ObjectID, exact, prefixes []string, limit int) ([]*model.Task, error) {
	if len(exact)+len(prefixes) == 0 {
		return []*model.Task{}, nil
	}
	where := bson.D{{Key: "deletedAt", Value: nil}, {Key: "projectID", Value: projectID}, isOpen()}
	// IndexTokens already stores the stems. Duplicate scoring needs no prefix expansion.
	return s.findCandidates(ctx, where, append(exact, prefixes...), nil, limit, true)
}

func (s *MongoStorage) findCandidates(ctx context.Context, where bson.D, exact, prefixes []string, limit int, duplicates bool) ([]*model.Task, error) {
	terms := make(bson.A, 0, len(exact)+len(prefixes))
	for _, e := range exact {
		terms = append(terms, e)
	}
	for _, p := range prefixes {
		terms = append(terms, bson.Regex{Pattern: "^" + regexp.QuoteMeta(p)})
	}
	if limit <= 0 {
		return []*model.Task{}, nil
	}
	if len(terms) > 0 {
		where = append(where, bson.E{Key: fieldSearchTokens, Value: bson.D{{Key: "$in", Value: terms}}})
	}
	opts := options.Find().
		SetProjection(bson.D{
			{Key: "projectID", Value: 1}, {Key: "key", Value: 1}, {Key: "title", Value: 1},
			{Key: "description", Value: 1}, {Key: "status", Value: 1}, {Key: heldFromField, Value: 1}, {Key: "tags", Value: 1},
			{Key: "updatedAt", Value: 1}, {Key: claimField, Value: 1},
			{Key: "parentTaskID", Value: 1}, {Key: "links.key", Value: 1},
		}).
		SetSort(bson.D{{Key: "updatedAt", Value: -1}}).
		SetLimit(int64(limit))
	if duplicates {
		// Skip closed tasks before looking at words shared by most of the project.
		opts.SetHint(bson.D{{Key: "tenantID", Value: 1}, {Key: "status", Value: 1}, {Key: "projectID", Value: 1}, {Key: numberField, Value: -1}})
		opts.SetBatchSize(task.MaxSearchCandidates).SetProjection(bson.D{
			{Key: "_id", Value: 0}, {Key: "projectID", Value: 1}, {Key: "key", Value: 1}, {Key: "title", Value: 1}, {Key: "status", Value: 1},
			{Key: "description", Value: bson.D{{Key: "$substrCP", Value: bson.A{"$description", 0, 4096}}}},
		})
	} else if len(terms) > 0 {
		// Named, because most tasks indexes start with tenantID: choosing one,
		// Mongo tries them all, and the others match the words against every
		// task of the tenant. That took over a second; the query takes a few ms.
		opts.SetHint(searchIndex())
	}
	cur, err := s.coll.Find(ctx, scoped(ctx, where), opts)
	if err != nil {
		return nil, searchError(err)
	}
	out := make([]*model.Task, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode search candidates: %w", err)
	}
	return out, nil
}

// FindByKeys returns the non-deleted tasks of the caller's scope with these
// keys, one query on the {tenantID, key} index.
func (s *MongoStorage) FindByKeys(ctx context.Context, keys []string) ([]*model.Task, error) {
	return s.findByKeys(ctx, keys, bson.D{{Key: "statusHistory", Value: 0}, {Key: fieldSearchTokens, Value: 0}})
}

// FindCoverage reads only the task identity, status and last transition needed by ClosedSince.
func (s *MongoStorage) FindCoverage(ctx context.Context, keys []string) ([]*model.Task, error) {
	return s.findByKeys(ctx, keys, bson.D{
		{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1},
		{Key: "key", Value: 1}, {Key: "status", Value: 1},
		{Key: "statusHistory", Value: bson.D{{Key: "$slice", Value: -1}}},
	})
}

func (s *MongoStorage) findByKeys(ctx context.Context, keys []string, projection bson.D) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "key", Value: bson.D{{Key: "$in", Value: keys}}},
		{Key: "deletedAt", Value: nil},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(projection))
	if err != nil {
		return nil, fmt.Errorf("find tasks by keys: %w", err)
	}
	out := make([]*model.Task, 0, len(keys))
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks by keys: %w", err)
	}
	return out, nil
}

// FindByIDsScoped returns the non-deleted tasks of the caller's scope with
// these ids, one query, in no particular order.
func (s *MongoStorage) FindByIDsScoped(ctx context.Context, ids []bson.ObjectID) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}},
		{Key: "deletedAt", Value: nil},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(bson.D{{Key: "statusHistory", Value: 0}, {Key: fieldSearchTokens, Value: 0}}))
	if err != nil {
		return nil, fmt.Errorf("find tasks by ids: %w", err)
	}
	out := make([]*model.Task, 0, len(ids))
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks by ids: %w", err)
	}
	return out, nil
}

// ensureSearchIndexes creates the index behind FindSearchCandidates.
func (s *MongoStorage) ensureSearchIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{{
		Keys: searchIndex(),
	}}); err != nil {
		return fmt.Errorf("ensure search indexes: %w", err)
	}
	return nil
}
