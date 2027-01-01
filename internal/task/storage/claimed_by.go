package storage

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// fieldClaimActor is the actor id inside a task's claim.
const fieldClaimActor = "claim.actorID"

// heldBy matches a claim the actor holds, see actor.HolderIDs.
func heldBy(actorID string) bson.E {
	return bson.E{Key: fieldClaimActor, Value: bson.D{{Key: "$in", Value: actor.HolderIDs(actorID)}}}
}

// maxClaimedBy caps how many claimed tasks one agent is asked about.
const maxClaimedBy = 50

// ClaimedBy returns the live tasks an actor (token) holds an active claim on
// at now, in the request's tenant and areas. Used by the agent inbox
// (my_messages) to find "my tasks". An actor that names no session gets the
// tasks its token holds under a session id too, see actor.MayHold.
func (s *MongoStorage) ClaimedBy(ctx context.Context, actorID string, now time.Time) ([]*model.Task, error) {
	held := heldBy(actorID)
	if !strings.Contains(actorID, "#") { // also the claims of its sessions, sorted out below
		held.Value = bson.D{{Key: "$regex", Value: "^" + regexp.QuoteMeta(actorID) + "(#|$)"}}
	}
	filter := scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		held,
		{Key: "claim.expiresAt", Value: bson.D{{Key: "$gt", Value: now}}},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetLimit(maxClaimedBy))
	if err != nil {
		return nil, fmt.Errorf("find claimed tasks: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode claimed tasks: %w", err)
	}
	return slices.DeleteFunc(out, func(t *model.Task) bool { return !actor.MayHold(actorID, t.Claim.ActorID) }), nil
}
