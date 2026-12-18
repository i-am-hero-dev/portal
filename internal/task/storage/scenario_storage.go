package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// SetScenarios replaces a task's scenarios and logs the changes in one
// update. It applies only while scenarioRev is still prevRev, the revision
// the writer read, and moves it on: two editors who read the same list
// cannot overwrite each other's changes, edits and removals included (the
// second gets a conflict and reloads). scenarioSeq alone was not enough: it
// moves only when a scenario is added.
func (s *MongoStorage) SetScenarios(ctx context.Context, taskID bson.ObjectID, prevRev int, list []model.Scenario, seq int, log []model.ScenarioChange) error {
	revFilter := any(prevRev)
	if prevRev == 0 {
		revFilter = bson.D{{Key: "$in", Value: bson.A{0, nil}}} // never written with a revision
	}
	if list == nil {
		list = []model.Scenario{}
	}
	update := bson.D{{Key: "$set", Value: bson.D{
		{Key: "scenarios", Value: list},
		{Key: "scenarioSeq", Value: seq},
		{Key: "scenarioRev", Value: prevRev + 1},
		{Key: "updatedAt", Value: s.timeFn()},
	}}}
	if len(log) > 0 {
		update = append(update, bson.E{Key: opPush, Value: bson.D{
			{Key: "scenarioHistory", Value: bson.D{{Key: opEach, Value: log}, {Key: opSlice, Value: -model.MaxScenarioHistory}}},
		}})
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "scenarioRev", Value: revFilter},
	}), update)
	if err != nil {
		return fmt.Errorf("set scenarios: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.Conflict("the scenarios changed meanwhile: reload the task and try again")
	}
	return nil
}

// opLiteral makes the aggregation read a value as data, not as an expression.
const opLiteral = "$literal"

// emptyIfMissing is the aggregation expression for an array field that may
// not exist on old documents.
func emptyIfMissing(field string) bson.D {
	return bson.D{{Key: "$ifNull", Value: bson.A{field, bson.A{}}}}
}

// SetLastAnswers stores the latest report's scenario answers on the task
// (HERO-141); nil clears them. New answers are judged again, so the owner's
// current verdicts are moved to the append-only verdictHistory in the same
// update (HERO-142): the calibration counts (HERO-143) read both, so a
// rejected claim is not forgotten when the agent fixes it and re-reports.
// One pipeline update keeps the archive and the clear atomic.
func (s *MongoStorage) SetLastAnswers(ctx context.Context, taskID bson.ObjectID, answers []model.ScenarioResult, by string) error {
	if answers == nil {
		answers = []model.ScenarioResult{}
	}
	history := bson.D{{Key: "$slice", Value: bson.A{
		bson.D{{Key: "$concatArrays", Value: bson.A{emptyIfMissing("$verdictHistory"), emptyIfMissing("$verdicts")}}},
		-model.MaxVerdictHistory,
	}}}
	// $literal: answer text may start with "$" and must not be read as an
	// aggregation expression.
	pipeline := bson.A{bson.D{{Key: "$set", Value: bson.D{
		{Key: "verdictHistory", Value: history},
		{Key: "verdicts", Value: bson.D{{Key: opLiteral, Value: bson.A{}}}},
		{Key: "lastAnswers", Value: bson.D{{Key: opLiteral, Value: answers}}},
		{Key: "lastAnswersBy", Value: bson.D{{Key: opLiteral, Value: by}}},
	}}}}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}}), pipeline)
	if err != nil {
		return fmt.Errorf("set last answers: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("task not found")
	}
	return nil
}

// SetVerdict stores (v non-nil) or clears (v nil) the owner's verdict on one
// scenario and logs the change (HERO-142). It touches only that scenario's
// entry, in one atomic pipeline update: two quick clicks on S1 and S2 each
// read the whole list before, so rewriting the list would let the later
// write erase the earlier verdict.
func (s *MongoStorage) SetVerdict(ctx context.Context, taskID bson.ObjectID, scenarioID string, v *model.ScenarioVerdict, log model.ScenarioChange) error {
	replacement := bson.A{}
	if v != nil {
		replacement = bson.A{bson.D{{Key: opLiteral, Value: *v}}}
	}
	others := bson.D{{Key: "$filter", Value: bson.D{
		{Key: "input", Value: emptyIfMissing("$verdicts")},
		{Key: "cond", Value: bson.D{{Key: "$ne", Value: bson.A{"$$this.id", bson.D{{Key: opLiteral, Value: scenarioID}}}}}},
	}}}
	logged := bson.D{{Key: "$slice", Value: bson.A{
		bson.D{{Key: "$concatArrays", Value: bson.A{emptyIfMissing("$scenarioHistory"), bson.A{bson.D{{Key: opLiteral, Value: log}}}}}},
		-model.MaxScenarioHistory,
	}}}
	pipeline := bson.A{bson.D{{Key: "$set", Value: bson.D{
		{Key: "verdicts", Value: bson.D{{Key: "$concatArrays", Value: bson.A{others, replacement}}}},
		{Key: "scenarioHistory", Value: logged},
		{Key: "updatedAt", Value: bson.D{{Key: opLiteral, Value: s.timeFn()}}},
	}}}}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}}), pipeline)
	if err != nil {
		return fmt.Errorf("set verdict: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("task not found")
	}
	return nil
}
