package tierpredict

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ErrNoRun: the task has no prediction run.
var ErrNoRun = errx.NotFound("no tier prediction for this task")

// MongoStore keeps runs in "tier_predictions". It is called from the hub and
// from Temporal activities, so it takes the tenant from ctx and refuses an
// empty one: an empty tenant would otherwise match every tenant's runs.
type MongoStore struct{ col *mongo.Collection }

var _ Store = (*MongoStore)(nil)

// NewMongoStore creates the store.
func NewMongoStore(ses *mg.Session) *MongoStore {
	return &MongoStore{col: ses.Collection("tier_predictions")}
}

func (s *MongoStore) filter(ctx context.Context, f bson.D) (bson.D, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	return mg.WithTenant(ctx, f), nil
}

// EnsureIndexes: one run per (tenant, task, gen); the same index serves the
// newest-first lookup by task (sorted by gen).
func (s *MongoStore) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.col, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "gen", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
	if err != nil {
		return fmt.Errorf("ensure tier prediction indexes: %w", err)
	}
	return nil
}

// Start inserts r, then supersedes the task's older running or proposed runs.
// Inserting first means a crash between the two leaves two current runs, which
// the next Start repairs, never none. Only older runs (a smaller Gen, which is
// an ObjectID hex and so ordered by creation) are superseded, so two Starts at
// once cannot cancel each other: the newer one always survives.
func (s *MongoStore) Start(ctx context.Context, r *Run) error {
	if _, err := s.filter(ctx, nil); err != nil {
		return err
	}
	r.TenantID, r.State = tenant.Get(ctx), StateRunning
	if r.StartedAt.IsZero() {
		r.StartedAt = utc.Now()
	}
	if _, err := s.col.InsertOne(ctx, r); err != nil {
		return fmt.Errorf("insert tier prediction: %w", err)
	}
	f, _ := s.filter(ctx, bson.D{
		{Key: "taskID", Value: r.TaskID}, {Key: "gen", Value: bson.D{{Key: "$lt", Value: r.Gen}}},
		{Key: "state", Value: bson.D{{Key: "$in", Value: bson.A{StateRunning, StateApplying, StateProposed}}}},
	})
	set := bson.D{{Key: "$set", Value: bson.D{{Key: "state", Value: StateSuperseded}, {Key: "finishedAt", Value: utc.Now()}}}}
	if _, err := s.col.UpdateMany(ctx, f, set); err != nil {
		return fmt.Errorf("supersede earlier tier predictions: %w", err)
	}
	return s.supersedeIfOvertaken(ctx, r)
}

// supersedeIfOvertaken closes r when a newer run of the task already exists.
// Two Starts at once can interleave so that the newer run's sweep above ran
// before this older run was inserted; the sweep then never saw it and it would
// stay running next to the newer one. Either order must end with one current run.
func (s *MongoStore) supersedeIfOvertaken(ctx context.Context, r *Run) error {
	f, err := s.filter(ctx, bson.D{{Key: "taskID", Value: r.TaskID}, {Key: "gen", Value: bson.D{{Key: "$gt", Value: r.Gen}}}})
	if err != nil {
		return err
	}
	n, err := s.col.CountDocuments(ctx, f, options.Count().SetLimit(1))
	if err != nil {
		return fmt.Errorf("look for a newer tier prediction: %w", err)
	}
	if n == 0 {
		return nil
	}
	_, err = s.Move(ctx, r.TaskID, r.Gen, []string{StateRunning}, StateSuperseded, nil)
	return err
}

// Get returns one run.
func (s *MongoStore) Get(ctx context.Context, taskID, gen string) (*Run, error) {
	f, err := s.filter(ctx, bson.D{{Key: "taskID", Value: taskID}, {Key: "gen", Value: gen}})
	if err != nil {
		return nil, err
	}
	return s.one(ctx, f, nil)
}

// Latest returns the task's newest run: the highest gen. Gens are ObjectID hex
// and Start supersedes by gen, so gen is the one order the whole store agrees
// on; startedAt is stamped after the run is marked on the task and can come out
// later for an older run, so it must not decide which run is current.
func (s *MongoStore) Latest(ctx context.Context, taskID string) (*Run, error) {
	f, err := s.filter(ctx, bson.D{{Key: "taskID", Value: taskID}})
	if err != nil {
		return nil, err
	}
	return s.one(ctx, f, options.FindOne().SetSort(bson.D{{Key: "gen", Value: -1}}))
}

func (s *MongoStore) one(ctx context.Context, f bson.D, opt *options.FindOneOptionsBuilder) (*Run, error) {
	var r Run
	var err error
	if opt != nil {
		err = s.col.FindOne(ctx, f, opt).Decode(&r)
	} else {
		err = s.col.FindOne(ctx, f).Decode(&r)
	}
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNoRun
	}
	if err != nil {
		return nil, fmt.Errorf("find tier prediction: %w", err)
	}
	return &r, nil
}

// Move is the compare-and-set on the state.
func (s *MongoStore) Move(ctx context.Context, taskID, gen string, from []string, to string, set bson.D) (bool, error) {
	f, err := s.filter(ctx, bson.D{
		{Key: "taskID", Value: taskID}, {Key: "gen", Value: gen},
		{Key: "state", Value: bson.D{{Key: "$in", Value: from}}},
	})
	if err != nil {
		return false, err
	}
	set = append(set, bson.E{Key: "state", Value: to}, bson.E{Key: "finishedAt", Value: utc.Now()})
	res, err := s.col.UpdateOne(ctx, f, bson.D{{Key: "$set", Value: set}})
	if err != nil {
		return false, fmt.Errorf("move tier prediction to %s: %w", to, err)
	}
	return res.ModifiedCount == 1, nil
}

// ReserveChild stores candidate as the subtask id of the part unless the part
// has one already, only while the run is accepting, and returns the id stored.
func (s *MongoStore) ReserveChild(ctx context.Context, taskID, gen, partID, candidate string) (string, error) {
	key := "children." + partID
	f, err := s.filter(ctx, bson.D{
		{Key: "taskID", Value: taskID}, {Key: "gen", Value: gen}, {Key: "state", Value: StateAccepting},
		{Key: key, Value: bson.D{{Key: "$exists", Value: false}}},
	})
	if err != nil {
		return "", err
	}
	if _, err = s.col.UpdateOne(ctx, f, bson.D{{Key: "$set", Value: bson.D{{Key: key, Value: candidate}}}}); err != nil {
		return "", fmt.Errorf("reserve subtask of part %s: %w", partID, err)
	}
	run, err := s.Get(ctx, taskID, gen)
	if err != nil {
		return "", err
	}
	if run.Children[partID] == "" {
		return "", fmt.Errorf("reserve subtask of part %s: the run is %s, not accepting", partID, run.State)
	}
	return run.Children[partID], nil
}

// SetQuestion records the question of a proposal.
func (s *MongoStore) SetQuestion(ctx context.Context, taskID, gen, questionID string) error {
	f, err := s.filter(ctx, bson.D{{Key: "taskID", Value: taskID}, {Key: "gen", Value: gen}})
	if err != nil {
		return err
	}
	if _, err = s.col.UpdateOne(ctx, f, bson.D{{Key: "$set", Value: bson.D{{Key: "questionID", Value: questionID}}}}); err != nil {
		return fmt.Errorf("record split question: %w", err)
	}
	return nil
}

// ListSplitRuns returns the tenant's runs that proposed a split, with only
// their task id and state: enough to count how proposals ended. Runs of one
// tenant that proposed a split are few, so the tiers calibration reads them
// once and matches them to tasks as it streams the tasks, instead of passing
// every task id of a project in one query.
func (s *MongoStore) ListSplitRuns(ctx context.Context) ([]*Run, error) {
	f, err := s.filter(ctx, bson.D{{Key: "parts.0", Value: bson.D{{Key: "$exists", Value: true}}}})
	if err != nil {
		return nil, err
	}
	cur, err := s.col.Find(ctx, f, options.Find().SetProjection(bson.D{{Key: "taskID", Value: 1}, {Key: "state", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list split proposals: %w", err)
	}
	var out []*Run
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode split proposals: %w", err)
	}
	return out, nil
}
