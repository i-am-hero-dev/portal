package storage

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
)

// heldByEnded matches the active claims that go with the session, see
// model.EndedHolder.
func heldByEnded(ctx context.Context, e *model.EndedHolder, now time.Time) bson.D {
	of := bson.A{}
	if e.SessionID != "" {
		of = append(of, bson.D{
			{Key: fieldClaimActor, Value: bson.D{{Key: "$regex", Value: "#" + regexp.QuoteMeta(e.SessionID) + "$"}}},
			{Key: "claim.ownerID", Value: mg.OwnerOf(ctx)}, // the id is the client's word
			{Key: "claim.beats", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$gte", Value: e.At}}}}},
		})
	}
	if ids := holderIDs(e.Processes); len(ids) > 0 {
		of = append(of, bson.D{{Key: fieldClaimActor, Value: bson.D{{Key: "$in", Value: ids}}}})
	}
	if len(of) == 0 {
		of = append(of, bson.D{{Key: "_id", Value: nil}}) // nothing
	}
	return bson.D{{Key: "deletedAt", Value: nil}, {Key: fieldClaimExpires, Value: bson.D{{Key: "$gt", Value: now}}}, {Key: "$or", Value: of}}
}

func holderIDs(actorIDs []string) (ids []string) {
	for _, id := range actorIDs {
		ids = append(ids, actor.HolderIDs(id)...)
	}
	return ids
}

// ClaimsOfEnded lists the tasks with a claim that goes with the ended session.
// Only the id and the claim are read.
func (s *MongoStorage) ClaimsOfEnded(ctx context.Context, e *model.EndedHolder, now time.Time) ([]*model.Task, error) {
	f, err := scopedChecked(ctx, heldByEnded(ctx, e, now))
	if err != nil {
		return nil, err
	}
	cur, err := s.coll.Find(ctx, f, options.Find().SetProjection(bson.D{{Key: claimField, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find claims of an ended session: %w", err)
	}
	var out []*model.Task
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode claims of an ended session: %w", err)
	}
	return out, nil
}

// ClearClaimOfEnded removes the claim c that ClaimsOfEnded found, while it is
// still that claim and still goes with the session; ErrClaimNotHeld otherwise.
func (s *MongoStorage) ClearClaimOfEnded(ctx context.Context, taskID bson.ObjectID, c *model.Claim, e *model.EndedHolder, now time.Time) error {
	return s.unsetClaim(ctx, taskID, append(heldByEnded(ctx, e, now),
		bson.E{Key: "$and", Value: bson.A{bson.D{
			{Key: "_id", Value: taskID}, {Key: fieldClaimActor, Value: c.ActorID}, {Key: fieldClaimedAt, Value: c.ClaimedAt},
		}}}))
}
