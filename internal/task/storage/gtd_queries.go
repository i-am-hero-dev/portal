// Package storage — gtd_queries.go loads the working set for GTD views.
package storage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// maxWorkingSet guards memory: a personal tracker with more open tasks than
// this needs a cleanup, and views stay correct for the newest ones.
const maxWorkingSet = 5000

// createdAtField sorts the working set newest first and is a slim field.
const createdAtField = "createdAt"

// completedAtField is when the task was done; an open task has none.
const completedAtField = "completedAt"

const titleField = "title"

const fieldDescription = "description"

// notInLists are the task fields that no list of tasks shows: long texts and
// histories, more than half of a stored task. Decoding them is what made the
// list pages slow. A field that a list row starts to use must leave this list.
var notInLists = []string{
	fieldDescription, "statusHistory", "tagHistory", "linkHistory", "scenarioHistory",
	"verdictHistory", "claimLog", "claimStarts", "startedReviews", "reviewStarts", "reviewPushes", "verdictCommit", "links", "references",
	// What is left of a question tells whether it holds the task.
	"questions.text", "questions.why", "questions.recommended", "questions.tried", "questions.answer", "questions.commits", "questions.triage.reason",
	"tier.history", "prodChecks.excerpt",
	"scenarios.authorID", "scenarios.authorName", "scenarios.createdAt",
	"lastAnswers.evidence", "lastAnswers.note", "lastAnswers.link", "lastAnswers.attachments",
}

// FindWorkingSet returns every non-deleted task of the tenant that is open,
// plus tasks completed since doneSince (for "completed" views), across all
// projects and including subtasks. SearchTokens stay empty: they are for the
// database only.
func (s *MongoStorage) FindWorkingSet(ctx context.Context, doneSince time.Time) ([]*model.Task, error) {
	return s.workingSetWithout(ctx, doneSince, fieldSearchTokens)
}

// FindWorkingSetForLists is FindWorkingSet without the fields in notInLists,
// except the description when it is needed.
// Unless ClosedRows is needed, the closed tasks come with slimFields only: a list
// of open tasks needs them to count and to name a parent, and they are more
// than half of the set. The two parts are read at the same time.
func (s *MongoStorage) FindWorkingSetForLists(ctx context.Context, doneSince time.Time, need model.ListNeeds) ([]*model.Task, error) {
	without := append([]string{fieldSearchTokens}, notInLists...)
	if need.Description {
		without = slices.DeleteFunc(without, func(f string) bool { return f == fieldDescription })
	}
	if need.ClosedRows {
		return s.workingSetWithout(ctx, doneSince, without...)
	}
	var open, closed []*model.Task
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		open, err = s.readWorkingSet(gctx, openFilter(gctx), options.Find().SetProjection(project(without, 0)).SetLimit(maxWorkingSet+1))
		return err
	})
	g.Go(func() (err error) {
		closed, err = s.readWorkingSet(gctx, closedFilter(gctx, doneSince), options.Find().SetProjection(project(slimFields, 1)).SetLimit(maxWorkingSet+1))
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	if len(open)+len(closed) > maxWorkingSet {
		return s.workingSetWithout(ctx, doneSince, without...) // keeps the newest of both
	}
	return slices.Concat(open, closed), nil
}

// openFilter and closedFilter split workingSetFilter in two.
func openFilter(ctx context.Context) bson.D {
	return scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: bson.D{{Key: "$nin", Value: model.ClosedStatuses()}}},
	})
}

func closedFilter(ctx context.Context, doneSince time.Time) bson.D {
	return scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: bson.D{{Key: "$in", Value: model.ClosedStatuses()}}},
		{Key: completedAtField, Value: bson.D{{Key: "$gte", Value: doneSince}}},
	})
}

// project is a projection with the same value for every field: 1 keeps only
// them, 0 leaves them out.
func project(fields []string, value int) bson.D {
	p := make(bson.D, 0, len(fields))
	for _, f := range fields {
		p = append(p, bson.E{Key: f, Value: value})
	}
	return p
}

func workingSetFilter(ctx context.Context, doneSince time.Time) bson.D {
	return scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{
			// cancelled tasks are closed: they leave the working set (completedAt is nil)
			bson.D{{Key: "status", Value: bson.D{{Key: "$nin", Value: model.ClosedStatuses()}}}},
			bson.D{{Key: completedAtField, Value: bson.D{{Key: "$gte", Value: doneSince}}}},
		}},
	})
}

func (s *MongoStorage) workingSetWithout(ctx context.Context, doneSince time.Time, without ...string) ([]*model.Task, error) {
	filter := workingSetFilter(ctx, doneSince)
	proj := project(without, 0)
	out, err := s.readWorkingSet(ctx, filter, options.Find().SetProjection(proj).SetLimit(maxWorkingSet+1))
	if err != nil {
		return nil, err
	}
	if len(out) <= maxWorkingSet {
		return out, nil
	}
	// Past the guard keep the newest tasks, as before: only this rare case
	// pays for the sort, the usual working set is read without one.
	return s.readWorkingSet(ctx, filter, options.Find().SetProjection(proj).SetSort(bson.D{{Key: createdAtField, Value: -1}}).SetLimit(maxWorkingSet))
}

func (s *MongoStorage) readWorkingSet(ctx context.Context, filter bson.D, opts *options.FindOptionsBuilder) ([]*model.Task, error) {
	// In one answer: the default first batch of 101 tasks makes a second trip.
	cur, err := s.coll.Find(ctx, filter, opts.SetBatchSize(maxWorkingSet+1))
	if err != nil {
		return nil, fmt.Errorf("find working set: %w", err)
	}
	out := make([]*model.Task, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode working set: %w", err)
	}
	return out, nil
}

// slimFields are the only fields the GTD index reads to place a task in a
// view (status, number, defer/due, flag, tags, links to parents, dependencies, claim,
// assignee, what holds it). Counting through them returns the same numbers as the full
// documents, without decoding ~3 KB of description, history and scenarios per
// task.
var slimFields = []string{
	"tenantID", "projectID", "number", "key", "status", heldFromField, "type", "parentTaskID", "dependencyOrder",
	"blockedBy", "dependsOn", deferUntilField, "dueAt", "flagged", completedAtField,
	claimField, "tags", "assigneeID", createdAtField, "updatedAt",
	"heldBy", "heldPassed", "questions.id", "questions.answeredAt", "questions.ref", "questions.triage",
}

// FindWorkingSetSlim is FindWorkingSet with a projection to slimFields: the
// tasks are good for building the GTD index and counting, not for display.
func (s *MongoStorage) FindWorkingSetSlim(ctx context.Context, doneSince time.Time) ([]*model.Task, error) {
	filter := workingSetFilter(ctx, doneSince)
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(project(slimFields, 1)).SetSort(bson.D{{Key: createdAtField, Value: -1}}).SetLimit(maxWorkingSet))
	if err != nil {
		return nil, fmt.Errorf("find slim working set: %w", err)
	}
	out := make([]*model.Task, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode slim working set: %w", err)
	}
	return out, nil
}

// EnsureGTDIndexes creates the index behind FindWorkingSet.
func (s *MongoStorage) EnsureGTDIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "deletedAt", Value: 1}, {Key: "status", Value: 1}, {Key: completedAtField, Value: 1}},
	}})
	if err != nil {
		return fmt.Errorf("ensure gtd indexes: %w", err)
	}
	return nil
}

// FindVisibleIDs returns which of ids are live tasks of the tenant that the
// session's area scope may see: one query in place of one lookup per id.
func (s *MongoStorage) FindVisibleIDs(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]bool, error) {
	out := make(map[bson.ObjectID]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	filter := scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find visible ids: %w", err)
	}
	var rows []struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode visible ids: %w", err)
	}
	for _, r := range rows {
		out[r.ID] = true
	}
	return out, nil
}
