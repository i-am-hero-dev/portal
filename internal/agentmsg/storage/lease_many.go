package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/mg"
)

// Lease reserves one queue using the same conditional write as a runner poll.
func (s *Mongo) Lease(ctx context.Context, scope agentmsg.LeaseScope, owner string, until, now time.Time, limit int) ([]agentmsg.Message, error) {
	return s.LeaseMany(ctx, []agentmsg.LeaseScope{scope}, owner, until, now, limit)
}

type queue struct {
	Session string        `bson:"session"`
	Task    bson.ObjectID `bson:"task"`
}

// LeaseMany selects bounded queues, conditionally claims candidates and reads
// back only this call's winners. Even concurrent calls with the same owner and
// expiry have distinct batch IDs. A competing poll or ack wins at most once.
func (s *Mongo) LeaseMany(ctx context.Context, scopes []agentmsg.LeaseScope, owner string, until, now time.Time, limit int) ([]agentmsg.Message, error) {
	if len(scopes) == 0 || limit <= 0 {
		return nil, nil
	}
	selected, err := s.leaseCandidates(ctx, scopes, now, limit)
	if err != nil {
		return nil, err
	}
	batch := bson.NewObjectID()
	var ids []bson.ObjectID
	var writes []mongo.WriteModel
	for _, scope := range scopes {
		key := queue{Session: scope.SessionID, Task: scope.TaskID}
		group := selected[key]
		if len(group) == 0 {
			continue
		}
		delete(selected, key)
		ids = append(ids, group...)
		filter := mg.MustWithTenant(ctx, append(bson.D{{Key: "_id", Value: bson.M{"$in": group}}, {Key: fieldAckAt, Value: bson.M{opExists: false}}}, notHeld(now)...))
		update := bson.M{"$set": bson.M{"leaseUntil": until, "leaseOwner": owner, "leaseSession": scope.For, "leaseBatch": batch}}
		writes = append(writes, mongo.NewUpdateManyModel().SetFilter(filter).SetUpdate(update))
	}
	if len(writes) == 0 {
		return nil, nil
	}
	if _, err = s.coll.BulkWrite(ctx, writes); err != nil {
		return nil, fmt.Errorf("claim agent messages: %w", err)
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: bson.M{"$in": ids}},
		{Key: "leaseBatch", Value: batch},
		{Key: "leaseOwner", Value: owner},
		{Key: fieldAckAt, Value: bson.M{opExists: false}},
		{Key: "uncertainAt", Value: bson.M{opExists: false}},
	})
	// Leave room for EOF in the first batch even when every claim won.
	cur, err := s.coll.Find(ctx, filter, options.Find().SetBatchSize(int32(len(ids)+1)))
	if err != nil {
		return nil, fmt.Errorf("find leased messages: %w", err)
	}
	var rows []agentmsg.Message
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode leased messages: %w", err)
	}
	byID := make(map[bson.ObjectID]*agentmsg.Message, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}
	out := make([]agentmsg.Message, 0, len(rows))
	for _, id := range ids {
		if m := byID[id]; m != nil {
			out = append(out, *m)
		}
	}
	return out, nil
}

// Taking the oldest IDs per queue prevents a busy session from starving
// others. Direct and task messages use separate indexes and expiry rules.
func (s *Mongo) leaseCandidates(ctx context.Context, scopes []agentmsg.LeaseScope, now time.Time, limit int) (map[queue][]bson.ObjectID, error) {
	sessions := make([]string, 0, len(scopes))
	tasks := make([]bson.ObjectID, 0, len(scopes))
	for _, sc := range scopes {
		if sc.SessionID != "" {
			sessions = append(sessions, sc.SessionID)
		} else {
			tasks = append(tasks, sc.TaskID)
		}
	}
	queues := bson.A{
		bson.M{fieldSessionID: bson.M{"$in": sessions}, fieldCreatedAt: bson.M{"$gt": now.Add(-agentmsg.DirectTTL)}},
		bson.M{"taskID": bson.M{"$in": tasks}},
	}
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldAckAt, Value: bson.M{opExists: false}}, {Key: "$or", Value: queues}, {Key: "$and", Value: bson.A{notHeld(now)}}})
	group := bson.M{
		"_id": bson.M{"session": "$sessionID", "task": "$taskID"},
		"ids": bson.M{"$topN": bson.M{
			"n": limit, "sortBy": bson.D{{Key: fieldCreatedAt, Value: 1}, {Key: "_id", Value: 1}}, "output": "$_id",
		}},
	}
	cur, err := s.coll.Aggregate(ctx, mongo.Pipeline{{{Key: "$match", Value: filter}}, {{Key: "$group", Value: group}}})
	if err != nil {
		return nil, fmt.Errorf("select lease candidates: %w", err)
	}
	var rows []struct {
		Key queue           `bson:"_id"`
		IDs []bson.ObjectID `bson:"ids"`
	}
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode lease candidates: %w", err)
	}
	selected := make(map[queue][]bson.ObjectID, len(rows))
	for _, row := range rows {
		selected[row.Key] = row.IDs
	}
	return selected, nil
}
