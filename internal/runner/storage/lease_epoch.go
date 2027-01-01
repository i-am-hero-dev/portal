package storage

import (
	"context"
	"errors"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

const fieldLeaseEpoch = "leaseEpoch"

// Grant only negotiated leases to new clients. A legacy client cannot
// downgrade a requeued fenced lease.
func grantEpoch(ctx context.Context, filter, update bson.D) (query, change bson.D) {
	if _, ok := proto.LeaseEpoch(ctx); ok {
		return filter, append(update, bson.E{Key: "$inc", Value: bson.M{fieldLeaseEpoch: 1}})
	}
	return append(filter, bson.E{Key: fieldLeaseEpoch, Value: nil}), update
}

// Untagged legacy leases omit the field entirely.
func storedEpoch(epoch int64) any {
	if epoch == 0 {
		return nil
	}
	return epoch
}

func writeFence(ctx context.Context, filter bson.D) bson.D {
	epoch, _ := proto.LeaseEpoch(ctx)
	return append(filter, bson.E{Key: fieldLeaseEpoch, Value: storedEpoch(epoch)},
		bson.E{Key: "state", Value: bson.M{"$ne": model.RunOffline}},
		bson.E{Key: "$or", Value: bson.A{
			bson.M{"state": model.RunExited},
			bson.M{fieldKeeperSession: bson.M{"$ne": true}},
			bson.M{"lastBeatAt": bson.M{"$gt": utc.Now().Add(-model.ReadoptionTimeout)}},
		}})
}

// ExpireKeeper races a heartbeat on the same document. Only the observed
// generation can expire, once, and the live task slot stays on this machine.
func (s *RunStorage) ExpireKeeper(ctx context.Context, r *model.Run, now time.Time) (bool, error) {
	set := bson.M{fieldState: model.RunOffline, "reason": "runner offline", "updatedAt": now}
	// A missing machine cannot report its own loss. Fence the old grant
	// first, keeping the run reserved until a person acts.
	if r.SessionID != "" && r.KeeperIssue == "" {
		set[fieldKeeperIssue] = model.KeeperExpired
	}
	if r.KeeperIssue == "" {
		set[model.LostAtField] = now
	}
	filter := bson.M{
		"_id": r.ID, "tenantID": r.TenantID, "runnerID": r.RunnerID,
		"live": true, "state": bson.M{"$in": bson.A{model.RunRunning, model.RunPreparing, model.RunWaiting}},
		fieldKeeperSession: true, fieldLeaseEpoch: r.LeaseEpoch,
		"lastBeatAt": bson.M{"$lte": now.Add(-model.ReadoptionTimeout)},
	}
	// A controller that returns after expiry cannot seal the journal itself.
	// Race a final receipt on its exact version, in the same write as expiry.
	var doc struct {
		Box sessionOutbox `bson:"sessionCommands"`
	}
	err := s.coll.FindOne(ctx, filter, options.FindOne().SetProjection(bson.M{"sessionCommands": 1})).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read expiring outbox: %w", err)
	}
	filter["sessionCommands.version"] = storedEpoch(doc.Box.Version)
	if len(doc.Box.Items) > 0 {
		if _, _, e := doc.Box.apply(r, &proto.CommandRequest{Op: proto.CommandClose}, now); e != nil {
			return false, e
		}
		doc.Box.Version++
		set["sessionCommands"] = &doc.Box
	}
	res, err := s.coll.UpdateOne(ctx, filter, bson.M{"$inc": bson.M{fieldLeaseEpoch: 1}, "$set": set})
	if err != nil {
		return false, fmt.Errorf("expire keeper lease: %w", err)
	}
	return res.ModifiedCount == 1, nil
}

// SetIfOffline prevents late cleanup or Stop from closing a recovered grant.
func (s *RunStorage) SetIfOffline(ctx context.Context, r *model.Run, set bson.D) (bool, error) {
	res, err := s.coll.UpdateOne(ctx, bson.M{"tenantID": r.TenantID, "_id": r.ID, "state": model.RunOffline, fieldLeaseEpoch: r.LeaseEpoch, "live": true}, bson.M{"$set": withLive(set)})
	if err != nil {
		return false, fmt.Errorf("update offline run: %w", err)
	}
	return res.MatchedCount == 1, nil
}
