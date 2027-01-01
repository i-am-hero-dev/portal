// Package storage keeps the orchestrator settings and runs in MongoDB.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

const (
	fieldTenant    = "tenantID"
	fieldProject   = "projectID"
	fieldRun       = "runID"
	fieldEnded     = "endedAt"
	fieldPaused    = "paused"
	fieldUpdated   = "updatedAt"
	fieldReviewUSD = "reviewUSD"
	fieldChanges   = "changes"
	fieldVersion   = "version"
	opSet          = "$set"
	opSlice        = "$slice"
	opUnset        = "$unset"
)

var _ orchestrator.Store = (*Mongo)(nil)

// Mongo implements orchestrator.Store.
type Mongo struct{ settings, runs *mongo.Collection }

// New creates the storage.
func New(ses *mg.Session) *Mongo {
	return &Mongo{settings: ses.Collection("orchestrator_settings"), runs: ses.Collection("orchestrator_runs")}
}

// The indexes of the runs that Runs names.
var (
	byAt      = bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: "at", Value: -1}}
	byEnd     = bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldEnded, Value: 1}}
	byHostEnd = bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldHost, Value: 1}, {Key: fieldEnded, Value: 1}}
)

// EnsureIndexes: one record per project; a run once, by time, by its
// end, by its role, by its task with its role (every tick is about the goal), by
// the session of a tick and by the messages it was given.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.settings, []mongo.IndexModel{
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("orchestrator settings indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.runs, []mongo.IndexModel{
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldRun, Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: byAt}, {Keys: byEnd}, {Keys: byHostEnd},
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: "role", Value: 1}, {Key: "at", Value: -1}, {Key: fieldRun, Value: -1}}},
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldTask, Value: 1}, {Key: "role", Value: 1}, {Key: "at", Value: 1}}},
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldTaskKey, Value: 1}, {Key: "role", Value: 1}, {Key: "at", Value: 1}}},
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldHost, Value: 1}}, Options: options.Index().SetPartialFilterExpression(bson.D{{Key: fieldHost, Value: bson.D{{Key: "$type", Value: "objectId"}}}})},
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: "letters", Value: 1}}},
		{Keys: bson.D{{Key: fieldLogOpen, Value: 1}, {Key: "at", Value: -1}}, Options: options.Index().SetPartialFilterExpression(bson.D{{Key: fieldLogOpen, Value: true}})},
	}); err != nil {
		return fmt.Errorf("orchestrator run indexes: %w", err)
	}
	// The one by role above starts with the same fields, the two by task have the role
	// now, and nothing asks for the runs of a session by their start.
	for _, old := range []string{"role_1_at_-1", "taskID_1_at_1", "taskKey_1_at_1", "session_1_at_1"} {
		if err := mg.DropIndex(ctx, s.runs, "tenantID_1_projectID_1_"+old); err != nil {
			return fmt.Errorf("orchestrator run indexes: %w", err)
		}
	}
	return nil
}

func ofProject(ctx context.Context, projectID bson.ObjectID, more ...bson.E) bson.D {
	return mg.MustWithTenant(ctx, append(bson.D{{Key: fieldProject, Value: projectID}}, more...))
}

// Get implements orchestrator.Store.
func (s *Mongo) Get(ctx context.Context, projectID bson.ObjectID) (*model.Settings, error) {
	var out model.Settings
	err := s.settings.FindOne(ctx, ofProject(ctx, projectID)).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return model.NewSettings(projectID), nil
	}
	if err != nil {
		return nil, fmt.Errorf("find orchestrator settings: %w", err)
	}
	return &out, nil
}

// Save implements orchestrator.Store.
func (s *Mongo) Save(ctx context.Context, set *model.Settings, how *orchestrator.Saving) error {
	fields := bson.D{
		{Key: "on", Value: set.On}, {Key: "goal", Value: set.Goal}, {Key: "handOut", Value: set.HandOut}, {Key: "sessions", Value: set.Sessions}, {Key: "reviewers", Value: set.Reviewers},
		{Key: "executors", Value: set.Executors}, {Key: "dailyUSD", Value: set.DailyUSD}, {Key: "heartbeat", Value: set.Heartbeat},
		{Key: "ownerID", Value: set.OwnerID}, {Key: fieldUpdated, Value: utc.Now()},
	}
	if set.TakenOut != nil { // a pause keeps what is stored
		fields = append(fields, bson.E{Key: "takenOut", Value: set.TakenOut})
	}
	if !set.WokenAt.IsZero() {
		fields = append(fields, bson.E{Key: "wokenAt", Value: set.WokenAt}, bson.E{Key: "wokenBy", Value: set.WokenBy}, bson.E{Key: "notStarted", Value: ""})
	}
	if !set.OnAt.IsZero() {
		fields = append(fields, bson.E{Key: "onAt", Value: set.OnAt})
	}
	var gone bson.D
	for _, n := range how.TellAgain {
		fields = append(fields, bson.E{Key: string(n), Value: ""}, bson.E{Key: limitSince + string(n), Value: how.At})
	}
	update := bson.D{{Key: "$inc", Value: bson.D{{Key: fieldVersion, Value: 1}}}}
	if set.ReviewUSD != nil {
		fields = append(fields, bson.E{Key: fieldReviewUSD, Value: *set.ReviewUSD})
	} else {
		gone = append(gone, bson.E{Key: fieldReviewUSD, Value: ""})
	}
	if len(gone) > 0 {
		update = append(update, bson.E{Key: opUnset, Value: gone})
	}
	if how.Paused {
		fields = append(fields, bson.E{Key: fieldPaused, Value: set.Paused})
	} else {
		update = append(update, bson.E{Key: "$setOnInsert", Value: bson.D{{Key: fieldPaused, Value: false}}})
	}
	if how.Change != nil {
		update = append(update, bson.E{Key: "$push", Value: bson.D{{Key: fieldChanges, Value: bson.D{
			{Key: "$each", Value: bson.A{how.Change}}, {Key: opSlice, Value: -model.MaxChanges},
		}}}})
	}
	// Version 0 may have no record yet. When there is one with a version, the
	// insert meets the unique index.
	res, err := s.settings.UpdateOne(ctx, asRead(ctx, set), append(update, bson.E{Key: opSet, Value: fields}), options.UpdateOne().SetUpsert(set.Version == 0))
	if mongo.IsDuplicateKeyError(err) || err == nil && res.MatchedCount+res.UpsertedCount == 0 {
		return orchestrator.ErrChanged
	}
	if err != nil {
		return fmt.Errorf("save orchestrator settings: %w", err)
	}
	return nil
}

// asRead matches the record only while nobody has changed it since it was read.
func asRead(ctx context.Context, old *model.Settings) bson.D {
	if old.Version == 0 {
		return ofProject(ctx, old.ProjectID, bson.E{Key: fieldVersion, Value: bson.D{{Key: opExists, Value: false}}})
	}
	return ofProject(ctx, old.ProjectID, bson.E{Key: fieldVersion, Value: old.Version})
}

// SetPaused implements orchestrator.Store.
func (s *Mongo) SetPaused(ctx context.Context, old *model.Settings, paused bool, change *model.Change) error {
	now := utc.Now()
	set := bson.D{
		{Key: fieldPaused, Value: paused}, {Key: fieldUpdated, Value: now},
		// One that was on before iamhero kept since when must not start over now.
		{Key: "onAt", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$onAt", "$updatedAt"}}}},
		{Key: fieldVersion, Value: bson.D{{Key: "$add", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$" + fieldVersion, 0}}}, 1}}}},
	}
	if !paused {
		set = append(set, bson.E{Key: "wokenAt", Value: now}, bson.E{Key: "wokenBy", Value: model.EventResumed}, bson.E{Key: "notStarted", Value: ""})
	}
	if change != nil {
		all := bson.D{{Key: "$concatArrays", Value: bson.A{
			bson.D{{Key: "$ifNull", Value: bson.A{"$" + fieldChanges, bson.A{}}}}, bson.A{bson.D{{Key: "$literal", Value: change}}},
		}}}
		set = append(set, bson.E{Key: fieldChanges, Value: bson.D{{Key: opSlice, Value: bson.A{all, -model.MaxChanges}}}})
	}
	res, err := s.settings.UpdateOne(ctx, asRead(ctx, old), mongo.Pipeline{{{Key: opSet, Value: set}}})
	if err != nil {
		return fmt.Errorf("pause orchestrator: %w", err)
	}
	if res.MatchedCount == 0 {
		return orchestrator.ErrChanged
	}
	return nil
}

// Active implements orchestrator.Store. The waiter asks for every tenant.
func (s *Mongo) Active(ctx context.Context, tenantID string) ([]model.Settings, error) {
	filter := bson.D{{Key: "on", Value: true}, {Key: fieldPaused, Value: bson.D{{Key: "$ne", Value: true}}}}
	if tenantID != "" {
		filter = append(filter, bson.E{Key: fieldTenant, Value: tenantID})
	}
	cur, err := s.settings.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("find active orchestrators: %w", err)
	}
	var out []model.Settings
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode active orchestrators: %w", err)
	}
	return out, nil
}

// SetNotStarted implements orchestrator.Store.
func (s *Mongo) SetNotStarted(ctx context.Context, projectID bson.ObjectID, why string) error {
	if _, err := s.settings.UpdateOne(ctx, ofProject(ctx, projectID), bson.D{{Key: opSet, Value: bson.D{{Key: "notStarted", Value: why}}}}); err != nil {
		return fmt.Errorf("keep why no orchestrator run started: %w", err)
	}
	return nil
}

// SetChecked implements orchestrator.Store.
func (s *Mongo) SetChecked(ctx context.Context, projectID bson.ObjectID, at time.Time, known int) error {
	if _, err := s.settings.UpdateOne(ctx, ofProject(ctx, projectID), bson.D{{Key: opSet, Value: bson.D{{Key: "checkedAt", Value: at}, {Key: "checkedKnown", Value: known}}}}); err != nil {
		return fmt.Errorf("keep the check of the orchestrator heartbeat: %w", err)
	}
	return nil
}
