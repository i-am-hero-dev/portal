package service

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Channels that deliver messages; recorded on the message.
const (
	ViaMCP  = "mcp"
	ViaHook = "hook"
)

// maxPending caps one delivery.
const maxPending = 20

// ForCaller returns the pending messages of the tasks the calling agent
// holds (pause messages first) and marks them delivered via the channel.
// With taskKey, only that task — also when the claim was taken with an
// older token of the same person (MCP reconnect).
func (s *Service) ForCaller(ctx context.Context, taskKey, via string) ([]agentmsg.Message, error) {
	ids, err := s.callerTasks(ctx, taskKey)
	if err != nil {
		return nil, err
	}
	return s.deliver(ctx, ids, via)
}

// ForTask returns the pending messages of one task (the hook channel knows
// the task from the session binding) and marks them delivered. The task is
// read first through the scoped task storage, so a token outside the task's
// areas gets nothing.
func (s *Service) ForTask(ctx context.Context, taskID bson.ObjectID, via string) ([]agentmsg.Message, error) {
	if _, err := s.cfg.Tasks.FindByID(ctx, taskID); err != nil {
		return nil, err
	}
	return s.deliver(ctx, []bson.ObjectID{taskID}, via)
}

// ForHook delivers a task's pending messages into a hooked session's
// context and acks them at once: text the model was shown counts as read.
func (s *Service) ForHook(ctx context.Context, taskID bson.ObjectID) ([]agentmsg.Message, error) {
	msgs, err := s.ForTask(ctx, taskID, ViaHook)
	if err != nil || len(msgs) == 0 {
		return msgs, err
	}
	ids := make([]bson.ObjectID, len(msgs))
	for i := range msgs {
		ids[i] = msgs[i].ID
	}
	if _, err := s.cfg.Storage.Ack(ctx, []bson.ObjectID{taskID}, ids, s.now()); err != nil {
		return nil, err
	}
	return msgs, nil
}

// AckForCaller acks the caller's pending messages (only ids when given).
func (s *Service) AckForCaller(ctx context.Context, taskKey string, ids []string) (int, error) {
	tasks, err := s.callerTasks(ctx, taskKey)
	if err != nil {
		return 0, err
	}
	oids := make([]bson.ObjectID, 0, len(ids))
	for _, id := range ids {
		oid, idErr := bson.ObjectIDFromHex(id)
		if idErr != nil {
			return 0, errx.Validation("invalid message id " + id)
		}
		oids = append(oids, oid)
	}
	n, err := s.cfg.Storage.Ack(ctx, tasks, oids, s.now())
	return int(n), err
}

// AckTask acks every pending message of a task (hook channel: shown = read).
func (s *Service) AckTask(ctx context.Context, taskID bson.ObjectID) error {
	_, err := s.cfg.Storage.Ack(ctx, []bson.ObjectID{taskID}, nil, s.now())
	return err
}

func (s *Service) deliver(ctx context.Context, taskIDs []bson.ObjectID, via string) ([]agentmsg.Message, error) {
	msgs, err := s.cfg.Storage.Pending(ctx, taskIDs, maxPending)
	if err != nil || len(msgs) == 0 {
		return msgs, err
	}
	at := s.now()
	ids := make([]bson.ObjectID, len(msgs))
	for i := range msgs {
		ids[i] = msgs[i].ID
		if msgs[i].DeliveredAt == nil { // first delivery: record the channel
			msgs[i].DeliveredAt, msgs[i].DeliveredVia = &at, via
		}
	}
	if err := s.cfg.Storage.MarkDelivered(ctx, ids, via, at); err != nil {
		return nil, err
	}
	// Pause first: it changes what the agent should do with the rest.
	out := make([]agentmsg.Message, 0, len(msgs))
	for i := range msgs {
		if msgs[i].Kind == agentmsg.KindPause {
			out = append(out, msgs[i])
		}
	}
	for i := range msgs {
		if msgs[i].Kind != agentmsg.KindPause {
			out = append(out, msgs[i])
		}
	}
	return out, nil
}

// callerTasks: the tasks whose messages the caller may read. Without a key,
// the tasks its token holds. With a key, that task if the caller holds it or
// the claim belongs to the same person (an older token after a reconnect).
func (s *Service) callerTasks(ctx context.Context, taskKey string) ([]bson.ObjectID, error) {
	who := actor.FromContext(ctx, tenant.Get(ctx))
	if key := strings.ToUpper(strings.TrimSpace(taskKey)); key != "" {
		t, err := s.cfg.Tasks.FindByKey(ctx, key)
		if err != nil {
			return nil, err
		}
		if !holds(ctx, t, who) {
			return nil, errx.Forbidden("you do not hold the claim on " + t.Key)
		}
		return []bson.ObjectID{t.ID}, nil
	}
	tasks, err := s.cfg.Tasks.ClaimedBy(ctx, who.ID, s.now())
	if err != nil {
		return nil, err
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	return ids, nil
}

func holds(ctx context.Context, t *taskmodel.Task, who actor.Actor) bool {
	c := t.Claim
	if c == nil {
		return false
	}
	tenantID := tenant.Get(ctx)
	return actor.MayHold(who.ID, c.ActorID) || c.HeldFor(actor.OwnerOr(ctx, tenantID), tenantID)
}
