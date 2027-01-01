// Package storage — handoff_storage.go stores who was handed a task and who
// is reviewing it (task.Handoffs), each with one conditional update.
package storage

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

const (
	assignmentField         = "assignment"
	fieldAssignmentID       = "assignment.id"
	fieldAssignmentExpires  = "assignment.expiresAt"
	reviewHoldField         = "reviewHold"
	fieldReviewHoldID       = "reviewHold.id"
	fieldReviewHoldExpires  = "reviewHold.expiresAt"
	fieldStartedReviewID    = "startedReviews.id"
	fieldAssignmentSeen     = "assignment.seenAt"
	fieldAssignmentSettle   = "assignment.settle"
	fieldClaimExpires       = "claim.expiresAt"
	opLte, opNotIn, opUnset = "$lte", "$nin", "$unset"
)

var _ task.HandoffStorage = (*MongoStorage)(nil)

// notHeld matches when the record at field is absent or past expires.
func notHeld(field, expires string, now time.Time) bson.D {
	return bson.D{{Key: "$or", Value: bson.A{
		bson.D{{Key: field, Value: nil}},
		bson.D{{Key: expires, Value: bson.D{{Key: opLte, Value: now}}}},
	}}}
}

// isOpen matches a task that is neither done nor cancelled.
func isOpen() bson.E {
	return bson.E{Key: "status", Value: bson.D{{Key: opNotIn, Value: model.ClosedStatuses()}}}
}

// openTask matches a live task that is neither done nor cancelled.
func openTask(taskID bson.ObjectID) bson.D {
	return bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, isOpen()}
}

// updateMatched runs one conditional update and says whether it matched.
func (s *MongoStorage) updateMatched(ctx context.Context, what string, filter bson.D, update any) (bool, error) {
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, filter), update)
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	return res.MatchedCount == 1, nil
}

// SetAssignment stores a unless the task is closed, claimed or assigned, or has another
// status, a refusal or a review that when rules out. One that settles a text also needs the
// text and its reading as they are in t, and a session that did not give this step back.
func (s *MongoStorage) SetAssignment(ctx context.Context, t *model.Task, a *model.Assignment, when *task.AssignWhen, now time.Time) (bool, error) {
	free := bson.A{
		notHeld(assignmentField, fieldAssignmentExpires, now),
		notHeld(claimField, fieldClaimExpires, now),
	}
	// The caller judged the newest end by these records: the write is for them only.
	var current, ended any // null matches a task without the record
	if t.Assignment != nil {
		current = t.Assignment.ID
	}
	if t.LastAssignmentEnd != nil {
		ended = t.LastAssignmentEnd.ID
	}
	free = append(free, bson.D{{Key: fieldAssignmentID, Value: current}, {Key: fieldLastEndID, Value: ended}})
	if a.Settle != nil {
		free = append(free, bson.D{atRev(t.Rev), {Key: fieldReadingID, Value: *a.Settle}, {Key: fieldReadingOutcome, Value: model.ReadingBack}, notRefused(a.SessionID, "$gte", t.TextAskedAt())})
	}
	if when != nil {
		free = append(free, notHeld("reviewHold", "reviewHold.expiresAt", now),
			bson.D{{Key: "status", Value: when.Status}, notRefused(a.SessionID, "$gt", when.NotRefusedSince)})
		if when.UpdatedAt != nil {
			free = append(free, bson.D{{Key: "updatedAt", Value: *when.UpdatedAt}})
		}
	}
	// The one that is replaced ran out: it is the newest end from here on.
	return s.updateMatched(ctx, "set assignment", append(openTask(t.ID), bson.E{Key: "$and", Value: free}), mongo.Pipeline{
		{{Key: "$set", Value: bson.D{{Key: lastEndField, Value: keepEnd(model.EndExpired, exprExpiresAt)}}}},
		{{Key: "$set", Value: bson.D{{Key: assignmentField, Value: bson.D{{Key: "$literal", Value: a}}}}}},
	})
}

// MarkAssignmentsSeen records on the tasks that the session has these messages. Only an
// assignment that one of them carried changes, and only once. The areas of the caller's
// key do not matter: it says what the session read, and learns nothing about the task.
func (s *MongoStorage) MarkAssignmentsSeen(ctx context.Context, sessionID string, messageIDs []bson.ObjectID, at time.Time) error {
	ids := make([]string, len(messageIDs)) // as Assignment.MessageID spells them
	for i, id := range messageIDs {
		ids[i] = id.Hex()
	}
	_, err := s.coll.UpdateMany(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: fieldAssignmentExpires, Value: bson.D{{Key: opExists, Value: true}}}, // the index of the tasks handed out
		{Key: "assignment.sessionID", Value: sessionID},
		{Key: "assignment.messageID", Value: bson.D{{Key: "$in", Value: ids}}},
		{Key: fieldAssignmentSeen, Value: nil},
	}), bson.D{{Key: "$set", Value: bson.D{{Key: fieldAssignmentSeen, Value: at}}}})
	if err != nil {
		return fmt.Errorf("mark assignments seen: %w", err)
	}
	return nil
}

// SetReviewHold stores r unless the task is under review or got a verdict after seen. A closed task gets one
// too: its commit on the main branch may still wait for a review. The first start of each commit stays.
func (s *MongoStorage) SetReviewHold(ctx context.Context, taskID bson.ObjectID, r *model.ReviewHold, seen *model.VerdictCommit, now time.Time) (bool, error) {
	var last any // null matches a task without the field
	if seen != nil {
		last = seen.ReviewID
	}
	filter := append(bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "verdictCommit.reviewID", Value: last}}, notHeld(reviewHoldField, fieldReviewHoldExpires, now)...)
	update := bson.D{
		{Key: "$set", Value: bson.D{{Key: reviewHoldField, Value: r}}},
		{Key: opPush, Value: bson.D{{Key: "startedReviews", Value: bson.D{{Key: "$each", Value: bson.A{model.StartedReview{ID: r.ID, SHA: r.SHA, At: r.StartedAt, CommitOnly: r.CommitOnly, Report: r.Report}}}, {Key: "$slice", Value: -model.MaxStartedReviews}}}}},
	}
	if r.SHA != "" { // the first start of a commit; a report has none
		update = append(update, bson.E{Key: "$min", Value: bson.D{{Key: "reviewStarts." + r.SHA, Value: r.StartedAt}}})
	}
	return s.updateMatched(ctx, "set review hold", filter, update)
}

// ExtendReviewHold keeps the review, or the reading of the text, with this id until
// then, never for less than it has. Another one, or none, stays as it is.
func (s *MongoStorage) ExtendReviewHold(ctx context.Context, taskID, id bson.ObjectID, until time.Time) error {
	_, err := s.updateMatched(ctx, "extend review hold",
		bson.D{{Key: "_id", Value: taskID}, {Key: fieldReviewHoldID, Value: id}},
		bson.D{{Key: "$max", Value: bson.D{{Key: fieldReviewHoldExpires, Value: until}}}})
	if err != nil {
		return err
	}
	_, err = s.updateMatched(ctx, "extend reading",
		bson.D{{Key: "_id", Value: taskID}, {Key: fieldReadingID, Value: id}, {Key: fieldReadingOutcome, Value: nil}},
		bson.D{{Key: "$max", Value: bson.D{{Key: fieldReadingExpires, Value: until}}}})
	return err
}

// ClearReviewHold removes the review record with this id and keeps the verdict that ended it.
func (s *MongoStorage) ClearReviewHold(ctx context.Context, taskID, id bson.ObjectID, by *model.VerdictCommit) (bool, error) {
	update := bson.D{{Key: opUnset, Value: bson.D{{Key: reviewHoldField, Value: ""}}}}
	if by != nil {
		update = append(update, bson.E{Key: "$set", Value: bson.D{{Key: "verdictCommit", Value: by}}})
	}
	return s.updateMatched(ctx, "clear review hold",
		bson.D{{Key: "_id", Value: taskID}, {Key: fieldReviewHoldID, Value: id}}, update)
}

// FindStartedReviews returns the tasks on which one of these reviews was started, with
// their review records only. Closed ones too: a review may end with done.
func (s *MongoStorage) FindStartedReviews(ctx context.Context, reviewIDs []bson.ObjectID) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{{Key: fieldStartedReviewID, Value: bson.D{{Key: "$in", Value: reviewIDs}}}})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(bson.D{{Key: "startedReviews", Value: 1}, {Key: reviewHoldField, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find started reviews: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode started reviews: %w", err)
	}
	return out, nil
}

// FindInFlight returns the open tasks that have either record, expired or not,
// and the closed ones with a review that runs at now, oldest task first. Two
// reads, not one with $or: the database does not use a partial index inside $or
// and would read the whole project.
func (s *MongoStorage) FindInFlight(ctx context.Context, projectID *bson.ObjectID, now time.Time, limit int) ([]*model.Task, error) {
	open := bson.D{isOpen()}
	out, err := s.findWithRecord(ctx, open, fieldAssignmentExpires, bson.D{{Key: opExists, Value: true}}, projectID, limit)
	if err != nil {
		return nil, err
	}
	running := bson.D{{Key: fieldReviewHoldExpires, Value: bson.D{{Key: "$gt", Value: now}}}}
	openOrRunning := bson.D{{Key: "$or", Value: bson.A{open, running}}}
	reviewed, err := s.findWithRecord(ctx, openOrRunning, fieldReviewHoldExpires, bson.D{{Key: opExists, Value: true}}, projectID, limit)
	if err != nil {
		return nil, err
	}
	return mergeByID(out, reviewed, limit), nil
}

// mergeByID joins two lists of tasks, each task once, the oldest first.
func mergeByID(out, more []*model.Task, limit int) []*model.Task {
	for _, t := range more {
		if !slices.ContainsFunc(out, func(o *model.Task) bool { return o.ID == t.ID }) {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b *model.Task) int { return bytes.Compare(a.ID[:], b.ID[:]) })
	return out[:min(len(out), limit)]
}

// FindClaimed returns the open tasks of the project whose claim runs at now.
func (s *MongoStorage) FindClaimed(ctx context.Context, projectID bson.ObjectID, now time.Time, limit int) ([]*model.Task, error) {
	return s.findWithRecord(ctx, bson.D{isOpen()}, fieldClaimExpires, bson.D{{Key: opExists, Value: true}, {Key: "$gt", Value: now}}, &projectID, limit)
}

// findWithRecord returns the tasks matching which that have the record whose
// expiry is field and matches expires, the soonest to expire first.
func (s *MongoStorage) findWithRecord(ctx context.Context, which bson.D, field string, expires bson.D, projectID *bson.ObjectID, limit int) ([]*model.Task, error) {
	return s.findSorted(ctx, which, field, expires, projectID, limit, soonestFirst)
}

const soonestFirst, newestFirst = 1, -1

// findSorted is findWithRecord in the order of field that is asked for.
func (s *MongoStorage) findSorted(ctx context.Context, which bson.D, field string, expires bson.D, projectID *bson.ObjectID, limit, order int) ([]*model.Task, error) {
	filter := append(bson.D{{Key: "deletedAt", Value: nil}, {Key: field, Value: expires}}, which...)
	if projectID != nil {
		filter = append(filter, bson.E{Key: "projectID", Value: *projectID})
	}
	cur, err := s.coll.Find(ctx, scoped(ctx, filter), options.Find().
		SetSort(bson.D{{Key: field, Value: order}}).SetLimit(int64(limit)).
		SetProjection(bson.D{{Key: "description", Value: 0}, {Key: fieldSearchTokens, Value: 0}}))
	if err != nil {
		return nil, fmt.Errorf("find work in flight: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode work in flight: %w", err)
	}
	return out, nil
}
