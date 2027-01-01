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
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const (
	fieldTaskStop        = "taskStop"
	fieldCancelRequested = "cancelRequested"
	fieldOrchestrator    = "orchestrator"
	opExists             = "$exists"
)

// StopHostedTask races grants on the same outbox version. A closing task
// supersedes queued prompts, even if the ordinary command limit was reached.
// The orchestrator does not work on its goal, nor a reviewer on the task whose
// commit it reads: closing that one stops neither.
func (s *RunStorage) StopHostedTask(ctx context.Context, tenant string, task bson.ObjectID) (*model.Run, error) {
	return s.stopHosted(ctx, tenant, task, bson.NilObjectID)
}
func (s *RunStorage) stopHosted(ctx context.Context, tenant string, task, id bson.ObjectID) (*model.Run, error) {
	filter := bson.M{"tenantID": tenant, "taskID": task, "live": true, fieldKeeperSession: true, fieldOrchestrator: nil, fieldReviewCommit: nil, fieldState: bson.M{"$in": bson.A{model.RunRunning, model.RunPreparing, model.RunWaiting, model.RunExited, model.RunOffline}}}
	if !id.IsZero() {
		filter["_id"] = id
	}
	for range 8 {
		var doc struct {
			Run model.Run     `bson:",inline"`
			Box sessionOutbox `bson:"sessionCommands"`
		}
		err := s.coll.FindOne(ctx, filter).Decode(&doc)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("find hosted task: %w", err)
		}
		r, b := &doc.Run, &doc.Box
		if r.TaskStop {
			return r, nil
		}
		now := utc.Now()
		cas := bson.M{"tenantID": tenant, "_id": r.ID, "live": true, fieldState: r.State, fieldLeaseEpoch: r.LeaseEpoch, "sessionCommands.version": storedEpoch(b.Version), fieldTaskStop: bson.M{"$ne": true}}
		set := bson.M{fieldTaskStop: true, model.TaskStopAtField: now, "updatedAt": now}
		if r.State == model.RunExited || r.State == model.RunOffline || r.KeeperIssue != "" || r.Pipeline == model.CodexPipeline || b.Closed || len(b.Items) == 0 {
			set[fieldCancelRequested] = true
		} else {
			b.interruptTask(now)
			set["sessionCommands"] = b
		}
		err = s.coll.FindOneAndUpdate(ctx, cas, bson.M{"$set": set}, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(r)
		if errors.Is(err, mongo.ErrNoDocuments) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("stop hosted task: %w", err)
		}
		return r, nil
	}
	return nil, errx.Conflict("hosted session changed while stopping")
}

func (b *sessionOutbox) interruptTask(now time.Time) {
	b.closeItems(now)
	b.Items = append(b.Items, proto.SessionCommand{ID: bson.NewObjectID().Hex(), Keeper: b.keeper(), Kind: proto.CommandInterrupt, State: proto.CommandQueued})
	b.Version++
	b.Closed = true
}

// The marker survives reassignment back to the original user. Never
// replay an older change against a replacement run for the same task.
func (s *RunStorage) HostedStopDue(ctx context.Context, r *model.Run) (bool, error) {
	if r.Orchestrator != nil || r.CommitReview != nil {
		return false, nil
	}
	var t struct {
		Status  string     `bson:"status"`
		Stop    time.Time  `bson:"hostedStopAt"`
		Deleted *time.Time `bson:"deletedAt"`
	}
	err := s.coll.Database().Collection("tasks").FindOne(ctx, bson.M{"_id": r.TaskID, "tenantID": r.TenantID}, options.FindOne().SetProjection(bson.M{"status": 1, "hostedStopAt": 1, "deletedAt": 1})).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read hosted task fence: %w", err)
	}
	return t.Deleted != nil || taskmodel.IsClosed(t.Status) || (!t.Stop.IsZero() && !t.Stop.Before(r.CreatedAt)), nil
}

func (s *RunStorage) ReconcileHostedStop(ctx context.Context, r *model.Run) (*model.Run, error) {
	if r.TaskStop {
		return r, nil
	}
	due, err := s.HostedStopDue(ctx, r)
	if err != nil || !due {
		return nil, err
	}
	return s.stopHosted(ctx, r.TenantID, r.TaskID, r.ID)
}

// EndIgnoredStop sets cancelRequested once the interrupt of a task stop had
// model.InterruptLimit. An interrupt answered meanwhile has set it already.
func (s *RunStorage) EndIgnoredStop(ctx context.Context, r *model.Run, now time.Time) (bool, error) {
	limit := now.Add(-model.InterruptLimit)
	res, err := s.coll.UpdateOne(ctx, bson.M{
		"_id": r.ID, "tenantID": r.TenantID, "live": true, fieldTaskStop: true, fieldCancelRequested: bson.M{"$ne": true},
		fieldState: bson.M{"$ne": model.RunOffline}, model.TaskStopAtField: bson.M{"$lte": limit},
	}, bson.M{"$set": bson.M{fieldCancelRequested: true, "updatedAt": now}})
	if err != nil {
		return false, fmt.Errorf("end ignored stop: %w", err)
	}
	return res.MatchedCount == 1, nil
}
