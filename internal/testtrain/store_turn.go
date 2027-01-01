package testtrain

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// What makes the commits of a task stop counting: something is asked for, a planner begins.
// MongoDB here writes one document at a time, so both also raise the revision of the task,
// after their own write. Whoever reads the task, then the plan, and writes the task only at
// the revision it read never writes by a plan that was replaced meanwhile.

func (s *Plans) count(ctx context.Context, tenantID string, taskID bson.ObjectID, up any) (*Plan, error) {
	var out Plan
	add := func() error {
		return s.col.FindOneAndUpdate(ctx, ofTask(tenantID, taskID), up, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&out)
	}
	err := add()
	if mongo.IsDuplicateKeyError(err) { // two callers at once: it is there now
		err = add()
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Asker is Plans.Ask, nil while the train is switched off: then nobody plans tests.
func Asker(ses *mg.Session, on bool) func(ctx context.Context, tenantID string, taskID bson.ObjectID, input string) (int64, error) {
	if !on {
		return nil
	}
	return NewPlans(ses).Ask
}

// Ask notes that the task may have a new commit and returns the number of the note. It
// comes before the plan is started, so nobody takes "not planned yet" for "no tests".
// input is what the plan needs: when nobody works on it, Lost gives it back.
func (s *Plans) Ask(ctx context.Context, tenantID string, taskID bson.ObjectID, input string) (int64, error) {
	now := utc.Now()
	or := func(field string, none any) bson.D { return bson.D{{Key: "$ifNull", Value: bson.A{field, none}}} }
	want := bson.D{{Key: "n", Value: "$asked"}, {Key: "input", Value: bson.D{{Key: "$literal", Value: input}}}}
	p, err := s.count(ctx, tenantID, taskID, mongo.Pipeline{
		{{Key: "$set", Value: bson.D{{Key: "asked", Value: bson.D{{Key: "$add", Value: bson.A{or("$asked", int64(0)), int64(1)}}}}, {Key: "askedAt", Value: now}, {Key: "at", Value: now}}}},
		{{Key: "$set", Value: bson.D{{Key: "wants", Value: bson.D{{Key: "$concatArrays", Value: bson.A{or("$wants", bson.A{}), bson.A{want}}}}}}}},
	})
	if err != nil {
		return 0, fmt.Errorf("note that tests have to be planned: %w", err)
	}
	return p.Asked, s.tasks.Raise(ctx, tenantID, taskID)
}

// Settle ends the wait for everything asked for up to that number, and the turn. Only a plan
// that went through does it.
func (s *Plans) Settle(ctx context.Context, tenantID string, taskID bson.ObjectID, asked, turn int64) error {
	_, err := s.col.UpdateOne(ctx, ofTask(tenantID, taskID), bson.D{
		{Key: "$max", Value: bson.D{{Key: "done", Value: asked}, {Key: "ended", Value: turn}}},
		{Key: "$pull", Value: bson.D{{Key: "wants", Value: bson.D{{Key: "n", Value: bson.D{{Key: "$lte", Value: asked}}}}}}},
	})
	if err != nil {
		return fmt.Errorf("note that the tests are planned: %w", err)
	}
	return nil
}

// Begin gives the caller the turn. It calls before it reads what it plans by: of two
// planners the one that read last wins.
func (s *Plans) Begin(ctx context.Context, tenantID string, taskID bson.ObjectID) (int64, error) {
	p, err := s.count(ctx, tenantID, taskID, bson.D{{Key: "$inc", Value: bson.D{{Key: "turn", Value: 1}}}, {Key: "$set", Value: bson.D{{Key: "at", Value: utc.Now()}}}})
	if err != nil {
		return 0, fmt.Errorf("begin the plan of tests: %w", err)
	}
	return p.Turn, s.tasks.Raise(ctx, tenantID, taskID)
}

// Commit stores the trains, ErrReplaced when somebody else has the turn.
func (s *Plans) Commit(ctx context.Context, tenantID string, taskID bson.ObjectID, turn int64, trains []Train) error {
	res, err := s.col.UpdateOne(ctx, append(ofTask(tenantID, taskID), bson.E{Key: "turn", Value: turn}), bson.D{{Key: "$set", Value: bson.D{{Key: "trains", Value: append([]Train{}, trains...)}, {Key: "gen", Value: turn}}}})
	if err != nil {
		return fmt.Errorf("store the plan of tests: %w", err)
	}
	if res.MatchedCount == 0 {
		return ErrReplaced
	}
	return nil
}

// same: two numbers are equal; one that was never written is 0.
func same(a, b string) bson.D {
	or := func(f string) bson.D { return bson.D{{Key: "$ifNull", Value: bson.A{f, 0}}} }
	return bson.D{{Key: "$eq", Value: bson.A{or(a), or(b)}}}
}

// Lost lists the plans that wait and that nobody worked on since before that time, also
// those from before the time was noted.
func (s *Plans) Lost(ctx context.Context, before time.Time) ([]Plan, error) {
	open := bson.D{{Key: "$or", Value: bson.A{bson.D{{Key: "$gt", Value: bson.A{"$asked", "$done"}}}, bson.D{{Key: "$gt", Value: bson.A{"$turn", "$ended"}}}}}}
	cur, err := s.col.Find(ctx, bson.D{{Key: "at", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$gte", Value: before}}}}}, {Key: "$expr", Value: open}})
	if err != nil {
		return nil, fmt.Errorf("list the plans of tests that wait: %w", err)
	}
	var out []Plan
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read the plans of tests that wait: %w", err)
	}
	return out, nil
}

// Decide stores that the task hears about a job of tr, in one write that holds only while tr
// counts. The comment follows from it, see Looker.say. False: tr does not count.
func (s *Plans) Decide(ctx context.Context, tr *Train, n *Note) (bool, error) {
	counts := append(ofTask(tr.TenantID, tr.TaskID),
		bson.E{Key: "$expr", Value: bson.D{{Key: "$and", Value: bson.A{same("$asked", "$done"), same("$turn", "$ended")}}}},
		bson.E{Key: "trains", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
			{Key: "id", Value: tr.ID}, {Key: "stale", Value: false}, {Key: "handOver", Value: tr.HandOver}, {Key: "round", Value: tr.Round}, {Key: "askedAt", Value: tr.AskedAt},
		}}}},
		bson.E{Key: "say.id", Value: bson.D{{Key: "$ne", Value: n.ID}}})
	res, err := s.col.UpdateOne(ctx, counts, bson.D{{Key: "$push", Value: bson.D{{Key: "say", Value: bson.D{{Key: "$each", Value: []Note{*n}}, {Key: "$slice", Value: -maxNotes}}}}}})
	if err != nil {
		return false, fmt.Errorf("decide a comment on the tests: %w", err)
	}
	if res.MatchedCount > 0 {
		return true, nil
	}
	_, p, err := s.Train(ctx, tr.TenantID, tr.ID)
	if errors.Is(err, ErrNoTrain) {
		return false, nil
	}
	return err == nil && p.counts(tr) && p.decided(n.ID), err
}

// Told notes that the comment is there.
func (s *Plans) Told(ctx context.Context, tenantID string, taskID, id bson.ObjectID) error {
	_, err := s.col.UpdateOne(ctx, append(ofTask(tenantID, taskID), bson.E{Key: "say.id", Value: id}), bson.D{{Key: "$set", Value: bson.D{{Key: "say.$.told", Value: true}}}})
	if err != nil {
		return fmt.Errorf("note a comment on the tests: %w", err)
	}
	return nil
}
