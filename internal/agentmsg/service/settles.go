package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/logctx"
)

// stillTheirs leaves out of msgs, which were just taken or leased, those that carry a step
// that their session does not have any more. It is the last thing before they are shown:
// the step can end at any time after the message was sent, also by itself. When the tasks
// cannot be read, such a message waits for the next time.
func (s *Service) stillTheirs(ctx context.Context, msgs []agentmsg.Message) []agentmsg.Message {
	var ids []bson.ObjectID
	for i := range msgs {
		if msgs[i].Settles {
			ids = append(ids, msgs[i].ID)
		}
	}
	if len(ids) == 0 || s.cfg.Assignments == nil {
		return msgs
	}
	now := s.now()
	running, unread := s.cfg.Assignments.Settling(ctx, ids, now)
	if unread != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("steps not read, their messages wait", zap.Error(unread))
	}
	// The message is off the queue: a caller that hung up must not leave it like that.
	ctx = context.WithoutCancel(ctx)
	return slices.DeleteFunc(msgs, func(m agentmsg.Message) bool {
		if !m.Settles || unread == nil && slices.Contains(running, m.ID) {
			return false
		}
		if err := s.cfg.Storage.GiveBack(ctx, &m, unread == nil, now); err != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("message not shown and not given back", zap.String("message", m.ID.Hex()), zap.Error(err))
		}
		return true
	})
}
