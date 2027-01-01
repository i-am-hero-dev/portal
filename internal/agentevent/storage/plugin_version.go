package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// MachinePluginVersion answers, for one machine of the person, whether any
// session there has already reported version, and the version the most
// recently active session reported (the machine's previous build). The
// plugin log compares per machine: a new session on the same build is not
// an update.
func (s *MongoStorage) MachinePluginVersion(ctx context.Context, machine, version string) (seen bool, last string, err error) {
	n, cerr := s.sessions.CountDocuments(ctx, mg.MustWithOwner(ctx, bson.D{
		{Key: fieldMachine, Value: machine}, {Key: "pluginVersion", Value: version},
	}), options.Count().SetLimit(1))
	if cerr != nil {
		return false, "", fmt.Errorf("count plugin version: %w", cerr)
	}
	var doc model.Session
	err = s.sessions.FindOne(ctx, mg.MustWithOwner(ctx, bson.D{
		{Key: fieldMachine, Value: machine}, {Key: "pluginVersion", Value: bson.D{{Key: "$gt", Value: ""}}},
	}), options.FindOne().SetSort(bson.D{{Key: "lastEventAt", Value: -1}}).SetProjection(bson.D{{Key: "pluginVersion", Value: 1}})).Decode(&doc)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return false, "", fmt.Errorf("last plugin version: %w", err)
	}
	return n > 0, doc.PluginVersion, nil
}
