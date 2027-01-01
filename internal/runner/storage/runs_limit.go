package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

const (
	fieldLimitUntil = model.LimitField + ".until"
	limitIndex      = "runs_at_a_usage_limit"
)

// LimitWaits returns the tenant's runs that wait for the reset of a usage limit.
func (s *RunStorage) LimitWaits(ctx context.Context) ([]*model.Run, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: fieldLimitUntil, Value: bson.D{{Key: opExists, Value: true}}}, {Key: model.LimitEndedAtField, Value: nil},
		{Key: fieldState, Value: model.RunRunning}, {Key: fieldCancelRequested, Value: bson.D{{Key: "$ne", Value: true}}},
	}))
	if err != nil {
		return nil, fmt.Errorf("find runs that wait for a limit: %w", err)
	}
	var out []*model.Run
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode runs that wait for a limit: %w", err)
	}
	return out, nil
}

// LoginLimit returns the run of the tenant that found this login at its limit and
// has the latest reset, nil when the login may be used. A run that a person
// stopped says nothing any more: that is how the owner lets others try. One that
// ended in another way still does: the login opens at the reset, not before.
func (s *RunStorage) LoginLimit(ctx context.Context, l model.Login, now time.Time) (*model.Run, error) {
	var r model.Run
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, append(atLogin(l), bson.E{Key: model.LimitOpenedField, Value: nil},
		bson.E{Key: fieldLimitUntil, Value: bson.D{{Key: "$gt", Value: now}}}, bson.E{Key: model.LimitEndedAtField, Value: nil},
		bson.E{Key: fieldCancelRequested, Value: bson.D{{Key: "$ne", Value: true}}},
	)), options.FindOne().SetSort(bson.D{{Key: fieldLimitUntil, Value: -1}})).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // no limit
	}
	if err != nil {
		return nil, fmt.Errorf("look for the limit of a login: %w", err)
	}
	return &r, nil
}

// EndLoginLimit ends the limits that ended runs found on the login before the given time.
func (s *RunStorage) EndLoginLimit(ctx context.Context, tenantID string, l model.Login, before, now time.Time) error {
	_, err := s.coll.UpdateMany(ctx, append(atLogin(l), bson.E{Key: "tenantID", Value: tenantID},
		bson.E{Key: fieldLimitUntil, Value: bson.D{{Key: "$gt", Value: now}}}, bson.E{Key: model.LimitEndedAtField, Value: nil},
		bson.E{Key: model.LimitField + ".at", Value: bson.D{{Key: "$lt", Value: before}}}, bson.E{Key: "live", Value: bson.D{{Key: "$ne", Value: true}}},
	), bson.D{{Key: "$set", Value: bson.D{{Key: model.LimitOpenedField, Value: now}}}})
	if err != nil {
		return fmt.Errorf("end the limit of a login: %w", err)
	}
	return nil
}

func atLogin(l model.Login) bson.D {
	of := bson.D{{Key: model.LimitField + ".endpointOf", Value: l.EndpointOf}}
	if l.EndpointOf != nil {
		return append(of, bson.E{Key: model.LimitField + ".endpointBy", Value: l.EndpointBy})
	}
	return append(of, bson.E{Key: sessionRunnerField, Value: l.RunnerID}, bson.E{Key: model.LimitField + ".codex", Value: truthy(l.Codex)})
}

// truthy matches a flag that is not stored while it is false.
func truthy(on bool) any {
	if on {
		return true
	}
	return bson.D{{Key: "$ne", Value: true}}
}

// limitedRuns is the index of both: few runs ever meet a limit.
func limitedRuns() mongo.IndexModel {
	return mongo.IndexModel{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldLimitUntil, Value: -1}},
		Options: options.Index().SetName(limitIndex).
			SetPartialFilterExpression(bson.D{{Key: fieldLimitUntil, Value: bson.D{{Key: opExists, Value: true}}}}),
	}
}
