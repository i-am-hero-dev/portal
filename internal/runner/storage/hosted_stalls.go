package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	event "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/model"
)

const sessionRunnerField = "runnerID"

func recoveryKey(r *model.Run) string {
	key := fmt.Sprintf("recovery:%s:%s", r.ID.Hex(), r.RecoveryLabel())
	if r.KeeperRetries > 0 {
		key += fmt.Sprintf(":%d", r.KeeperRetries)
	}
	return key
}

// stalledTask is what a stall needs to know about the run's task.
type stalledTask struct {
	TenantID  string     `bson:"tenantID"`
	DeletedAt *time.Time `bson:"deletedAt"`
}

// dropKeeperNotice takes a failed run out of the discovery set.
func (s *SessionStore) dropKeeperNotice(ctx context.Context, r *model.Run) error {
	_, err := s.runs.UpdateOne(ctx, bson.M{"_id": r.ID, "tenantID": r.TenantID, fieldState: model.RunFailed, model.KeeperNoticeField: true}, bson.M{opUnset: bson.M{model.KeeperNoticeField: ""}})
	return err
}

// HostedStalls reads only runs carrying stall evidence. When checking a
// claimed notification, scope the read to its original tenant and run. A run
// of a deleted task is left out: it is being stopped and nobody waits for it.
// Only a stop that fails or is ignored is told, because the process runs on.
func (s *SessionStore) HostedStalls(ctx context.Context, now time.Time, check *event.Stall) (out []event.Stall, result error) {
	filter := bson.M{"$or": bson.A{bson.M{"live": true, "hosted.episode": bson.M{"$gt": 0}}, bson.M{"live": true, fieldKeeperIssue: bson.M{"$gt": ""}}, bson.M{model.KeeperNoticeField: true},
		bson.M{"live": true, model.StopFailuresField: bson.M{"$gte": model.StopFailuresShown}},
		bson.M{"live": true, model.TaskStopAtField: bson.M{"$lte": now.Add(-model.StopIgnoredAfter)}}}}
	if check != nil {
		// Terminal notices leave the discovery set once their episode is durable.
		// Direct rechecks use the original run and tenant until delivery succeeds.
		filter = bson.M{"_id": check.RunID}
		filter["tenantID"] = check.TenantID
	}
	cur, err := s.runs.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$lookup", Value: bson.M{"from": "runners", "localField": sessionRunnerField, "foreignField": "_id", "as": "machine"}}},
		{{Key: "$lookup", Value: bson.M{"from": "tasks", "localField": "taskID", "foreignField": "_id", "as": "task"}}},
		{{Key: "$project", Value: bson.M{"publishing": bson.M{"$ne": bson.A{bson.M{"$type": "$pendingEvents"}, "missing"}},
			fieldKeeperIssue: 1, "keeperRetries": 1, "hosted": 1, "tenantID": 1, "ownerID": 1, "taskID": 1, "taskKey": 1, fieldState: 1, fieldCancelRequested: 1, model.StopFailuresField: 1, fieldTaskStop: 1, model.TaskStopAtField: 1,
			"machine.tenantID": 1, "machine.lastSeenAt": 1, "machine.revokedAt": 1,
			"task.tenantID": 1, "task.deletedAt": 1}}},
	})
	if err != nil {
		return nil, fmt.Errorf("read hosted stalls: %w", err)
	}
	defer func() { result = errors.Join(result, cur.Close(ctx)) }()
	for cur.Next(ctx) {
		var row struct {
			Run        model.Run      `bson:",inline"`
			Publishing bool           `bson:"publishing"`
			Machine    []model.Runner `bson:"machine"`
			Task       []stalledTask  `bson:"task"`
		}
		if err = cur.Decode(&row); err != nil {
			return nil, err
		}
		r := row.Run
		// Told once per run, and also while cancelRequested is set: the
		// stop itself is what fails.
		if failing := r.StopStuck(); failing || r.StopNotEnded(now) {
			reason := model.StopNotEndedReason
			if failing {
				reason = model.StopStuckReason
			}
			out = append(out, event.Stall{RunID: r.ID, TenantID: r.TenantID, OwnerID: r.OwnerID, TaskID: r.TaskID, TaskKey: r.TaskKey,
				SessionID: "stop:" + r.ID.Hex(), LastEventAt: r.ID.Timestamp(), DetectedAt: now, Recovery: model.StopStuckLabel + " — " + reason})
			continue
		}
		deleted := len(row.Task) == 1 && row.Task[0].TenantID == r.TenantID && row.Task[0].DeletedAt != nil
		if deleted && !r.StopIgnored(*row.Task[0].DeletedAt, now) {
			// A failed run is found by its notice, which nobody will read now.
			if r.State == model.RunFailed {
				if err = s.dropKeeperNotice(ctx, &r); err != nil {
					return nil, err
				}
			}
			continue
		}
		if r.KeeperIssue != "" {
			if label := r.RecoveryLabel(); label != "" && !r.CancelRequested {
				if check != nil && r.State == model.RunFailed && check.SessionID == recoveryKey(&r) {
					if err = s.dropKeeperNotice(ctx, &r); err != nil {
						return nil, err
					}
					if check.Told(now) {
						continue
					}
				}
				out = append(out, event.Stall{RunID: r.ID, TenantID: r.TenantID, OwnerID: r.OwnerID, TaskID: r.TaskID, TaskKey: r.TaskKey,
					SessionID: recoveryKey(&r), LastEventAt: r.ID.Timestamp(), DetectedAt: now, Recovery: label + " — " + model.RecoveryReason(r.KeeperIssue)})
			}
			continue
		}
		offline := len(row.Machine) != 1 || row.Machine[0].TenantID != r.TenantID || !row.Machine[0].Online(now)
		paused := row.Publishing || r.HostedLabel(offline) != model.HostedStuck
		if paused && check == nil {
			continue
		}
		st := event.Stall{
			Paused: paused, RunID: r.ID, TenantID: r.TenantID, OwnerID: r.OwnerID, TaskID: r.TaskID, TaskKey: r.TaskKey,
			SessionID:   fmt.Sprintf("hosted:%s:%d", r.ID.Hex(), r.Hosted.Episode),
			LastEventAt: r.Hosted.Started, DetectedAt: now,
		}
		// The key of a failing stop: the owner is told once per run.
		if deleted {
			st.SessionID, st.LastEventAt = "stop:"+r.ID.Hex(), r.ID.Timestamp()
			st.Recovery = model.StopStuckLabel + " — " + model.StopIgnoredReason
		}
		out = append(out, st)
	}
	return out, cur.Err()
}
