package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ release.Marks = (*Marks)(nil)

const (
	fieldRollback      = "rollbackID"
	fieldClearedByType = "clearedByType"
	fieldGate          = "runGate"
	fieldKey           = "key"
)

// Marks keeps the holds and approvals in "release_marks".
type Marks struct{ coll *mongo.Collection }

// NewMarks creates the storage.
func NewMarks(ses *mg.Session) *Marks { return &Marks{coll: ses.Collection("release_marks")} }

// EnsureIndexes: the marks of a project's commits, one hold per rollback and one per key.
func (s *Marks) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: "sha", Value: 1}}},
		{ // one hold per rollback, also when its marker arrives twice at once
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: "sha", Value: 1}, {Key: fieldRollback, Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.D{{Key: fieldRollback, Value: bson.D{{Key: "$exists", Value: true}}}}),
		},
		{ // one per key of the project, whatever commit it names
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldKey, Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.D{{Key: fieldKey, Value: bson.D{{Key: "$exists", Value: true}}}}),
		},
		{ // one per commit, see model.Mark
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: "sha", Value: 1}, {Key: fieldGate, Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.D{{Key: fieldGate, Value: true}}),
		},
	}); err != nil {
		return fmt.Errorf("release mark indexes: %w", err)
	}
	return nil
}

// Add implements release.Marks.
func (s *Marks) Add(ctx context.Context, m *model.Mark) error {
	m.ID, m.TenantID = bson.NewObjectID(), tenant.MustGet(ctx)
	_, err := s.coll.InsertOne(ctx, m)
	if m.RollbackID != "" && mongo.IsDuplicateKeyError(err) {
		return release.ErrRollbackKnown
	}
	if m.RunGate && mongo.IsDuplicateKeyError(err) {
		return release.ErrGateTaken
	}
	if err != nil {
		return fmt.Errorf("insert release mark: %w", err)
	}
	return nil
}

// AddOnce implements release.Marks. The index decides which of two calls is first. A
// duplicate counts as known only when the mark of the key is there: another index of the
// collection can refuse a mark too.
func (s *Marks) AddOnce(ctx context.Context, m *model.Mark) (stored *model.Mark, added bool, err error) {
	if m.Key == "" {
		return nil, false, errors.New("a release mark that is added once needs a key")
	}
	err = s.Add(ctx, m)
	if err == nil {
		return m, true, nil
	}
	if !mongo.IsDuplicateKeyError(err) {
		return nil, false, err
	}
	stored, ferr := s.one(ctx, bson.D{{Key: fieldProject, Value: m.ProjectID}, {Key: fieldKey, Value: m.Key}})
	if errors.Is(ferr, release.ErrNoMark) {
		return nil, false, err
	}
	return stored, false, ferr
}

// Open implements release.Marks.
func (s *Marks) Open(ctx context.Context, projectID bson.ObjectID, shas []string) ([]model.Mark, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "sha", Value: bson.D{{Key: "$in", Value: shas}}}, {Key: "clearedAt", Value: nil},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find release marks: %w", err)
	}
	var out []model.Mark
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode release marks: %w", err)
	}
	return out, nil
}

// Get implements release.Marks.
func (s *Marks) Get(ctx context.Context, projectID, id bson.ObjectID) (*model.Mark, error) {
	return s.one(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldProject, Value: projectID}, {Key: "clearedAt", Value: nil}})
}

// Gate implements release.Marks.
func (s *Marks) Gate(ctx context.Context, projectID bson.ObjectID, sha string) (*model.Mark, error) {
	return s.one(ctx, bson.D{{Key: fieldProject, Value: projectID}, {Key: "sha", Value: sha}, {Key: fieldGate, Value: true}})
}

func (s *Marks) one(ctx context.Context, filter bson.D) (*model.Mark, error) {
	var m model.Mark
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, filter)).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, release.ErrNoMark
	}
	if err != nil {
		return nil, fmt.Errorf("find a release mark: %w", err)
	}
	return &m, nil
}

// Clear implements release.Marks.
func (s *Marks) Clear(ctx context.Context, projectID, id bson.ObjectID, by *actor.Actor, at time.Time, gate bool) (*model.Mark, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: id}, {Key: fieldProject, Value: projectID}, {Key: "clearedAt", Value: nil},
	})
	fields := bson.D{{Key: "clearedAt", Value: at}, {Key: "clearedByID", Value: by.ID}, {Key: "clearedByName", Value: by.Name}, {Key: fieldClearedByType, Value: by.Type}}
	var set bson.D
	if gate {
		set = append(set, bson.E{Key: opSet, Value: append(fields, bson.E{Key: fieldGate, Value: true})})
	} else {
		set = append(set, bson.E{Key: opSet, Value: fields}, bson.E{Key: "$unset", Value: bson.D{{Key: fieldGate, Value: ""}}})
	}
	var m model.Mark
	err := s.coll.FindOneAndUpdate(ctx, filter, set, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, release.ErrNoMark
	}
	if gate && mongo.IsDuplicateKeyError(err) {
		return nil, release.ErrGateTaken
	}
	if err != nil {
		return nil, fmt.Errorf("clear a release mark: %w", err)
	}
	return &m, nil
}

// Withdrawn implements release.Marks.
func (s *Marks) Withdrawn(ctx context.Context, projectID bson.ObjectID, sha string) (bool, error) {
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "sha", Value: sha}, {Key: "kind", Value: model.KindApproval},
		{Key: "clearedAt", Value: bson.D{{Key: "$ne", Value: nil}}}, {Key: fieldClearedByType, Value: bson.D{{Key: "$ne", Value: actor.TypeAgent}}},
	}), options.Count().SetLimit(1))
	if err != nil {
		return false, fmt.Errorf("find withdrawn approvals: %w", err)
	}
	return n > 0, nil
}
