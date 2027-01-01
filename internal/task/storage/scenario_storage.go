package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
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
	only, set, push := scenarioWrite(&model.ScenarioWrite{Rev: prevRev, List: list, Seq: seq, Log: log})
	update := append(bson.D{{Key: "$set", Value: append(set, bson.E{Key: "updatedAt", Value: s.timeFn()})}, nextRev()}, pushed(push)...)
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, append(bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}}, only...)), update)
	if err != nil {
		return fmt.Errorf("set scenarios: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.Conflict("the scenarios changed meanwhile: reload the task and try again")
	}
	return nil
}

// scenarioWrite is w as parts of an update: its condition, the fields it sets and what
// it appends. All are empty for nil.
func scenarioWrite(w *model.ScenarioWrite) (only, set, push bson.D) {
	if w == nil {
		return nil, nil, nil
	}
	list := w.List
	if list == nil {
		list = []model.Scenario{}
	}
	only = bson.D{{Key: fieldScenarioRev, Value: revIs(w.Rev)}}
	set = bson.D{{Key: "scenarios", Value: list}, {Key: "scenarioSeq", Value: w.Seq}, {Key: fieldScenarioRev, Value: w.Rev + 1}}
	if len(w.Log) > 0 {
		push = bson.D{{Key: "scenarioHistory", Value: bson.D{{Key: opEach, Value: w.Log}, {Key: opSlice, Value: -model.MaxScenarioHistory}}}}
	}
	return only, set, push
}

// pushed is the $push of an update, nothing when there is nothing to append.
func pushed(push bson.D) bson.D {
	if len(push) == 0 {
		return nil
	}
	return bson.D{{Key: opPush, Value: push}}
}

// opLiteral makes the aggregation read a value as data, not as an expression.
const opLiteral = "$literal"

// emptyIfMissing is the aggregation expression for an array field that may
// not exist on old documents.
func emptyIfMissing(field string) bson.D {
	return bson.D{{Key: "$ifNull", Value: bson.A{field, bson.A{}}}}
}

// The revisions of what model.ScenarioRevs names.
const (
	fieldAnswersRev  = "answersRev"
	fieldScenarioRev = "scenarioRev"
	fieldChecksRev   = "checksRev"
)

// nextChecks moves the revision of the machine checks, in the update that stores a result.
func nextChecks() bson.E {
	return bson.E{Key: opInc, Value: bson.D{{Key: fieldChecksRev, Value: 1}}}
}

// setAnswers is the part of a pipeline update that writes the answers with the report they
// come from, and moves their revision.
func setAnswers(step *model.AnswersStep) bson.D {
	answers := step.Answers
	if answers == nil {
		answers = []model.ScenarioResult{}
	}
	// $literal: answer text may start with "$" and must not be read as an
	// aggregation expression.
	return bson.D{
		{Key: "lastAnswers", Value: bson.D{{Key: opLiteral, Value: answers}}},
		{Key: "lastAnswersBy", Value: bson.D{{Key: opLiteral, Value: step.By}}},
		{Key: "answersReport", Value: bson.D{{Key: opLiteral, Value: step.Report}}},
		{Key: fieldAnswersRev, Value: bson.D{{Key: "$add", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$" + fieldAnswersRev, 0}}}, 1}}}},
	}
}

func verdictsWhere(cond bson.D) bson.D {
	return bson.D{{Key: "$filter", Value: bson.D{{Key: "input", Value: emptyIfMissing("$verdicts")}, {Key: "cond", Value: cond}}}}
}

// archiveVerdicts moves the verdicts gone to the history and leaves the others.
func archiveVerdicts(gone, left bson.D) bson.D {
	history := bson.D{{Key: "$slice", Value: bson.A{
		bson.D{{Key: "$concatArrays", Value: bson.A{emptyIfMissing("$verdictHistory"), gone}}},
		-model.MaxVerdictHistory,
	}}}
	return bson.D{
		{Key: "verdictHistory", Value: history},
		{Key: "verdicts", Value: left},
	}
}

// answersAt matches the task while it has the answers of the revision rev.
func answersAt(taskID bson.ObjectID, rev int) bson.D {
	return bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: fieldAnswersRev, Value: revIs(rev)}}
}

// revIs matches a revision; a field that was never written counts as 0.
func revIs(rev int) any {
	if rev == 0 {
		return bson.D{{Key: "$in", Value: bson.A{0, nil}}}
	}
	return rev
}

// judgedAt matches the task while a page drawn from it would still show the same scenarios.
func judgedAt(taskID bson.ObjectID, revs model.ScenarioRevs) bson.D {
	return append(answersAt(taskID, revs.Answers), bson.E{Key: fieldScenarioRev, Value: revIs(revs.Scenarios)}, bson.E{Key: fieldChecksRev, Value: revIs(revs.Checks)})
}

// NameAnswersReport stores which report the answers of the revision rev come from, on a task
// from before that was kept; task.ErrAnswersChanged when the answers are others by now.
func (s *MongoStorage) NameAnswersReport(ctx context.Context, taskID bson.ObjectID, rev int, of model.AnswersReport) error {
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, answersAt(taskID, rev)),
		bson.D{{Key: "$set", Value: bson.D{{Key: "answersReport", Value: of}}}, {Key: "$inc", Value: bson.D{{Key: fieldAnswersRev, Value: 1}}}})
	if err != nil {
		return fmt.Errorf("name the report of the answers: %w", err)
	}
	if res.MatchedCount == 0 {
		return task.ErrAnswersChanged
	}
	return nil
}

// ReplaceLastAnswers does a step of the answers that was derived from the comments, while the
// task still has the answers of the revision rev; task.ErrAnswersChanged otherwise. The
// verdicts of the owner that the step names go to the append-only verdictHistory in the same
// update, the others stay: the calibration counts read both, so a rejected claim is not
// forgotten when the agent fixes it and reports again.
func (s *MongoStorage) ReplaceLastAnswers(ctx context.Context, taskID bson.ObjectID, rev int, step *model.AnswersStep) error {
	set := setAnswers(step)
	switch {
	case step.ArchiveAll: // also one that came after the task was read
		set = append(set, archiveVerdicts(emptyIfMissing("$verdicts"), bson.D{{Key: opLiteral, Value: bson.A{}}})...)
	case len(step.Archive) > 0:
		about := bson.D{{Key: "$in", Value: bson.A{"$$this.id", bson.D{{Key: opLiteral, Value: step.Archive}}}}}
		set = append(set, archiveVerdicts(verdictsWhere(about), verdictsWhere(bson.D{{Key: "$not", Value: bson.A{about}}}))...)
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, answersAt(taskID, rev)), bson.A{bson.D{{Key: "$set", Value: set}}})
	if err != nil {
		return fmt.Errorf("replace last answers: %w", err)
	}
	if res.MatchedCount == 0 {
		return task.ErrAnswersChanged
	}
	return nil
}

// SetVerdict stores (v non-nil) or clears (v nil) the owner's verdict on one
// scenario and logs the change (HERO-142), while the task still has what the
// owner judged (revs); task.ErrAnswersChanged otherwise. It touches only that scenario's
// entry, in one atomic pipeline update: two quick clicks on S1 and S2 each
// read the whole list before, so rewriting the list would let the later
// write erase the earlier verdict.
func (s *MongoStorage) SetVerdict(ctx context.Context, taskID bson.ObjectID, revs model.ScenarioRevs, scenarioID string, v *model.ScenarioVerdict, log model.ScenarioChange) error {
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
		{Key: model.FieldRev, Value: bson.D{{Key: "$add", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$" + model.FieldRev, 0}}}, 1}}}}, // nextRev in a pipeline
	}}}}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, judgedAt(taskID, revs)), pipeline)
	if err != nil {
		return fmt.Errorf("set verdict: %w", err)
	}
	if res.MatchedCount == 0 {
		return task.ErrAnswersChanged
	}
	return nil
}
